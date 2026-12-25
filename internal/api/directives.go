package api

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

const maxDirectiveRunes = store.MaxInstructionRunes

type directiveRequest struct {
	Text           string `json:"text"`
	Target         string `json:"target"`
	IntentID       string `json:"intent_id"`
	Persistent     bool   `json:"persistent"`
	Steer          bool   `json:"steer"`
	IdempotencyKey string `json:"idempotency_key"`
}

type directiveResult struct {
	Kind        string               `json:"kind"`
	Target      string               `json:"target"`
	IntentID    string               `json:"intent_id,omitempty"`
	Persistent  bool                 `json:"persistent"`
	Created     bool                 `json:"created"`
	Delivery    string               `json:"delivery,omitempty"`
	Message     *model.Message       `json:"message,omitempty"`
	Instruction *model.Instruction   `json:"instruction,omitempty"`
	RunID       string               `json:"run_id,omitempty"`
	Escalation  *directiveEscalation `json:"escalation,omitempty"`
}

type directiveEscalation struct {
	ID       string `json:"id"`
	IntentID string `json:"intent_id"`
}

func (s *Server) operatorDirective(w http.ResponseWriter, r *http.Request) {
	var req directiveRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体不是合法 JSON", "code": "directive_invalid"})
		return
	}
	req.IdempotencyKey = strings.TrimSpace(req.IdempotencyKey)
	text := strings.TrimSpace(req.Text)
	if text == "" || len([]rune(text)) > maxDirectiveRunes {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("下发正文必须是 1–%d 字", maxDirectiveRunes), "code": "directive_invalid"})
		return
	}
	target := strings.ToLower(strings.TrimSpace(req.Target))
	switch target {
	case "commander", "project", "intent", "executors":
	default:
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "target 只能是 commander、project、intent 或 executors（群发）", "code": "directive_invalid"})
		return
	}
	if target == "commander" && (req.Persistent || req.Steer) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "发给指挥官只能是一次性提示；持续约束请选「整个项目」或某个意图", "code": "directive_invalid"})
		return
	}
	if target == "project" && !req.Persistent {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "一次性提示必须指定某个收件人（指挥官或意图）；整个项目只用于持续约束", "code": "directive_invalid"})
		return
	}
	if req.Persistent && req.Steer {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "持续约束不会换向；换向只用一次性下发", "code": "directive_invalid"})
		return
	}
	intentID := strings.TrimSpace(req.IntentID)
	if target == "executors" {
		if req.Persistent || req.Steer {
			writeErr(w, 400, "群发执行者只支持一次性提示")
			return
		}
		s.broadcastExecutorDirective(w, r, text, req.IdempotencyKey)
		return
	}
	if target == "intent" && intentID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "target=intent 时必须带 intent_id", "code": "directive_invalid"})
		return
	}
	if target == "commander" {
		s.writeCommanderDirective(w, r, text, req.IdempotencyKey)
		return
	}
	if target == "project" {
		s.writePersistentDirective(w, r, text, "project", "", req.IdempotencyKey)
		return
	}
	targetIntent, ok := s.Store.GetIntent(intentID)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "意图不存在：" + intentID, "code": "directive_target_missing"})
		return
	}
	if req.Persistent {
		s.writePersistentDirective(w, r, text, target, intentID, req.IdempotencyKey)
		return
	}
	if req.Steer {
		runID, err := s.SteerIntent(intentID, text, "")
		if err != nil {
			writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "code": "directive_steer_unavailable"})
			return
		}
		s.recordAction("steer", intentID, text)
		writeJSON(w, http.StatusAccepted, directiveResult{
			Kind: "steer", Target: target, IntentID: intentID, Created: true, RunID: runID,
		})
		return
	}
	s.writeIntentDirective(w, r, text, targetIntent, req.IdempotencyKey)
}

func (s *Server) projectID() string {
	if s.Project == nil {
		return ""
	}
	return s.Project.ID
}

func directiveMessageKey(kind, recipient, key string) string {
	key = strings.TrimSpace(key)
	if key == "" {
		return ""
	}
	return "directive:" + key + ":" + kind + ":" + recipient
}

func (s *Server) writeDirectiveMessageError(w http.ResponseWriter, _ string, err error) bool {
	s.writeOutboundError(w, err)
	return true
}

func (s *Server) writeCommanderDirective(w http.ResponseWriter, r *http.Request, text, idem string) {
	msg, created, err := s.sendOutgoingWithStatus(r.Context(), outgoingMessage{
		To: collab.CommanderID, From: collab.OperatorID, Kind: "directive", Text: text,
		EventID: conditionalMessageEventID(idem, "directive\x00"+s.projectID()+"\x00commander\x00"+idem),
	})
	if err != nil {
		s.writeDirectiveMessageError(w, collab.CommanderID, err)
		return
	}
	s.recordAction("directive", collab.CommanderID, text)
	writeJSON(w, http.StatusAccepted, directiveResult{
		Kind: "message", Target: "commander", Created: created, Delivery: msg.Status, Message: &msg,
	})
}

func (s *Server) writeIntentDirective(w http.ResponseWriter, r *http.Request, text string, target model.Intent, idem string) {
	idem = strings.TrimSpace(idem)
	eventKey := ""
	if idem != "" {
		eventKey = "directive\x00" + s.projectID() + "\x00" + target.ID + "\x00" + idem
	}
	eventID := conditionalMessageEventID(idem, eventKey)
	if eventID != "" {
		msg, replayed, err := s.replayKeyedOutgoing(outgoingMessage{
			To: collab.ParticipantID(target.ID), From: collab.OperatorID, Kind: "directive", Text: text, EventID: eventID,
		})
		if err != nil {
			s.writeDirectiveMessageError(w, collab.ParticipantID(target.ID), err)
			return
		}
		if replayed {
			var escalation *directiveEscalation
			if esc, escErr := s.escalateDirectionDirective(r.Context(), target, msg); escErr != nil {
				log.Printf("directive %s: 上报指挥官失败：%v", msg.ID, escErr)
			} else {
				escalation = &directiveEscalation{ID: esc.ID, IntentID: target.ID}
			}
			writeJSON(w, http.StatusAccepted, directiveResult{
				Kind: "message", Target: "intent", IntentID: target.ID, Created: false, Delivery: msg.Status, Message: &msg,
				Escalation: escalation,
			})
			return
		}
	}
	if target.Status == model.StatusDone || target.Status == model.StatusParked {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": "目标意图已结束（" + target.Status + "）：显式 retry/reopen 之后再下发，一次性提示不能复活它",
			"code":  "directive_target_finished",
		})
		return
	}
	msg, created, err := s.sendOutgoingWithStatus(r.Context(), outgoingMessage{
		To: collab.ParticipantID(target.ID), From: collab.OperatorID, Kind: "directive", Text: text,
		EventID: eventID,
	})
	if err != nil {
		s.writeDirectiveMessageError(w, collab.ParticipantID(target.ID), err)
		return
	}
	var escalation *directiveEscalation
	if esc, escErr := s.escalateDirectionDirective(r.Context(), target, msg); escErr != nil {
		log.Printf("directive %s: 上报指挥官失败：%v", msg.ID, escErr)
	} else {
		escalation = &directiveEscalation{ID: esc.ID, IntentID: target.ID}
	}
	s.recordAction("directive", target.ID, text)
	writeJSON(w, http.StatusAccepted, directiveResult{
		Kind: "message", Target: "intent", IntentID: target.ID, Created: created, Delivery: msg.Status, Message: &msg,
		Escalation: escalation,
	})
}

func (s *Server) escalateDirectionDirective(ctx context.Context, target model.Intent, src model.Message) (model.Message, error) {
	return s.sendOutgoing(ctx, outgoingMessage{
		To: collab.CommanderID, From: collab.OperatorID, Kind: "escalation",
		Text:      "操作员给意图 " + target.ID + " 直发了一条消息（" + src.ID + "），原文：\n" + src.Text,
		EventID:   messageEventID("escalation\x00" + s.projectID() + "\x00" + src.ID),
		InReplyTo: src.ID,
		ReplyTo:   src.DeliveryID,
	})
}

func (s *Server) writePersistentDirective(w http.ResponseWriter, r *http.Request, text, target, intentID, idem string) {
	key := strings.TrimSpace(idem)
	if key == "" {
		key = store.NewID("directive")
	}
	in, created, err := s.Store.CreateInstruction(model.Instruction{
		Text:           text,
		IntentID:       strings.TrimSpace(intentID),
		IdempotencyKey: key,
		CreatedBy:      collab.OperatorID,
	})
	if err != nil {
		s.instructionError(w, err)
		return
	}
	if created {
		s.deliverInstructionNotices(r.Context(), in)
	}
	code := http.StatusOK
	if created {
		code = http.StatusCreated
	}
	scope := "project"
	if in.IntentID != "" {
		scope = "intent"
	}
	res := directiveResult{
		Kind: "instruction", Target: scope, IntentID: in.IntentID, Persistent: true, Created: created, Instruction: &in,
	}
	s.recordAction("directive", in.IntentID, text)
	writeJSON(w, code, res)
}
