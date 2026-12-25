package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

var ErrMessageTransportUnavailable = errors.New("消息传输未配置：当前实例没有可用的 IOA")

type outgoingMessage struct {
	To         string
	From       string
	Kind       string
	Text       string
	EventID    string
	InReplyTo  string
	ReplyTo    string
	FactRefs   []string
	Interrupt  bool
	Chain      []string
	TaskResult bool
}

func messageEventID(key string) string {
	key = strings.TrimSpace(key)
	if key == "" {
		return store.NewID("m")
	}
	sum := sha256.Sum256([]byte(key))
	return "m_" + hex.EncodeToString(sum[:10])
}

func conditionalMessageEventID(idempotencyKey, eventKey string) string {
	if strings.TrimSpace(idempotencyKey) == "" {
		return ""
	}
	return messageEventID(eventKey)
}

func (s *Server) sendOutgoing(ctx context.Context, out outgoingMessage) (model.Message, error) {
	msg, _, err := s.sendOutgoingWithStatus(ctx, out)
	return msg, err
}

func (s *Server) sendOutgoingWithStatus(ctx context.Context, out outgoingMessage) (model.Message, bool, error) {
	if s.PostMessage == nil {
		return model.Message{}, false, ErrMessageTransportUnavailable
	}
	out.To = strings.TrimSpace(out.To)
	out.From = strings.TrimSpace(out.From)
	out.Kind = strings.TrimSpace(out.Kind)
	out.Text = strings.TrimSpace(out.Text)
	if out.To == "" || out.From == "" || out.Text == "" {
		return model.Message{}, false, fmt.Errorf("消息缺少收件人、发件人或正文")
	}
	if out.EventID = strings.TrimSpace(out.EventID); out.EventID == "" {
		out.EventID = store.NewID("m")
	}
	if old, replayed, err := s.replayOutgoing(out); err != nil {
		return model.Message{}, false, err
	} else if replayed {
		return old, false, nil
	}
	ioaID, err := s.PostMessage(ctx, PostMessageRequest{
		ToParticipantID: out.To,
		From:            out.From,
		Kind:            out.Kind,
		EventID:         out.EventID,
		ReplyTo:         out.ReplyTo,
		InReplyTo:       out.InReplyTo,
		FactRefs:        out.FactRefs,
		Interrupt:       out.Interrupt,
		Chain:           out.Chain,
		Text:            out.Text,
	})
	if err != nil {
		return model.Message{}, false, err
	}
	now := time.Now().UTC()
	return model.Message{
		ID:                out.EventID,
		EventID:           out.EventID,
		DeliveryID:        strings.TrimSpace(ioaID),
		FromParticipantID: out.From,
		ToParticipantID:   out.To,
		Kind:              out.Kind,
		Text:              out.Text,
		FactRefs:          out.FactRefs,
		InReplyTo:         out.InReplyTo,
		Interrupt:         out.Interrupt,
		Chain:             out.Chain,
		Status:            model.MessageAccepted,
		DeliveryPath:      "ioa",
		CreatedAt:         now,
		UpdatedAt:         now,
	}, true, nil
}

func (s *Server) writeOutboundError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrIdempotencyConflict):
		writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "code": "message_idempotency_conflict"})
	case errors.Is(err, ErrMessageTransportUnavailable):
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error(), "code": "message_transport_unavailable"})
	default:
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error(), "code": "message_write_failed"})
	}
}

func (s *Server) replayOutgoing(out outgoingMessage) (model.Message, bool, error) {
	native, ok := s.nativeMessageByID(out.EventID)
	if !ok || strings.TrimSpace(native.EventID) != out.EventID {
		return model.Message{}, false, nil
	}
	if native.From != out.From || native.To != out.To {
		return model.Message{}, false, nil
	}
	if native.Kind != out.Kind || native.Text != out.Text || !sameStrings(native.FactRefs, out.FactRefs) {
		return model.Message{}, false, store.ErrIdempotencyConflict
	}
	if strings.TrimSpace(native.InReplyTo) != strings.TrimSpace(out.InReplyTo) {
		return model.Message{}, false, store.ErrIdempotencyConflict
	}
	now := time.Now().UTC()
	return model.Message{
		ID:                out.EventID,
		EventID:           out.EventID,
		DeliveryID:        native.IOAMessageID,
		FromParticipantID: native.From,
		ToParticipantID:   native.To,
		Kind:              native.Kind,
		Text:              native.Text,
		FactRefs:          native.FactRefs,
		InReplyTo:         native.InReplyTo,
		Status:            model.MessageAccepted,
		DeliveryPath:      "ioa",
		CreatedAt:         now,
		UpdatedAt:         now,
	}, true, nil
}

func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	seen := make(map[string]int, len(a))
	for _, value := range a {
		seen[value]++
	}
	for _, value := range b {
		seen[value]--
		if seen[value] < 0 {
			return false
		}
	}
	return true
}

func sentStatus(created bool) int {
	if created {
		return http.StatusAccepted
	}
	return http.StatusOK
}
