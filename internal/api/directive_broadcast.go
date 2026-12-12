package api

import (
	"fmt"
	"log"
	"net/http"
	"strings"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/model"
)

// broadcastExecutorDirective writes one IOA record per live direction. IOA is
// the message store, so there is no batch row to persist: the recipient set is
// the live directions at send time, and each send carries a stable application
// id derived from the operator's key, so retrying the same request does not
// duplicate a record the projection already has.
//
// The commander is told what the operator said to its executors, the same way a
// single-direction directive escalates: one kind=escalation record that points
// at the batch and restates the text with the delivery count. The commander's
// contract includes judging whether the operator's messages were followed, and a
// silent broadcast hides that input.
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
	failed, written := 0, 0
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
			// created is the projection's answer, so a replay reports false. The
			// recipient still has the record; written counts the sends that landed
			// (including a folded replay) for the commander's summary.
			item.Created = created
			item.Message = &msg
			written++
		}
		results = append(results, item)
	}
	batchID := messageEventID("broadcast-batch\x00" + s.projectID() + "\x00" + key)
	created := false
	for _, item := range results {
		if item.Created {
			created = true
			break
		}
	}
	s.recordAction("directive_broadcast", batchID, text)
	response := map[string]any{
		"kind": "broadcast", "target": "executors", "batch_id": batchID,
		"recipients": results, "failed": failed, "total": len(results),
		"persistent": false, "created": created,
	}
	// The escalation is one record per key: a retry reuses its event id and the
	// projection folds it, so the commander is not told twice.
	escalation, escErr := s.sendOutgoing(r.Context(), outgoingMessage{
		To: collab.CommanderID, From: collab.OperatorID, Kind: "escalation",
		Text: "操作员向全体执行者群发了一条消息，原文：\n" + text +
			fmt.Sprintf("\n送达：%d 条意图已写入，%d 条未写入。", written, failed),
		EventID:   messageEventID("broadcast-escalation\x00" + s.projectID() + "\x00" + key),
		InReplyTo: batchID,
	})
	if escErr != nil {
		// The executor half already landed; the commander's copy is a notice, not
		// a condition of delivery. The console must not claim it was written.
		log.Printf("broadcast %s: 上报指挥官失败：%v", batchID, escErr)
	} else {
		response["escalation"] = map[string]any{"id": escalation.ID}
	}
	writeJSON(w, http.StatusAccepted, response)
}
