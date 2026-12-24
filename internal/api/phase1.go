package api

import (
	"net/http"
)

func (s *Server) phase1Summary(w http.ResponseWriter, r *http.Request) {
	if s.Metrics == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"enabled": false,
			"reason":  "sidecar 不可用（项目目录为空或 metrics/ 不可写）",
		})
		return
	}
	out := s.Metrics.Summary()
	writeJSON(w, http.StatusOK, map[string]any{
		"enabled": true,
		"summary": out,
	})
}
