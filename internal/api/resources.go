package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/resource"
)

type resourceRuntime struct{ s *Server }

func (r resourceRuntime) BrowserCommandActive(accessID string) bool {
	return r.s.browserActive[accessID]
}

func (r resourceRuntime) BrowserControlPending(accessID string) (bool, error) {
	control, err := r.s.browserControlState(accessID)
	return control.Pending, err
}

func (s *Server) resourceProjection() *resource.Service {
	return &resource.Service{
		Cases:   s.CaseRoot,
		Ledger:  s.Store,
		Runtime: resourceRuntime{s},
	}
}

func (s *Server) registerResourceRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/resources", s.listResources)
	mux.HandleFunc("GET /api/resources/{id}", s.getResource)
}

func (s *Server) listResources(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	intentID := strings.TrimSpace(query.Get("intent"))
	kind := strings.TrimSpace(query.Get("kind"))
	if kind != "" && !model.IsResourceKind(kind) {
		writeErr(w, http.StatusBadRequest, "未知的资源类型："+kind)
		return
	}
	if id, agent := identityOf(r); agent {
		if intentID == "" {
			intentID = id.IntentID
		}
		if intentID != id.IntentID {
			writeErr(w, http.StatusForbidden, "只能读取自己意图的资源")
			return
		}
	}
	s.accessMu.Lock()
	rows, err := s.resourceProjection().List(intentID, kind)
	s.accessMu.Unlock()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "读取资源投影失败："+err.Error())
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"resources": rows,
		"total":     len(rows),
		"intent_id": intentID,
		"kind":      kind,
	})
}

func (s *Server) getResource(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, _, err := resource.SplitID(id); err != nil {
		writeErr(w, http.StatusBadRequest, "资源 id 无效")
		return
	}
	s.accessMu.Lock()
	row, ok, err := s.resourceProjection().Get(id)
	s.accessMu.Unlock()
	switch {
	case errors.Is(err, resource.ErrInvalidID):
		writeErr(w, http.StatusBadRequest, "资源 id 无效")
		return
	case err != nil:
		writeErr(w, http.StatusInternalServerError, "读取资源投影失败："+err.Error())
		return
	}
	if ident, agent := identityOf(r); agent {
		if !ok || row.IntentID == "" || row.IntentID != ident.IntentID {
			writeErr(w, http.StatusNotFound, "资源不存在")
			return
		}
	}
	if !ok {
		writeErr(w, http.StatusNotFound, "资源不存在")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"resource": row})
}
