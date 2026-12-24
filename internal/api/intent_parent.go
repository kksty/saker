package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/store"
)

type intentParentRequest struct {
	ParentIntentID *string `json:"parent_intent_id"`
}

func (s *Server) setIntentParent(w http.ResponseWriter, r *http.Request) {
	var req intentParentRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "意图上级请求不是有效 JSON")
		return
	}
	if req.ParentIntentID == nil {
		writeErr(w, http.StatusBadRequest, "缺少 parent_intent_id；移出上级请传空字符串")
		return
	}
	id := r.PathValue("id")
	if ident, ok := identityOf(r); ok && collab.RoleOf(ident.ParticipantID) != collab.RoleCommander {
		target, exists := s.Store.GetIntent(id)
		if !exists {
			writeErr(w, http.StatusNotFound, "intent not found")
			return
		}
		if ident.ParticipantID != collab.ParticipantID(id) && target.CreatedBy != ident.ParticipantID {
			writeJSON(w, http.StatusForbidden, map[string]any{
				"error": "只能调整自己的意图的上级", "code": "intent_parent_denied",
			})
			return
		}
	}
	before, _ := s.Store.GetIntent(id)
	in, err := s.Store.SetIntentParent(id, *req.ParentIntentID)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrIntentEditNotFound):
			writeErr(w, http.StatusNotFound, "intent not found")
		case errors.Is(err, store.ErrIntentParentNotFound):
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "code": "intent_parent_not_found"})
		case errors.Is(err, store.ErrIntentParentSelf), errors.Is(err, store.ErrIntentParentCycle):
			writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "code": "intent_parent_cycle"})
		default:
			writeErr(w, http.StatusInternalServerError, err.Error())
		}
		return
	}
	if strings.TrimSpace(before.ParentIntentID) != in.ParentIntentID {
		text := "上级意图设为 " + in.ParentIntentID
		if in.ParentIntentID == "" {
			text = "移出上级意图 " + strings.TrimSpace(before.ParentIntentID)
		}
		if ident, ok := identityOf(r); ok {
			s.recordActionFor(ident.RunID, "intent_parent", in.ID, text)
		} else {
			s.recordAction("intent_parent", in.ID, text)
		}
	}
	writeJSON(w, http.StatusOK, in)
}
