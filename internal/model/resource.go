package model

import "time"

const (
	ResourceKindBrowser  = "browser"
	ResourceKindMaterial = "material"
	ResourceKindWait     = "wait"
	ResourceKindAction   = "action"
	ResourceKindSession  = "session"
)

const (
	ResourceStateFree        = "free"
	ResourceStateHeld        = "held"
	ResourceStateBusy        = "busy"
	ResourceStateRecovery    = "recovery"
	ResourceStatePending     = "pending"
	ResourceStateCompleted   = "completed"
	ResourceStateUnavailable = "unavailable"
	ResourceStateUnknown     = "unknown"
	ResourceStateRetired     = "retired"
)

type Resource struct {
	ID          string            `json:"id"`
	Kind        string            `json:"kind"`
	Ref         string            `json:"ref,omitempty"`
	IntentID    string            `json:"intent_id,omitempty"`
	HolderRunID string            `json:"holder_run_id,omitempty"`
	Generation  int               `json:"generation,omitempty"`
	State       string            `json:"state"`
	Version     string            `json:"version,omitempty"`
	UpdatedAt   time.Time         `json:"updated_at"`
	Detail      map[string]string `json:"detail,omitempty"`
	Query       string            `json:"query,omitempty"`
}

func IsResourceKind(kind string) bool {
	switch kind {
	case ResourceKindBrowser, ResourceKindMaterial, ResourceKindWait,
		ResourceKindAction, ResourceKindSession:
		return true
	}
	return false
}
