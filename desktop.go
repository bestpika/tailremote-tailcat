package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	mediaError   = errors.New("MEDIA_UNREACHABLE")
	loop         = netip.MustParseAddr("127.0.0.1")
	sessionID    = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,128}$`)
	inlineStatus = regexp.MustCompile(`(?s)<script>window\.__trInitialStatus=.*?</script>`)
)

// TailRTC 將所有媒體共用一個 UDP 埠。只採用回覆的埠，絕不撥往 SDP 提供的 IP。
func rewrite(sdp string, dst netip.AddrPort, answer bool) (string, uint16, error) {
	var out []string
	var port uint16
	ip, p := dst.Addr().String(), strconv.Itoa(int(dst.Port()))
	active, candidate := false, false
	for _, line := range strings.Split(strings.ReplaceAll(sdp, "\r\n", "\n"), "\n") {
		if line == "" {
			continue
		}
		if strings.ContainsAny(line, "\r\x00") || len(line) < 2 || line[1] != '=' {
			return "", 0, mediaError
		}
		switch {
		case strings.HasPrefix(line, "m="):
			f := strings.Fields(line)
			if len(f) < 4 {
				return "", 0, mediaError
			}
			n, e := strconv.ParseUint(f[1], 10, 16)
			if e != nil {
				return "", 0, mediaError
			}
			active = n != 0
			if active {
				if answer {
					if n < 1024 || port != 0 && uint16(n) != port {
						return "", 0, mediaError
					}
					port = uint16(n)
				}
				f[1] = p
				line = strings.Join(f, " ")
			}
		case strings.HasPrefix(line, "c="):
			line = "c=IN IP4 " + ip
		case strings.HasPrefix(line, "a=rtcp:"):
			line = "a=rtcp:" + p + " IN IP4 " + ip
		case strings.HasPrefix(line, "a=remote-candidates:"):
			continue
		case strings.HasPrefix(line, "a=candidate:"):
			if !answer {
				continue
			}
			f := strings.Fields(line)
			if !active || len(f) < 8 || f[1] != "1" || !strings.EqualFold(f[2], "udp") || f[5] != strconv.Itoa(int(port)) || f[6] != "typ" || f[7] != "host" {
				return "", 0, mediaError
			}
			if candidate {
				continue
			}
			line = "a=candidate:1 1 udp 2130706431 " + ip + " " + p + " typ host"
			candidate = true
		}
		out = append(out, line)
		if !answer && active && !candidate && strings.HasPrefix(line, "a=ice-ufrag:") {
			out = append(out, "a=candidate:1 1 udp 2130706431 "+ip+" "+p+" typ host")
			candidate = true
		}
	}
	if !candidate {
		return "", 0, mediaError
	}
	return strings.Join(out, "\r\n") + "\r\n", port, nil
}

type media struct {
	socket *net.UDPConn
	target netip.AddrPort
	public netip.AddrPort
	cancel context.CancelFunc
}

type desktop struct {
	ctx      context.Context
	host     *host
	open     func(context.Context, *media) error
	mu       sync.Mutex
	sessions map[string]*media
}

func (d *desktop) close() {
	d.mu.Lock()
	defer d.mu.Unlock()
	for id, m := range d.sessions {
		m.cancel()
		req, _ := http.NewRequest("DELETE", d.host.base+"/api/sessions/"+id, nil)
		req.Header.Set("Cookie", d.host.cookie)
		req.Header.Set("Origin", d.host.base)
		if res, e := localHTTP.Do(req); e == nil {
			res.Body.Close()
		}
		delete(d.sessions, id)
	}
}

func jsonReply(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func (d *desktop) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	op := r.Method + " " + path
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Frame-Options", "DENY")
	if d.ctx.Err() != nil || strings.ContainsAny(path, `?\#%`) || strings.Contains(path, "..") {
		http.NotFound(w, r)
		return
	}
	offer := path == "/api/offer"
	audio := false
	var id string
	var m *media
	index := path == "/" || path == "/index.html" || strings.HasPrefix(path, "/display/") && strings.Count(path, "/") == 2
	switch op {
	case "GET /style.css", "GET /app.js", "GET /icon.svg", "GET /icon-180.png", "GET /viewer.webmanifest", "GET /api/status",
		"GET /api/clipboard", "POST /api/clipboard", "GET /api/drop-target", "POST /api/drop-target", "POST /api/files/upload", "GET /api/files/download":
	case "POST /api/offer":
		d.mu.Lock()
		defer d.mu.Unlock()
		if len(d.sessions) >= 4 {
			http.Error(w, "BUSY", 409)
			return
		}
	default:
		if !index || r.Method != "GET" {
			parts := strings.Split(path, "/")
			if len(parts) < 4 || !strings.HasPrefix(path, "/api/sessions/") {
				http.NotFound(w, r)
				return
			}
			id = parts[3]
			d.mu.Lock()
			defer d.mu.Unlock()
			m = d.sessions[id]
			if m == nil {
				http.NotFound(w, r)
				return
			}
			switch r.Method + " " + strings.Join(parts[4:], "/") {
			case "GET stats", "POST stream", "POST display", "DELETE ":
			case "POST audio":
				audio = true
			default:
				http.NotFound(w, r)
				return
			}
		}
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	stop := context.AfterFunc(d.ctx, cancel)
	defer stop()
	body := io.Reader(r.Body)
	var stream context.Context
	if offer || audio {
		var obj map[string]any
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&obj) != nil {
			http.Error(w, "SDP", 400)
			return
		}
		delete(obj, "clientId")
		if offer {
			s, e := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
			if e != nil {
				http.Error(w, mediaError.Error(), 502)
				return
			}
			var end context.CancelFunc
			stream, end = context.WithCancel(d.ctx)
			context.AfterFunc(stream, func() { s.Close() })
			m = &media{socket: s, cancel: end}
			defer func() {
				if d.sessions[id] != m {
					end()
				}
			}()
		}
		sdp, _ := obj["sdp"].(string)
		fixed, _, e := rewrite(sdp, m.socket.LocalAddr().(*net.UDPAddr).AddrPort(), false)
		if e != nil {
			http.Error(w, "SDP", 400)
			return
		}
		obj["sdp"] = fixed
		data, _ := json.Marshal(obj)
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, r.Method, d.host.base+path, body)
	if err != nil {
		http.Error(w, "REQUEST", 400)
		return
	}
	if !offer && !audio {
		req.ContentLength = r.ContentLength
	}
	if path == "/api/files/download" {
		req.URL.RawQuery = r.URL.Query().Encode()
	}
	for _, k := range []string{"Content-Type", "X-Filename", "X-Entry-Type", "X-Relative-Path", "X-Transfer-Id", "X-Destination", "X-Destination-Path"} {
		if v := r.Header.Get(k); v != "" {
			req.Header.Set(k, v)
		}
	}
	req.Header.Set("Cookie", d.host.cookie)
	req.Header.Set("Origin", d.host.base)
	res, err := localHTTP.Transport.RoundTrip(req)
	if err != nil {
		http.Error(w, "UPSTREAM", 502)
		return
	}
	defer res.Body.Close()
	if r.Method == "DELETE" {
		delete(d.sessions, id)
		m.cancel()
	}
	if res.StatusCode/100 != 2 {
		http.Error(w, "UPSTREAM", res.StatusCode)
		return
	}
	switch {
	case offer || audio:
		var result struct {
			ID  string `json:"sessionID,omitempty"`
			SDP string `json:"sdp"`
		}
		if json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&result) != nil {
			http.Error(w, "SDP", 502)
			return
		}
		if offer {
			id = result.ID
			if !sessionID.MatchString(id) || d.sessions[id] != nil {
				http.Error(w, "SESSION", 502)
				return
			}
			_, port, e := rewrite(result.SDP, netip.AddrPortFrom(loop, 1024), true)
			if e != nil {
				http.Error(w, "SDP", 502)
				return
			}
			m.target = netip.AddrPortFrom(loop, port)
			if d.open(stream, m) != nil {
				http.Error(w, mediaError.Error(), 502)
				return
			}
			if d.sessions == nil {
				d.sessions = make(map[string]*media)
			}
			d.sessions[id] = m
		}
		fixed, port, e := rewrite(result.SDP, m.public, true)
		if e != nil || port != m.target.Port() {
			http.Error(w, "SDP", 502)
			return
		}
		result.SDP = fixed
		jsonReply(w, 200, result)
	case path == "/api/status":
		var obj map[string]any
		if json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&obj) != nil {
			http.Error(w, "STATUS", 502)
			return
		}
		safe := map[string]any{"virtualDisplays": false, "displayModes": false}
		for _, k := range []string{"name", "deviceType", "platform", "screenRecording", "accessibility", "displays", "codecs"} {
			safe[k] = obj[k]
		}
		jsonReply(w, 200, safe)
	case index:
		data, e := io.ReadAll(io.LimitReader(res.Body, 2<<20))
		data = inlineStatus.ReplaceAll(data, nil)
		if e != nil || bytes.Contains(data, []byte("window.__trInitialStatus=")) {
			http.Error(w, "INDEX", 502)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(data)
	default:
		for _, k := range []string{"Content-Type", "Content-Disposition", "Content-Length"} {
			if v := res.Header.Get(k); v != "" {
				w.Header().Set(k, v)
			}
		}
		w.WriteHeader(res.StatusCode)
		io.Copy(w, res.Body)
	}
}

// 只讓第一個符合來源條件的 UDP 端點收發這次連線的封包。
func relay(ctx context.Context, s net.PacketConn, allow func(netip.AddrPort) bool, other io.ReadWriteCloser, limit int) {
	closeBoth := func() { s.Close(); other.Close() }
	stop := context.AfterFunc(ctx, closeBoth)
	defer stop()
	defer closeBoth()
	var peer net.Addr
	buf := make([]byte, 65536)
	s.SetReadDeadline(time.Now().Add(time.Minute))
	for {
		n, addr, err := s.ReadFrom(buf)
		if err != nil {
			return
		}
		ap, e := netip.ParseAddrPort(addr.String())
		if e != nil || !allow(ap) || peer != nil && addr.String() != peer.String() {
			continue
		}
		if n > limit {
			return
		}
		if peer == nil {
			peer = addr
			go func() {
				defer closeBoth()
				b := make([]byte, 65536)
				for {
					n, e := other.Read(b)
					if e != nil || n > limit {
						return
					}
					if _, e = s.WriteTo(b[:n], peer); e != nil {
						return
					}
				}
			}()
		}
		s.SetReadDeadline(time.Now().Add(2 * time.Minute))
		if _, err = other.Write(buf[:n]); err != nil {
			return
		}
	}
}
