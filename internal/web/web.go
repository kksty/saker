package web

import (
	"embed"
	"io/fs"
	"net/http"
	"strings"
)

//go:embed static
var files embed.FS

func sub() fs.FS {
	s, err := fs.Sub(files, "static")
	if err != nil {
		panic(err)
	}
	return s
}

const assetCache = "public, max-age=31536000, immutable"

func Static() http.Handler {
	root := sub()
	serve := http.FileServer(http.FS(root))
	return http.StripPrefix("/static/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		if strings.HasPrefix(r.URL.Path, "assets/") {
			if info, err := fs.Stat(root, r.URL.Path); err == nil && info.Mode().IsRegular() {
				w.Header().Set("Cache-Control", assetCache)
			}
		}
		serve.ServeHTTP(w, r)
	}))
}

func Index() http.HandlerFunc {
	index, err := files.ReadFile("static/index.html")
	if err != nil {
		panic(err)
	}
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(index)
	}
}

func Wall() http.HandlerFunc {
	wall, err := files.ReadFile("static/wall/index.html")
	if err != nil {
		panic(err)
	}
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(wall)
	}
}

func Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /{$}", Index())
	mux.Handle("GET /static/", Static())
}
