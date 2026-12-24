package aop

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	pb "github.com/kksty/saker/internal/aop/pb"
	"github.com/kksty/saker/internal/aop/types"
	"github.com/kksty/saker/internal/ws"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"
)

func TestNativeCommandWaitsForMatchingCompletionWithoutModelTurn(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := ws.Upgrade(w, r)
		if err != nil {
			return
		}
		defer conn.Close()
		send := func(reply string, value proto.Message) {
			payload, _ := anypb.New(value)
			raw, _ := proto.Marshal(&pb.Envelope{Id: "response", ReplyTo: reply, Payload: payload})
			_ = conn.WriteBinary(raw)
		}
		for {
			raw, err := conn.ReadMessage()
			if err != nil {
				return
			}
			var env pb.Envelope
			if proto.Unmarshal(raw, &env) != nil {
				continue
			}
			var cmd types.CommandProtocolMessage
			if env.Payload.UnmarshalTo(&cmd) == nil && cmd.GetRequest() != nil {
				line := cmd.GetRequest().Line
				send(env.Id, &types.CommandProtocolMessage{Message: &types.CommandProtocolMessage_Receipt{Receipt: &types.CommandReceipt{SessionId: "s1", OperationId: "op1", State: "running"}}})
				for _, text := range []string{"!unrelated", ""} {
					if text == "" {
						text = line
					}
					detail := protowire.AppendTag(nil, 1, protowire.BytesType)
					detail = protowire.AppendString(detail, text)
					ev := &pb.Event{SessionId: "s1", Extensions: []*anypb.Any{{TypeUrl: "type.googleapis.com/cyber.agent.CommandDetail", Value: detail}}, Payload: &pb.Event_Message{Message: &pb.Message{Role: "assistant", Content: []*pb.Content{{Value: &pb.Content_Text{Text: &pb.TextContent{Text: "native returned"}}}}}}}
					send("", &pb.ProtocolMessage{Message: &pb.ProtocolMessage_Event{Event: ev}})
				}
				continue
			}
			var core pb.ProtocolMessage
			if env.Payload.UnmarshalTo(&core) != nil {
				continue
			}
			if core.GetWatchEventsRequest() == nil && core.GetCancelOperation() == nil {
				t.Errorf("unexpected non-native request: %T", core.Message)
				return
			}
		}
	}))
	defer srv.Close()
	waitTestServerAnswers(t, srv.URL)
	ctx, cancel := context.WithTimeout(context.Background(), testBudget)
	defer cancel()
	conn := dialTestConn(t, New(srv.URL, ""))
	defer conn.Close()
	if err := conn.Watch(ctx, "s1", ""); err != nil {
		t.Fatal(err)
	}
	result, err := conn.Command(ctx, "s1", "!playwright sessions")
	if err != nil || !strings.Contains(result, "native returned") {
		t.Fatalf("native completion %q %v", result, err)
	}
}

func TestNativeCommandAcceptsResultReply(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := ws.Upgrade(w, r)
		if err != nil {
			return
		}
		defer conn.Close()
		send := func(reply string, value proto.Message) {
			payload, _ := anypb.New(value)
			raw, _ := proto.Marshal(&pb.Envelope{Id: "response", ReplyTo: reply, Payload: payload})
			_ = conn.WriteBinary(raw)
		}
		for {
			raw, err := conn.ReadMessage()
			if err != nil {
				return
			}
			var env pb.Envelope
			if proto.Unmarshal(raw, &env) != nil {
				continue
			}
			var cmd types.CommandProtocolMessage
			if env.Payload.UnmarshalTo(&cmd) == nil && cmd.GetRequest() != nil {
				send(env.Id, &types.CommandProtocolMessage{Message: &types.CommandProtocolMessage_Result{Result: &types.CommandResult{
					Command: cmd.GetRequest().GetLine(), Presentation: "plain", SessionId: "s9",
					Content: []*pb.Content{{Value: &pb.Content_Text{Text: &pb.TextContent{Text: "已恢复 2 条消息（session=s9）"}}}},
				}}})
				continue
			}
			var core pb.ProtocolMessage
			if env.Payload.UnmarshalTo(&core) != nil {
				continue
			}
			if core.GetWatchEventsRequest() == nil && core.GetCancelOperation() == nil {
				t.Errorf("unexpected non-native request: %T", core.Message)
				return
			}
		}
	}))
	defer srv.Close()
	waitTestServerAnswers(t, srv.URL)
	ctx, cancel := context.WithTimeout(context.Background(), testBudget)
	defer cancel()
	conn := dialTestConn(t, New(srv.URL, ""))
	defer conn.Close()
	if err := conn.Watch(ctx, "s1", ""); err != nil {
		t.Fatal(err)
	}
	result, err := conn.CommandResult(ctx, "s1", "/resume history.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	if got := result.GetSessionId(); got != "s9" {
		t.Fatalf("result session_id = %q, want the rotated id s9", got)
	}
	if text := commandResultText(result); !strings.Contains(text, "session=s9") {
		t.Fatalf("result text = %q", text)
	}
}
