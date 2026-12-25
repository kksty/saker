package api

import (
	"net/http"
	"strings"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/model"
)

func (s *Server) broadcastExecutorDirective(w http.ResponseWriter, r *http.Request, text, key string) {
	key = strings.TrimSpace(key)
	if key == "" {
		writeErr(w, 400, "群发必须带 idempotency_key")
		return
	}
	type result struct {
		IntentID string         `json:"intent_id"`
		Message  *model.Message `json:"message,omitempty"`
		Created  bool           `json:"created"`
		Error    string         `json:"error,omitempty"`
	}
	results := make([]result, 0)
	failed := 0
	for _, in := range s.Store.ListIntents() {
		switch in.Status {
		case model.StatusPending, model.StatusRunning, model.StatusWaiting:
		default:
			continue
		}
		item := result{IntentID: in.ID}
		msg, created, err := s.sendOutgoingWithStatus(r.Context(), outgoingMessage{
			To: collab.ParticipantID(in.ID), From: collab.OperatorID, Kind: "directive", Text: text,
			EventID: messageEventID("broadcast\x00" + s.projectID() + "\x00" + in.ID + "\x00" + key),
		})
		if err != nil {
			item.Error = err.Error()
			failed++
		} else {
			item.Created = created
			item.Message = &msg
		}
		results = append(results, item)
	}
	batchID := messageEventID("broadcast-batch\x00" + s.projectID() + "\x00" + key)
	s.recordAction("directive_broadcast", batchID, text)
	writeJSON(w, http.StatusAccepted, map[string]any{"kind": "broadcast", "target": "executors", "batch_id": batchID, "recipients": results, "failed": failed, "total": len(results), "persistent": false})
}
