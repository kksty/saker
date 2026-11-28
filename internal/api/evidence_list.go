package api

import (
	"net/http"
	"strconv"

	"github.com/kksty/saker/internal/store"
)

func (s *Server) listEvidence(w http.ResponseWriter, r *http.Request) {
	if harnessSession(r) {
		http.NotFound(w, r)
		return
	}
	params := r.URL.Query()
	if !params.Has("limit") && !params.Has("cursor") && !params.Has("intent") && !params.Has("run") && !params.Has("referenced") {
		writeJSON(w, http.StatusOK, map[string]any{"evidence": s.Store.Evidence()})
		return
	}

	const maxLimit = 200
	query := store.EvidenceQuery{
		Limit: maxLimit, After: params.Get("cursor"),
		IntentID: params.Get("intent"), RunID: params.Get("run"),
	}
	if params.Has("limit") {
		limit, err := strconv.Atoi(params.Get("limit"))
		if err != nil || limit < 1 || limit > maxLimit {
			writeErr(w, http.StatusBadRequest, "limit 必须是 1 至 200 的整数")
			return
		}
		query.Limit = limit
	}
	if params.Has("referenced") {
		value := params.Get("referenced")
		if value != "true" && value != "false" {
			writeErr(w, http.StatusBadRequest, "referenced 必须是 true 或 false")
			return
		}
		referenced := value == "true"
		query.Referenced = &referenced
	}

	page, ok := s.Store.EvidencePage(query)
	if !ok {
		writeErr(w, http.StatusBadRequest, "证据列表游标已失效，请刷新列表")
		return
	}
	writeJSON(w, http.StatusOK, page)
}
