package api

import (
	"net/http"
	"os"
	"strings"
	"time"
)

func serverTime(w http.ResponseWriter, r *http.Request) {
	now := time.Now()
	zone, offset := now.Zone()
	timezone := strings.TrimSpace(now.Location().String())
	if timezone == "" || timezone == "Local" {
		if env := strings.TrimSpace(os.Getenv("TZ")); env != "" {
			timezone = env
		} else if zone != "" {
			timezone = zone
		}
	}
	if timezone == "" {
		timezone = now.Format("Z07:00")
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"now": now, "timezone": timezone, "zone": zone,
		"unix_ms": now.UnixMilli(), "utc_offset_seconds": offset,
	})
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
