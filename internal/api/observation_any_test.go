package api

import (
	"testing"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/anypb"

	pb "github.com/kksty/saker/internal/aop/pb"
	types "github.com/kksty/saker/internal/aop/types"
)

func TestObservedEventDecodesRegisteredAnyExtensions(t *testing.T) {
	history, err := anypb.New(&types.SessionHistory{Mode: types.SessionHistory_MODE_SNAPSHOT})
	if err != nil {
		t.Fatal(err)
	}
	llmRequest, err := anypb.New(&types.LLMRequestDetail{})
	if err != nil {
		t.Fatal(err)
	}
	event := &pb.Event{
		Id:         "ev-1",
		SessionId:  "s-child",
		Extensions: []*anypb.Any{history, llmRequest},
		Payload:    &pb.Event_Status{Status: &pb.Status{State: "running"}},
	}
	raw, err := protojson.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := decodeObservedEvent(raw)
	if err != nil {
		t.Fatalf("an event with harness typed extensions did not decode: %v", err)
	}
	extensions := decoded.GetExtensions()
	if len(extensions) != 2 {
		t.Fatalf("extensions = %d, want 2", len(extensions))
	}
	for i, want := range []string{"cyber.chat.SessionHistory", "cyber.agent.LLMRequestDetail"} {
		if got := string(extensions[i].MessageName()); got != want {
			t.Fatalf("extension %d = %q, want %q", i, got, want)
		}
	}
}
