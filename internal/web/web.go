// Package web serves the embedded pages: the single-page console and the
// read-only wall.
//
// Both are one set of static files for the whole instance; only the API is per
// project. Each page reads its project from its URL (/p/<id>/ for the console,
// /p/<id>/wall for the wall), so the asset paths stay absolute and the same HTML
// is served unchanged for any project.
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

// assetCache is safe because Vite puts a content hash in every asset filename:
// the URL changes whenever the bytes do. Without it a refresh revalidates every
// chunk (the xterm bundle is ~330 KB), which is exactly the reload the console
// should not pay for.
const assetCache = "public, max-age=31536000, immutable"

// Static serves /static/, at the instance root, for every project.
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

// Index serves the console shell at the root of a project. The HTML must be
// revalidated: it names the hashed assets of the running build.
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

// Wall serves the read-only wall shell at /wall of a project. Like Index, the
// HTML names the hashed assets of the running build and must be revalidated.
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

// Register mounts the whole console on a mux: index at /, assets below
// /static/. Used when a server and the page live in the same namespace.
func Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /{$}", Index())
	mux.Handle("GET /static/", Static())
}
