package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tailscale/tailcat"
)

func TestViewer(t *testing.T) {
	s := &session{ctx: t.Context(), login: rand.Text()}
	a := &launcher{viewer: s}
	if !ticketPattern.MatchString(s.login) {
		t.Fatal("ticket encoding")
	}
	for _, base := range []string{"http://node.net.ts.net:8443", "https://example.com:8443", "https://node.net.ts.net:8443/other", "tc-invalid"} {
		if _, err := a.connect(base + "#" + s.login); err == nil || err.Error() != "INVITE_INVALID" {
			t.Fatal(base)
		}
	}
	const origin = "http://local.localhost:3210"
	v := &viewerProxy{ctx: t.Context(), streams: map[string]*media{}}
	h := a.viewerHandler(s, origin, v, nil)
	code := s.login
	for _, status := range []int{200, 403} {
		r := httptest.NewRequest("POST", origin+"/enter", strings.NewReader("code="+code))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status || status == 200 && !w.Result().Cookies()[0].HttpOnly {
			t.Fatal("one-time login")
		}
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", origin+"/", nil))
	if w.Code != 403 {
		t.Fatal("missing cookie")
	}
	dials := 0
	v.dial = func(_ context.Context, p uint16) (tailcat.ConnPacketConn, error) {
		if p != 55001 {
			t.Fatal("port")
		}
		dials++
		return net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	}
	var first string
	for _, path := range []string{"/api/offer", "/api/sessions/test/audio"} {
		w := httptest.NewRecorder()
		jsonReply(w, 200, map[string]string{"sessionID": "test", "sdp": sample})
		res := w.Result()
		res.Request = httptest.NewRequest("POST", origin+path, nil)
		if err := v.modify(res); err != nil {
			t.Fatal(err)
		}
		var obj struct{ SDP string }
		if json.NewDecoder(res.Body).Decode(&obj) != nil || !strings.Contains(obj.SDP, "127.0.0.1") || strings.Contains(obj.SDP, "10.1.1.1") || first != "" && first != obj.SDP {
			t.Fatal(path)
		}
		res.Body.Close()
		first = obj.SDP
	}
	res := &http.Response{Request: httptest.NewRequest("DELETE", origin+"/api/sessions/test", nil), Body: io.NopCloser(strings.NewReader(""))}
	if v.modify(res) != nil || len(v.streams) != 0 || dials != 1 {
		t.Fatal("stream cleanup")
	}
}
