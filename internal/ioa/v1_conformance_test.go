package ioa

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestApplicationProtocolRoundTrip(t *testing.T) {
	for _, record := range []Envelope{
		{Version: ProtocolVersion, Event: EventMessage, ID: "input", Source: Address{SessionID: "peer"}, Target: Address{SessionID: "worker"}, Interrupt: true},
		{Version: ProtocolVersion, Event: EventInboxRoute, ID: "route", Source: Address{TaskID: "upstream"}, Target: Address{TaskID: "durable"}, Agent: &Agent{Name: "audit", Mode: "active"}, Status: "routed"},
		{Version: ProtocolVersion, Event: EventSubagentDelegate, ID: "delegate-child", Source: Address{SessionID: "parent"}, Target: Address{TaskID: "durable", SessionID: "child"}, CallID: "call", Agent: &Agent{Type: "audit", Model: "model", Mode: "fork"}},
		{Version: ProtocolVersion, Event: EventSubagentReturn, ID: "return-child", Source: Address{TaskID: "durable", SessionID: "child"}, Target: Address{SessionID: "parent"}, Status: "completed"},
		{Version: ProtocolVersion, Event: EventTaskResult, ID: "result", Source: Address{TaskID: "durable", SessionID: "child"}, Chain: []string{"upstream", "durable"}, Status: "completed"},
	} {
		t.Run(string(record.Event), func(t *testing.T) {
			meta := record.Meta()
			meta["foreign.app"] = map[string]any{"arbitrary": []any{true, 3, "x"}}
			data, err := json.Marshal(meta)
			if err != nil {
				t.Fatal(err)
			}
			var wire map[string]any
			if err := json.Unmarshal(data, &wire); err != nil {
				t.Fatal(err)
			}
			parsed, err := ParseEnvelope(wire)
			if err != nil || parsed == nil || !reflect.DeepEqual(record, *parsed) {
				t.Fatalf("round trip: %#v %v", parsed, err)
			}
			if wire["event"] != string(record.Event) || wire["cyber.harness"] != nil {
				t.Fatalf("application fields must be direct metadata: %s", data)
			}
		})
	}
}

func TestApplicationProtocolRejectsMalformedAndForeignVersions(t *testing.T) {
	for name, value := range map[string]any{
		"null-event":             map[string]any{"version": 1, "event": nil},
		"wrong-event-type":       map[string]any{"version": 1, "event": []any{}},
		"missing-version":        map[string]any{"event": "message"},
		"future-version":         map[string]any{"version": 2, "event": "message"},
		"unknown-event":          map[string]any{"version": 1, "event": "delegate"},
		"null-address":           map[string]any{"version": 1, "event": "message", "source": nil},
		"unknown-address":        map[string]any{"version": 1, "event": "message", "target": map[string]any{"worker_id": "unknown"}},
		"wrong-address-type":     map[string]any{"version": 1, "event": "message", "target": map[string]any{"session_id": 10}},
		"wrong-interrupt-type":   map[string]any{"version": 1, "event": "message", "interrupt": "true"},
		"message-feedback-chain": Envelope{Version: ProtocolVersion, Event: EventMessage, Chain: []string{"task"}},
		"route-no-id":            Envelope{Version: ProtocolVersion, Event: EventInboxRoute, Target: Address{TaskID: "task"}},
		"delegate-no-target":     Envelope{Version: ProtocolVersion, Event: EventSubagentDelegate, ID: "stable"},
		"route-tool-call":        Envelope{Version: ProtocolVersion, Event: EventInboxRoute, ID: "stable", Target: Address{TaskID: "task"}, CallID: "call"},
		"node-only-delegate":     Envelope{Version: ProtocolVersion, Event: EventSubagentDelegate, ID: "stable", Target: Address{NodeID: "node"}},
		"return-no-execution":    Envelope{Version: ProtocolVersion, Event: EventSubagentReturn, ID: "stable", Source: Address{TaskID: "task"}},
		"result-interrupt":       Envelope{Version: ProtocolVersion, Event: EventTaskResult, ID: "stable", Interrupt: true},
		"result-delegation":      Envelope{Version: ProtocolVersion, Event: EventTaskResult, ID: "stable", CallID: "call"},
		"result-no-id":           Envelope{Version: ProtocolVersion, Event: EventTaskResult},
		"message-lifecycle":      Envelope{Version: ProtocolVersion, Event: EventMessage, Agent: &Agent{}},
	} {
		t.Run(name, func(t *testing.T) {
			meta, _ := value.(map[string]any)
			if record, ok := value.(Envelope); ok {
				meta = record.Meta()
			}
			if e, err := ParseEnvelope(meta); err == nil || e != nil {
				t.Fatalf("accepted invalid application data: %#v", value)
			}
		})
	}
}

func TestOnlyDirectApplicationEventsAreInterpreted(t *testing.T) {
	for _, meta := range []map[string]any{nil, {"other.app": map[string]any{"version": 999}}, {"cyber.harness": Envelope{Version: ProtocolVersion, Event: EventMessage}}, {"target_session_id": "old", "interrupt": true, "subagent": map[string]any{"phase": "delegate"}}} {
		if e, err := ParseEnvelope(meta); err != nil || e != nil {
			t.Fatalf("generic IOA metadata acquired Harness semantics: %#v %v", e, err)
		}
	}
}

func TestOptionalAddressesDoNotProduceEmptyWireObjects(t *testing.T) {
	data, err := json.Marshal(Envelope{Version: ProtocolVersion, Event: EventMessage}.Meta())
	if err != nil {
		t.Fatal(err)
	}
	var wire map[string]json.RawMessage
	if err = json.Unmarshal(data, &wire); err != nil {
		t.Fatal(err)
	}
	if len(wire) != 2 {
		t.Fatalf("zero addresses leaked into wire envelope: %s", data)
	}
}

func TestConformanceCoversAuditDriftRules(t *testing.T) {
	for _, tc := range []struct {
		name   string
		record any
		accept bool
	}{
		{"message-with-agent", Envelope{Version: ProtocolVersion, Event: EventMessage, Agent: &Agent{Name: "x"}}, false},
		{"message-with-status", Envelope{Version: ProtocolVersion, Event: EventMessage, Status: "routed"}, false},
		{"message-with-call-id", Envelope{Version: ProtocolVersion, Event: EventMessage, CallID: "call"}, false},
		{"message-with-chain", Envelope{Version: ProtocolVersion, Event: EventMessage, Chain: []string{"task"}}, false},

		{"route-without-target", Envelope{Version: ProtocolVersion, Event: EventInboxRoute, ID: "route"}, false},
		{"delegate-without-target", Envelope{Version: ProtocolVersion, Event: EventSubagentDelegate, ID: "delegate"}, false},
		{"delegate-node-only-target", Envelope{Version: ProtocolVersion, Event: EventSubagentDelegate, ID: "delegate", Target: Address{NodeID: "node"}}, false},

		{"return-without-source-session", Envelope{Version: ProtocolVersion, Event: EventSubagentReturn, ID: "return", Source: Address{TaskID: "task"}}, false},

		{"route-with-call-id", Envelope{Version: ProtocolVersion, Event: EventInboxRoute, ID: "route", Target: Address{TaskID: "task"}, CallID: "call"}, false},

		{"host-owned-delegate", Envelope{Version: ProtocolVersion, Event: EventSubagentDelegate, ID: "delegate", Target: Address{SessionID: "child"}}, true},
		{"host-owned-return", Envelope{Version: ProtocolVersion, Event: EventSubagentReturn, ID: "return", Source: Address{SessionID: "child"}, Target: Address{SessionID: "parent"}}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			meta := map[string]any(nil)
			switch record := tc.record.(type) {
			case Envelope:
				meta = record.Meta()
			case map[string]any:
				meta = record
			default:
				t.Fatalf("unsupported record type %T", tc.record)
			}
			parsed, err := ParseEnvelope(meta)
			if tc.accept {
				if err != nil || parsed == nil {
					t.Fatalf("accepted harness-valid record rejected: %+v/%v", parsed, err)
				}
				return
			}
			if err == nil || parsed != nil {
				t.Fatalf("accepted invalid record: %+v/%v", parsed, err)
			}
		})
	}
}
