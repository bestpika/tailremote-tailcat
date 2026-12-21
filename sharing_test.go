package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPairing(t *testing.T) {
	a := &launcher{dir: t.TempDir(), entries: map[string]*entry{}}
	for _, mode := range modes {
		e := &entry{share: share{Mode: mode, State: "ready"}, origin: "https://test.net.ts.net:8443"}
		e.ctx, e.stop = context.WithCancel(t.Context())
		a.entries[mode] = e
	}
	defer a.stop("all")
	e := a.entries["funnel"]
	h := a.pair(e, e.origin)
	for _, path := range []string{"/api/status", "/v1/status", "/app.js", "/api/offer", "/pair/v1/exchange"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", e.origin+path, nil))
		if w.Code != 404 {
			t.Fatal(path)
		}
	}
	inv, err := a.invite(t.Context(), "funnel")
	if err != nil || strings.Contains(inv.Value, "tc:") {
		t.Fatal("invitation")
	}
	_, token, _ := strings.Cut(inv.Value, "#")
	r := httptest.NewRequest("POST", "/", nil)
	if a.request(r, e, "wrong", "peer") != nil {
		t.Fatal("ticket")
	}
	ch := make(chan *session, 1)
	go func() { ch <- a.request(r, e, token, "peer") }()
	for i := 0; i < 100 && len(a.snapshot().Connections) == 0; i++ {
		time.Sleep(time.Millisecond)
	}
	st := a.snapshot()
	if len(st.Connections) != 1 {
		t.Fatal("no request")
	}
	id := st.Connections[0].ID
	if a.request(r, a.entries["tsnet"], "", "other") != nil || a.decide("wrong", true) || !a.decide(id, true) || a.decide(id, true) {
		t.Fatal("approval")
	}
	if <-ch == nil {
		t.Fatal("denied")
	}
	a.stop("tailcat")
	if len(a.snapshot().Connections) != 1 {
		t.Fatal("lost unrelated session")
	}
	if !a.disconnect(id) || a.request(r, e, token, "peer") != nil {
		t.Fatal("replay")
	}
	e.ticket = token
	e.until = time.Now().Add(-time.Second)
	if a.request(r, e, token, "peer") != nil {
		t.Fatal("expired")
	}
	e.until = time.Now().Add(time.Minute)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if a.request(r.WithContext(ctx), e, token, "peer") != nil || len(a.snapshot().Connections) != 0 {
		t.Fatal("cancel")
	}
	a.stop("funnel")
	if _, err := a.invite(t.Context(), "funnel"); err == nil {
		t.Fatal("stopped")
	}
}

func TestPartialAndOrigin(t *testing.T) {
	a := &launcher{dir: t.TempDir(), entries: map[string]*entry{}}
	e := &entry{share: share{Mode: "tailcat", State: "ready"}}
	e.ctx, e.stop = context.WithCancel(t.Context())
	a.entries[e.Mode] = e
	a.entries["tsnet"] = &entry{share: share{Mode: "tsnet", State: "failed"}, ctx: t.Context(), stop: func() {}}
	a.stop("tsnet")
	if a.snapshot().Shares[0].State != "ready" {
		t.Fatal("partial")
	}
	a.stop("all")
	for _, origin := range []string{"https://example.ts.net:8443", "", "null"} {
		r := httptest.NewRequest(http.MethodPost, "https://example.ts.net/", nil)
		r.Header.Set("Origin", origin)
		if sameSite(r, "https://example.ts.net") {
			t.Fatal("cross origin")
		}
	}
}
