package api

import (
	"net/http"
	"runtime"

	"github.com/kksty/saker/internal/platform"
)

func platformBoundaryReport() platform.BoundaryReport {
	return platform.Report(runtime.GOOS, runtime.GOARCH)
}

func (s *Server) platformBoundary(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, platformBoundaryReport())
}

func (s *Server) registerPlatformBoundary(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/platform-boundary", s.platformBoundary)
}
