package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"time"
)

func (a *launcher) management(addr, cli string, page http.Handler) http.Handler {
	mux := http.NewServeMux()
	browser := rand.Text()
	var code string
	var expires time.Time
	fail := func(w http.ResponseWriter, status int, key, message string) {
		jsonReply(w, status, problem{key, message})
	}
	invalid := func(w http.ResponseWriter) {
		fail(w, 400, "INVALID_REQUEST", "請檢查操作、入口及參數。")
	}
	gone := func(w http.ResponseWriter) {
		fail(w, 409, "NOT_READY", "要求已失效或尚未連線，請重新查詢狀態。")
	}
	deny := func(w http.ResponseWriter) {
		fail(w, 403, "DENIED", "請在本機執行 gui 取得新的登入碼。")
	}
	read := func(w http.ResponseWriter, r *http.Request, v any) bool {
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
		d.DisallowUnknownFields()
		return d.Decode(v) == nil && d.Decode(new(any)) == io.EOF
	}
	mux.HandleFunc("POST /v1/code", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+cli {
			deny(w)
			return
		}
		a.mu.Lock()
		code = rand.Text()[:12]
		expires = time.Now().Add(2 * time.Minute)
		out := map[string]string{"code": code}
		a.mu.Unlock()
		jsonReply(w, 200, out)
	})
	mux.HandleFunc("POST /v1/login", func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Code string }
		if !read(w, r, &body) {
			invalid(w)
			return
		}
		a.mu.Lock()
		ok := code != "" && code == body.Code && time.Now().Before(expires)
		if ok {
			code = ""
		}
		a.mu.Unlock()
		if !ok {
			deny(w)
			return
		}
		jsonReply(w, 200, map[string]string{"token": browser})
	})
	mux.HandleFunc("GET /v1/status", func(w http.ResponseWriter, r *http.Request) {
		jsonReply(w, 200, a.snapshot())
	})
	mux.HandleFunc("GET /v1/authorization", func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		url := a.auth
		a.mu.Unlock()
		jsonReply(w, 200, map[string]string{"url": url})
	})
	mux.HandleFunc("POST /v1/shares", func(w http.ResponseWriter, r *http.Request) {
		body := struct {
			Modes  []string
			Source string
		}{Source: "running"}
		if !read(w, r, &body) || len(body.Modes) == 0 || !slices.Contains([]string{"running", "installed", "portable"}, body.Source) {
			invalid(w)
			return
		}
		for i, m := range body.Modes {
			if !slices.Contains(modes, m) || slices.Contains(body.Modes[:i], m) {
				invalid(w)
				return
			}
		}
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
		defer cancel()
		a.start(ctx, body.Modes, body.Source)
		jsonReply(w, 200, a.snapshot())
	})
	mux.HandleFunc("DELETE /v1/shares/{mode}", func(w http.ResponseWriter, r *http.Request) {
		mode := r.PathValue("mode")
		if mode != "all" && !slices.Contains(modes, mode) {
			invalid(w)
			return
		}
		a.stop(mode)
		jsonReply(w, 200, a.snapshot())
	})
	mux.HandleFunc("POST /v1/invitations", func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Mode string }
		if !read(w, r, &body) || body.Mode != "tailcat" && body.Mode != "funnel" {
			invalid(w)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		i, err := a.invite(ctx, body.Mode)
		if err != nil {
			fail(w, 409, err.Error(), "請檢查入口及網路，確認無人控制後再建立邀請。")
			return
		}
		jsonReply(w, 201, i)
	})
	mux.HandleFunc("POST /v1/connections", func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Invitation string }
		if !read(w, r, &body) {
			invalid(w)
			return
		}
		c, err := a.connect(body.Invitation)
		if err != nil {
			fail(w, 400, err.Error(), "請確認邀請內容及是否已有連線。")
			return
		}
		jsonReply(w, 202, c)
	})
	mux.HandleFunc("POST /v1/requests/{id}/decision", func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Decision string }
		if !read(w, r, &body) || body.Decision != "approve" && body.Decision != "reject" {
			invalid(w)
			return
		}
		if !a.decide(r.PathValue("id"), body.Decision == "approve") {
			gone(w)
			return
		}
		w.WriteHeader(204)
	})
	mux.HandleFunc("DELETE /v1/sessions/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !a.disconnect(r.PathValue("id")) {
			gone(w)
			return
		}
		w.WriteHeader(204)
	})
	mux.HandleFunc("POST /v1/sessions/{id}/open", func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		s := a.viewer
		if s == nil || s.ID != r.PathValue("id") || s.State != "connected" || s.ctx.Err() != nil {
			a.mu.Unlock()
			gone(w)
			return
		}
		s.login = rand.Text()
		out := map[string]string{"url": s.URL + "/enter", "code": s.login}
		a.mu.Unlock()
		jsonReply(w, 200, out)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self' http://*.localhost:*")
		if r.Host != addr || r.URL.RawQuery != "" || r.Header.Get("Origin") != "" && r.Header.Get("Origin") != "http://"+addr {
			deny(w)
			return
		}
		if r.Method == "GET" && (r.URL.Path == "/" || r.URL.Path == "/app.js" || r.URL.Path == "/style.css") {
			page.ServeHTTP(w, r)
			return
		}
		auth := r.Header.Get("Authorization")
		if r.URL.Path != "/v1/login" && auth != "Bearer "+cli && auth != "Bearer "+browser {
			deny(w)
			return
		}
		mux.ServeHTTP(w, r)
	})
}
