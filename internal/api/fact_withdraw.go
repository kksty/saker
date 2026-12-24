package api

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/kksty/saker/internal/collab"
)

func (s *Server) withdrawFact(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	f, ok := s.Store.FactByID(id)
	if !ok {
		writeErr(w, http.StatusNotFound, "fact not found")
		return
	}
	var body struct {
		Reason string `json:"reason"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "请求体不是合法 JSON")
		return
	}
	reason := strings.TrimSpace(body.Reason)
	if reason == "" {
		writeErr(w, http.StatusBadRequest, "撤回必须写理由：说明为什么这条记录不应保留")
		return
	}
	actor, runID := collab.OperatorID, ""
	c := s.caller(r)
	if c.agent {
		if c.participant == collab.CommanderID {
			writeErr(w, http.StatusForbidden, "指挥官不能撤回事实：证据由执行者与操作员负责")
			return
		}
		if f.IntentID == "" || c.participant != collab.ParticipantID(f.IntentID) {
			writeErr(w, http.StatusForbidden, "只能撤回自己意图声明的事实")
			return
		}
		actor, runID = c.participant, c.runID
	}
	out, err := s.Store.WithdrawFact(id, actor, runID, reason)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.routeAndDeliver()
	if c.agent {
		s.recordActionFor(c.runID, "withdraw", id, reason)
	} else {
		s.recordAction("withdraw", id, reason)
	}
	writeJSON(w, http.StatusOK, map[string]any{"fact": out})
}
