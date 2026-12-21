package main

import (
	"embed"
	"net/http"
	"strings"
)

//go:embed ui/*
var ui embed.FS

func page(w http.ResponseWriter, r *http.Request) {
	path := "ui" + r.URL.Path
	if path == "ui/" {
		path = "ui/index.html"
	}
	data, err := ui.ReadFile(path)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	switch path {
	case "ui/index.html":
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		html := strings.NewReplacer("{{version}}", version, "{{source}}", sourceLink()).Replace(string(data))
		w.Write([]byte(html))
		return
	case "ui/app.js":
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	case "ui/style.css":
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
	}
	w.Write(data)
}
