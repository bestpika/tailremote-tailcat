package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestManagement(t *testing.T) {
	const addr = "127.0.0.1:7450"
	a := &launcher{dir: t.TempDir(), auth: "private"}
	h := a.management(addr, "cli", http.NotFoundHandler())
	call := func(method, path, auth, body, origin string, want int) string {
		t.Helper()
		r := httptest.NewRequest(method, "http://"+addr+"/v1/"+path, strings.NewReader(body))
		r.Header.Set("Origin", origin)
		r.Header.Set("Authorization", "Bearer "+auth)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s %d", path, w.Code)
		}
		return w.Body.String()
	}
	call("GET", "status", "", "", "", 403)
	call("GET", "status", "cli", "", "http://evil.invalid", 403)
	code := call("POST", "code", "cli", "", "", 200)
	var login struct{ Token string }
	json.Unmarshal([]byte(call("POST", "login", "", code, "http://"+addr, 200)), &login)
	call("POST", "login", "", code, "", 403)
	call("POST", "code", login.Token, "", "", 403)
	if strings.Contains(call("GET", "status", login.Token, "", "", 200), "private") {
		t.Fatal("登入網址外洩")
	}
	for _, body := range []string{`{"modes":["foo"]}`, `{"modes":["tailcat","tailcat"]}`, `{"modes":["tailcat"],"source":"unknown"}`, `{"modes":["tailcat"]} {}`} {
		call("POST", "shares", login.Token, body, "", 400)
	}
	call("POST", "connections", login.Token, `{"invitation":"invalid"}`, "", 400)
	call("DELETE", "shares/all", "cli", "", "", 200)
}
