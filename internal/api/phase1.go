package api

import (
	"net/http"
	"time"
)

func serverTime(w http.ResponseWriter, r *http.Request) {
	now := time.Now()
	_, offset := now.Zone()
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"now": now, "unix_ms": now.UnixMilli(), "utc_offset_seconds": offset})
}

func (s *Server) phase1Summary(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ledger := s.Store.LedgerHealth()
	if s.Metrics == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"enabled": false,
			"ledger":  ledger,
			"reason":  "sidecar 不可用（项目目录为空或 metrics/ 不可写）",
		})
		return
	}
	out := s.Metrics.Summary()
	writeJSON(w, http.StatusOK, map[string]any{
		"enabled": true,
		"ledger":  ledger,
		"summary": out,
	})
}
