package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/tailscale/tailcat"
	"tailscale.com/types/key"
)

var funnelURL = regexp.MustCompile(`^https://[a-z0-9-]+\.[a-z0-9-]+\.ts\.net:8443$`)
var ticketPattern = regexp.MustCompile(`^[A-Z2-7]{26}$`)

func validAddress(addr tailcat.Addr) bool {
	info, err := tailcat.ParseAddr(addr)
	return err == nil && !info.ServerPublic.IsZero() && !info.PresharedKey.IsZero() && len(info.Region) > 0
}

func (a *launcher) connect(inv string) (connection, error) {
	base, ticket, _ := strings.Cut(strings.TrimSpace(inv), "#")
	mode := "tailcat"
	base = strings.TrimSuffix(base, "/")
	if funnelURL.MatchString(base) {
		mode = "funnel"
	}
	if !ticketPattern.MatchString(ticket) || mode == "tailcat" && !validAddress(tailcat.Addr(base)) {
		return connection{}, errors.New("INVITE_INVALID")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.viewer != nil && a.viewer.ctx.Err() == nil {
		return connection{}, errors.New("BUSY")
	}
	k := key.NewNode()
	s := &session{connection: connection{ID: rand.Text()[:12], Mode: mode, State: "connecting", Route: "unknown", Peer: k.Public().UntypedHexString()[:16]}}
	s.ctx, s.cancel = context.WithCancel(context.Background())
	a.viewer = s
	go a.view(s, k, base, ticket)
	return s.connection, nil
}

func tailTransport(c *tailcat.Client) *http.Transport {
	return &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		return c.DialTCPPort(ctx, 80)
	}}
}

func exchangeKey(ctx context.Context, mode, base, ticket string, k key.NodePrivate) (grant, error) {
	ctx, cancel := context.WithTimeout(ctx, 100*time.Second)
	defer cancel()
	tr := &http.Transport{}
	if mode == "tailcat" {
		c := &tailcat.Client{Server: tailcat.Addr(base), Logf: quiet}
		defer c.Close()
		tr = tailTransport(c)
		base = "http://pair"
	}
	defer tr.CloseIdleConnections()
	body, _ := json.Marshal(exchange{ticket, k.Public()})
	req, _ := http.NewRequestWithContext(ctx, "POST", base+"/pair/v1/exchange", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	res, err := tr.RoundTrip(req)
	if err != nil {
		return grant{}, err
	}
	defer res.Body.Close()
	var g grant
	if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 65536)).Decode(&g) != nil || !time.Now().Before(g.Expires) || !validAddress(g.Addr) {
		return grant{}, errors.New("PAIR_DENIED")
	}
	return g, nil
}

func (a *launcher) view(s *session, k key.NodePrivate, base, ticket string) {
	defer func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.viewer == s {
			s.State = "failed"
			s.Error = &problem{"CONNECTION_LOST", "配對未獲核准或連線中斷，請重新取得邀請。"}
			s.URL = ""
		}
		s.cancel()
	}()
	g, err := exchangeKey(s.ctx, s.Mode, base, ticket, k)
	if err != nil {
		return
	}
	c := &tailcat.Client{Key: k, Server: g.Addr, Logf: quiet}
	defer c.Close()
	tr := tailTransport(c)
	defer tr.CloseIdleConnections()
	ping := func(ctx context.Context, path string) bool {
		ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
		defer cancel()
		req, _ := http.NewRequestWithContext(ctx, "POST", "http://desktop/"+path, nil)
		res, err := tr.RoundTrip(req)
		if err != nil {
			return false
		}
		res.Body.Close()
		return res.StatusCode == 204
	}
	if !ping(s.ctx, "heartbeat") {
		return
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		ping(ctx, "end")
	}()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return
	}
	origin := "http://" + strings.ToLower(rand.Text()) + ".localhost:" + strings.Split(l.Addr().String(), ":")[1]
	a.mu.Lock()
	s.URL = origin
	s.State = "connected"
	a.mu.Unlock()
	v := &viewerProxy{ctx: s.ctx, dial: c.DialUDPPort, streams: map[string]*media{}}
	serveHTTP(s.ctx, l, a.viewerHandler(s, origin, v, tr))
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-time.After(15 * time.Second):
			if !ping(s.ctx, "heartbeat") {
				return
			}
		}
	}
}

type viewerProxy struct {
	ctx     context.Context
	dial    func(context.Context, uint16) (tailcat.ConnPacketConn, error)
	mu      sync.Mutex
	streams map[string]*media
}

func (a *launcher) viewerHandler(s *session, origin string, v *viewerProxy, tr http.RoundTripper) http.Handler {
	secret := rand.Text()
	proxy := httputil.ReverseProxy{
		Transport: tr, ErrorLog: log.New(io.Discard, "", 0),
		Rewrite: func(p *httputil.ProxyRequest) {
			p.Out.URL.Scheme = "http"
			p.Out.URL.Host = "desktop"
			p.Out.Host = "desktop"
			for _, h := range []string{"Cookie", "Authorization", "Origin", "Referer", "Accept-Encoding"} {
				p.Out.Header.Del(h)
			}
		},
		ModifyResponse: v.modify,
		ErrorHandler:   func(w http.ResponseWriter, _ *http.Request, _ error) { http.Error(w, "MEDIA_UNREACHABLE", 502) },
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Frame-Options", "DENY")
		if "http://"+r.Host != origin || s.ctx.Err() != nil {
			http.NotFound(w, r)
			return
		}
		if r.URL.Path == "/enter" && r.Method == "POST" {
			r.Body = http.MaxBytesReader(w, r.Body, 512)
			code := r.PostFormValue("code")
			a.mu.Lock()
			ok := a.viewer == s && code != "" && code == s.login
			if ok {
				s.login = ""
			}
			a.mu.Unlock()
			if ok {
				http.SetCookie(w, &http.Cookie{Name: "desktop", Value: secret, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode})
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				io.WriteString(w, `<!doctype html><meta http-equiv="refresh" content="0;url=/"><a href="/">開啟桌面</a>`)
				return
			}
			http.Error(w, "DENIED", 403)
			return
		}
		cookie, err := r.Cookie("desktop")
		if err != nil || cookie.Value != secret || !sameSite(r, origin) || r.URL.Path == "/heartbeat" || r.URL.Path == "/end" {
			http.Error(w, "DENIED", 403)
			return
		}
		proxy.ServeHTTP(w, r)
	})
}

func (v *viewerProxy) modify(res *http.Response) error {
	res.Header.Del("Set-Cookie")
	r := res.Request
	path := r.URL.Path
	id, sessionPath := strings.CutPrefix(path, "/api/sessions/")
	if sessionPath && r.Method == "DELETE" {
		v.mu.Lock()
		if m := v.streams[id]; m != nil {
			m.cancel()
			delete(v.streams, id)
		}
		v.mu.Unlock()
	}
	offer := path == "/api/offer"
	if res.StatusCode != 200 || r.Method != "POST" || !offer && !(sessionPath && strings.HasSuffix(id, "/audio")) {
		return nil
	}
	defer res.Body.Close()
	var result struct {
		ID  string `json:"sessionID,omitempty"`
		SDP string `json:"sdp"`
	}
	if json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&result) != nil {
		return mediaError
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	m := v.streams[strings.TrimSuffix(id, "/audio")]
	if offer {
		if !sessionID.MatchString(result.ID) || v.streams[result.ID] != nil {
			return mediaError
		}
		s, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			return err
		}
		m = &media{socket: s, public: s.LocalAddr().(*net.UDPAddr).AddrPort()}
	} else if m == nil {
		return mediaError
	}
	sdp, port, err := rewrite(result.SDP, m.public, true)
	if err != nil || !offer && port != m.target.Port() {
		if offer {
			m.socket.Close()
		}
		return mediaError
	}
	if offer {
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		c, err := v.dial(ctx, port)
		cancel()
		if err != nil {
			m.socket.Close()
			return err
		}
		ctx, m.cancel = context.WithCancel(v.ctx)
		m.target = netip.AddrPortFrom(loop, port)
		v.streams[result.ID] = m
		go relay(ctx, m.socket, func(p netip.AddrPort) bool { return p.Addr() == loop }, c, tailcat.MaxUDPPayload)
	}
	result.SDP = sdp
	body, _ := json.Marshal(result)
	res.Header.Del("Content-Length")
	res.ContentLength = int64(len(body))
	res.Body = io.NopCloser(bytes.NewReader(body))
	return nil
}
