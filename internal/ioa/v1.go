package ioa

import "github.com/kksty/saker/internal/ioa/protocol"

const ProtocolVersion = protocol.Version

type Event = protocol.Event

const (
	EventMessage          = protocol.Message
	EventInboxRoute       = protocol.InboxRoute
	EventSubagentDelegate = protocol.SubagentDelegate
	EventSubagentReturn   = protocol.SubagentReturn
	EventTaskResult       = protocol.TaskResult
)

type Address = protocol.Address

type Agent = protocol.Agent

type Envelope = protocol.Envelope

func IsProtocolField(key string) bool { return protocol.IsField(key) }

func ParseEnvelope(meta map[string]any) (*Envelope, error) { return protocol.Parse(meta) }
