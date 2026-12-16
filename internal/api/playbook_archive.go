package api

import (
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/kksty/saker/internal/retrieval"
)

// archivePlaybook archives or restores one entry. Both directions are explicit
// curation, open to the operator, the commander and an executor, and each
// leaves one curation record. The version is required: the caller read the row
// to decide, so an entry that moved since then is re-read rather than
// overwritten.
func (s *Server) archivePlaybook(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Archived  *bool      `json:"archived"`
		UpdatedAt *time.Time `json:"updated_at"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		writeErr(w, 400, "invalid json")
		return
	}
	if req.Archived == nil {
		writeErr(w, 400, "archived is required")
		return
	}
	if req.UpdatedAt == nil {
		writeErr(w, 400, "缺少 updated_at：请先 GET 打法，带上读到的 updated_at")
		return
	}
	c := s.caller(r)
	out, err := s.Store.ArchivePlaybook(r.PathValue("id"), *req.UpdatedAt, *req.Archived, senderOf(r))
	if err != nil {
		writePlaybookCurationError(w, r.PathValue("id"), err)
		return
	}
	text := "归档"
	if !*req.Archived {
		text = "恢复"
	}
	if c.agent {
		s.recordActionFor(c.runID, "playbook_archive", out.ID, text)
	} else {
		s.recordAction("playbook_archive", out.ID, text)
	}
	writeJSON(w, 200, out)
}

func (s *Server) playbookHistory(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	out, err := retrieval.History(s.Store, "playbook", r.PathValue("id"), r.URL.Query().Get("cursor"), limit)
	if err != nil {
		retrievalError(w, err)
		return
	}
	writeJSON(w, 200, out)
}
