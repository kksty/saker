// Vendored from cyber-harness (github.com/chainreactors/cyber).
//
// Source: core/collaboration/message.go
// Checkout: saker/fixes @ 1836a0c1f2387f5c33edfbfc63f59e28f437f40c
//
// Only the package clause and this header differ from the upstream file.
// Do not hand-edit: sync with `go run ./cmd/saker-gate -sync-vendored-sources`
// and see internal/ioa/protocol/README.md.
package protocol

import (
	"bytes"
	"encoding/json"
	"fmt"
)

const Version = 1

type Event string

const (
	Message          Event = "message"
	InboxRoute       Event = "inbox.route"
	SubagentDelegate Event = "subagent.delegate"
	SubagentReturn   Event = "subagent.return"
	TaskResult       Event = "task.result"
)

type Address struct {
	NodeID    string `json:"node_id,omitempty"`
	TaskID    string `json:"task_id,omitempty"`
	SessionID string `json:"session_id,omitempty"`
}

type Agent struct {
	Name  string `json:"name,omitempty"`
	Type  string `json:"type,omitempty"`
	Mode  string `json:"mode,omitempty"`
	Model string `json:"model,omitempty"`
}

type Envelope struct {
	Version   int      `json:"version"`
	Event     Event    `json:"event"`
	ID        string   `json:"id,omitempty"`
	Source    Address  `json:"source,omitzero"`
	Target    Address  `json:"target,omitzero"`
	Interrupt bool     `json:"interrupt,omitempty"`
	Chain     []string `json:"chain,omitempty"`
	Agent     *Agent   `json:"agent,omitempty"`
	Status    string   `json:"status,omitempty"`
	CallID    string   `json:"call_id,omitempty"`
}

func (e Envelope) Validate() error {
	if e.Version != Version {
		return fmt.Errorf("unsupported collaboration version %d", e.Version)
	}
	switch e.Event {
	case Message:
		if e.Agent != nil || e.Status != "" || e.CallID != "" || len(e.Chain) != 0 {
			return fmt.Errorf("message cannot contain lifecycle or feedback fields")
		}
	case InboxRoute, SubagentDelegate, SubagentReturn, TaskResult:
		if e.ID == "" {
			return fmt.Errorf("%s requires a stable id", e.Event)
		}
	default:
		return fmt.Errorf("unknown collaboration event %q", e.Event)
	}
	if e.Event == InboxRoute || e.Event == SubagentDelegate {
		if e.Target.TaskID == "" && e.Target.SessionID == "" {
			return fmt.Errorf("%s requires a target", e.Event)
		}
	}
	if e.Event == SubagentReturn && e.Source.SessionID == "" {
		return fmt.Errorf("subagent.return requires a source session")
	}
	if e.Event != Message && e.Interrupt {
		return fmt.Errorf("%s cannot interrupt", e.Event)
	}
	if e.Event == InboxRoute && e.CallID != "" {
		return fmt.Errorf("inbox.route cannot contain a delegation call id")
	}
	if e.Event == TaskResult && (e.Agent != nil || e.CallID != "") {
		return fmt.Errorf("task.result cannot contain delegation fields")
	}
	if e.Event != TaskResult && len(e.Chain) != 0 {
		return fmt.Errorf("%s cannot contain a feedback chain", e.Event)
	}
	return nil
}

func IsField(key string) bool {
	switch key {
	case "version", "event", "id", "source", "target", "interrupt", "chain", "agent", "status", "call_id":
		return true
	default:
		return false
	}
}

func (e Envelope) Meta() map[string]any {
	data, _ := json.Marshal(e)
	var meta map[string]any
	_ = json.Unmarshal(data, &meta)
	return meta
}

func Parse(meta map[string]any) (*Envelope, error) {
	if _, ok := meta["event"]; !ok {
		return nil, nil
	}
	fields := make(map[string]any)
	for key, value := range meta {
		if IsField(key) {
			if value == nil {
				return nil, fmt.Errorf("collaboration field %s cannot be null", key)
			}
			fields[key] = value
		}
	}
	data, err := json.Marshal(fields)
	if err != nil {
		return nil, fmt.Errorf("collaboration metadata: %w", err)
	}
	var e Envelope
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&e); err != nil {
		return nil, fmt.Errorf("collaboration metadata: %w", err)
	}
	if err := e.Validate(); err != nil {
		return nil, err
	}
	return &e, nil
}
