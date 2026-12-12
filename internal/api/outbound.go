package api

// Outbound messages.
//
// IOA is the message store: a send writes one v1 record at the hub's resolved
// address (the recipient's live session, or its project-scoped sentinel for the
// next prompt). The ledger keeps no row for it. What the API returns is a view
// built from what the write produced (the stable application id and the IOA
// transport id), not a persisted object.
//
// There is deliberately no ledger fallback. Without the PostMessage seam this
// instance has no message transport, and the caller gets a 503 instead of a
// queued row that no prompt would ever inject.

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

// ErrMessageTransportUnavailable means this instance has no IOA write path (an
// audit-only host, or a bare test server). Messaging is IOA-only, so this is a
// real refusal, not a reason to fall back to a ledger queue.
var ErrMessageTransportUnavailable = errors.New("消息传输未配置：当前实例没有可用的 IOA")

// outgoingMessage is one logical send. The transport id of the quoted record
// (ReplyTo) is separate from the application id the sender quoted (InReplyTo):
// the IOA edge needs the former, the prompt and the console show the latter.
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

// messageEventID derives the stable application identity of one logical send.
// A caller that supplies an idempotency key gets the same event id on every
// retry, so the console projection can fold duplicate transport rows and the
// receiver can answer the id it was shown. Without a key the id is fresh.
func messageEventID(key string) string {
	key = strings.TrimSpace(key)
	if key == "" {
		return store.NewID("m")
	}
	sum := sha256.Sum256([]byte(key))
	return "m_" + hex.EncodeToString(sum[:10])
}

// sendOutgoing writes one message into IOA and returns the view senders see.
// The event id is assigned before the write so a retry can reuse it; the
// returned row's DeliveryID is the IOA transport id the edge/cursor uses.
func (s *Server) sendOutgoing(ctx context.Context, out outgoingMessage) (model.Message, error) {
	msg, _, err := s.sendOutgoingWithStatus(ctx, out)
	return msg, err
}

// sendOutgoingWithStatus is sendOutgoing plus whether this call wrote a new
// transport row. The replay of a keyed send is not a creation, and the caller
// that reports `created` needs that answer from the same check — a second
// replay check in front of this one could disagree with it.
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
	// A retry that reused an idempotency key finds the application id in the
	// projection: return its record (or a conflict when the content changed)
	// instead of writing a second transport row. The projection may lag a
	// just-completed write, so this is evidence, not a transaction. Only a
	// keyed send can replay here: an unkeyed send got a fresh id above.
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

// writeOutboundError maps one outbound failure to its HTTP answer: a reused
// idempotency key with different content is a 409, a missing IOA transport is a
// 503, and any other transport refusal is a 502. The refused bytes were not
// stored; the caller's key makes retrying the same send safe.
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

// replayOutgoing answers a retry that reused an idempotency key. The application
// id is deterministic, so the projection can tell whether that event already
// exists; returning it keeps the send idempotent without a ledger row. Reusing
// the key for different content is a conflict, never a silent drop of the new
// text. The projection is a read model and may lag a just-completed write, so
// this is the best evidence available, not a transaction.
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

// sameStrings compares two id collections as sets: the order of fact refs is
// presentation, not identity.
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

// sentStatus is the HTTP answer for one send: a fresh write is 202, a replayed
// idempotency key is 200 with created=false.
func sentStatus(created bool) int {
	if created {
		return http.StatusAccepted
	}
	return http.StatusOK
}
