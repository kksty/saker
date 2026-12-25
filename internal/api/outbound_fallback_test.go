package api

import (
	"context"
	"errors"
	"testing"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/store"
)

func TestOutboundFallbackReplayComparesDeliverySemantics(t *testing.T) {
	first := outgoingMessage{
		To: "pt_in_x", From: collab.OperatorID, Kind: "say", Text: "带投递语义的消息",
		EventID: "m_fallback_semantics", InReplyTo: "evt-orig", ReplyTo: "ioa-orig",
		Interrupt: true, Chain: []string{"chain-1"}, FactRefs: []string{"f_1"},
	}
	for _, tc := range []struct {
		name   string
		change func(*outgoingMessage)
	}{
		{"reply transport edge", func(out *outgoingMessage) { out.ReplyTo = "ioa-other" }},
		{"interrupt flag", func(out *outgoingMessage) { out.Interrupt = false }},
		{"chain", func(out *outgoingMessage) { out.Chain = []string{"chain-2"} }},
		{"task result flag", func(out *outgoingMessage) { out.TaskResult = true }},
		{"application reply id", func(out *outgoingMessage) { out.InReplyTo = "evt-other" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := newBindingServer(t)
			rec := installPostRecorder(s)
			if _, created, err := s.sendOutgoingWithStatus(context.Background(), first); err != nil || !created {
				t.Fatalf("first send = created %v err %v", created, err)
			}
			cache := outboundCacheForServer(s)
			cache.drop(first.EventID)

			changed := first
			changed.Chain = append([]string(nil), first.Chain...)
			tc.change(&changed)
			if _, _, err := s.sendOutgoingWithStatus(context.Background(), changed); !errors.Is(err, store.ErrIdempotencyConflict) {
				t.Fatalf("fallback retry with changed %s = %v, want idempotency conflict", tc.name, err)
			}
			if len(rec.all()) != 1 {
				t.Fatalf("conflicting fallback retry posted %d messages, want 1", len(rec.all()))
			}
		})
	}
}

func TestOutboundFallbackReplayReturnsOriginalWhenDeliverySemanticsMatch(t *testing.T) {
	s, _ := newBindingServer(t)
	rec := installPostRecorder(s)
	out := outgoingMessage{
		To: "pt_in_x", From: collab.OperatorID, Kind: "say", Text: "同一条带引用与中断的消息",
		EventID: "m_fallback_match", InReplyTo: "evt-orig", ReplyTo: "ioa-orig",
		Interrupt: true, Chain: []string{"chain-1"},
	}
	first, created, err := s.sendOutgoingWithStatus(context.Background(), out)
	if err != nil || !created {
		t.Fatalf("first send = created %v err %v", created, err)
	}
	outboundCacheForServer(s).drop(out.EventID)
	again, created, err := s.sendOutgoingWithStatus(context.Background(), out)
	if err != nil {
		t.Fatal(err)
	}
	if created || again.ID != first.ID || again.DeliveryID != first.DeliveryID {
		t.Fatalf("fallback replay = %+v created=%v, want original %+v", again, created, first)
	}
	if len(rec.all()) != 1 {
		t.Fatalf("fallback replay posted %d messages, want 1", len(rec.all()))
	}
}
