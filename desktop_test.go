package main

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
)

const sample = "v=0\r\nm=video 55001 UDP/TLS/RTP/SAVPF 99\r\nc=IN IP4 10.1.1.1\r\na=ice-ufrag:abcd\r\na=fingerprint:sha-256 FF\r\na=candidate:1 1 udp 1 10.1.1.1 55001 typ host\r\nm=audio 55001 UDP/TLS/RTP/SAVPF 23\r\n"

func TestDesktop(t *testing.T) {
	if _, _, e := rewrite(strings.Replace(sample, "audio 55001", "audio 55002", 1), netip.AddrPortFrom(loop, 3333), true); e == nil {
		t.Fatal("accepted mixed ports")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "tr_direct=internal" || r.Header.Get("Origin") != "http://"+r.Host {
			t.Error("credentials")
		}
		w.Header().Set("Set-Cookie", "private")
		switch r.URL.Path {
		case "/":
			io.WriteString(w, "<script>window.__trInitialStatus={private:1};</script>ok")
		case "/api/status":
			io.WriteString(w, `{"displays":[],"codecs":["H265","H264"],"sessions":["private"],"direct":{"token":"private"}}`)
		case "/api/offer", "/api/sessions/ok/audio":
			b, _ := io.ReadAll(r.Body)
			if strings.Contains(string(b), "clientId") || strings.Contains(string(b), "10.1.1.1") {
				t.Error("unsafe offer")
			}
			jsonReply(w, 200, map[string]string{"sdp": sample, "sessionID": "ok"})
		case "/api/sessions/ok":
			if r.Method != "DELETE" {
				t.Error("method")
			}
		default:
			t.Errorf("unexpected upstream %s", r.URL.Path)
		}
	}))
	defer srv.Close()
	d := desktop{ctx: t.Context(), host: &host{base: srv.URL, cookie: "tr_direct=internal"}, open: func(_ context.Context, m *media) error {
		if m.target.String() != "127.0.0.1:55001" {
			t.Error("target")
		}
		m.public = netip.MustParseAddrPort("100.64.1.1:5555")
		return nil
	}}
	defer d.close()
	for _, op := range []string{"GET /", "GET /api/status", "POST /api/offer", "POST /api/sessions/ok/audio", "DELETE /api/sessions/ok", "DELETE /api/sessions/ok", "GET /api/sessions/other/stats", "POST /api/direct", "GET /display/../api/status"} {
		method, path, _ := strings.Cut(op, " ")
		b, _ := json.Marshal(map[string]string{"sdp": sample, "clientId": "foreign"})
		r := httptest.NewRequest(method, path, strings.NewReader(string(b)))
		r.Header.Set("Cookie", "foreign")
		w := httptest.NewRecorder()
		d.ServeHTTP(w, r)
		body := w.Body.String()
		if path == "/api/status" && !strings.Contains(body, `"codecs":["H265","H264"]`) {
			t.Fatal("缺少上游編碼能力")
		}
		if w.Header().Get("Set-Cookie") != "" || strings.Contains(body, "private") || strings.Contains(body, "10.1.1.1") {
			t.Fatal(op)
		}
		if method == "POST" && path != "/api/direct" && (!strings.Contains(body, "100.64.1.1 5555") || !strings.Contains(body, "fingerprint:sha-256 FF")) {
			t.Fatal(op, body)
		}
		if strings.Contains(path, "other") || strings.Contains(path, "..") || path == "/api/direct" {
			if w.Code != 404 {
				t.Fatal(op)
			}
		}
	}
}

func TestUDPRelay(t *testing.T) {
	s, e := net.ListenPacket("udp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	c, e := net.Dial("udp4", s.LocalAddr().String())
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	a, b := net.Pipe()
	defer b.Close()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		relay(ctx, s, func(p netip.AddrPort) bool { return p.Addr() == loop }, a, 1232)
	}()
	deadline := time.Now().Add(3 * time.Second)
	c.SetDeadline(deadline)
	b.SetDeadline(deadline)
	buf := make([]byte, 16)
	for _, pair := range [][2]net.Conn{{c, b}, {b, c}} {
		if _, e := pair[0].Write([]byte("ping")); e != nil {
			t.Fatal(e)
		}
		if n, e := pair[1].Read(buf); e != nil || string(buf[:n]) != "ping" {
			t.Fatal(e)
		}
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("relay not revoked")
	}
}
