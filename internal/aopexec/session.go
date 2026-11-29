package aopexec

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/kksty/saker/internal/aop"
)

// A run keeps its trajectory on the host (the session's event history), not as
// a file in the case directory. What the case needs locally is a pointer to it:
// which host, which agent, which session. That pointer is also what "is there
// something to continue?" means (D42).
const markerFile = ".saker/aop-session.json"

type marker struct {
	// Node records which registry node produced the session. It is history
	// only: an AOP session is routed by (URL, agent) on its Hub, so session
	// checks compare those and never the node label.
	Node    string `json:"node,omitempty"`
	URL     string `json:"url"`
	Agent   string `json:"agent,omitempty"`
	Session string `json:"session"`
	Turn    string `json:"turn,omitempty"`
	// Cursor is the last delivery cursor seen, so a continued turn can ask the
	// host to replay only the tail (WatchEvents after_cursor) instead of the
	// whole session from zero.
	Cursor string `json:"cursor,omitempty"`
}

func markerPath(workDir string) string {
	return filepath.Join(workDir, filepath.FromSlash(markerFile))
}

// SessionInfo is the exported view of a case's trajectory pointer. The API
// needs the session id to deliver a mid-run message; the host and agent are
// there so a caller can refuse a marker that belongs to another node.
type SessionInfo struct {
	// Node is the recorded registry node (history only; routing is by URL/agent).
	Node    string
	URL     string
	Agent   string
	Session string
	Turn    string
	// Cursor is the last committed AOP delivery cursor. It is part of the
	// durable pointer: without it a restarted host would replay the session from
	// zero on the next steer.
	Cursor string
}

// ReadSession returns the trajectory pointer a previous AOP run left behind.
// It is the same file CanResume consults; exposing it lets "say" target the
// exact live session instead of guessing from the run id.
func ReadSession(workDir string) (SessionInfo, bool) {
	m, ok := readMarker(workDir)
	if !ok {
		return SessionInfo{}, false
	}
	return SessionInfo{Node: m.Node, URL: m.URL, Agent: m.Agent, Session: m.Session, Turn: m.Turn, Cursor: m.Cursor}, true
}

// WriteSession writes the case marker from a durable record. It is the
// rehydration path: the ledger keeps the pointer, and a restart that lost the
// case file can rebuild the transport-local copy before a resume decision.
func WriteSession(workDir string, info SessionInfo) error {
	if strings.TrimSpace(info.Session) == "" {
		return errors.New("会话 id 为空")
	}
	return writeMarker(workDir, marker{
		Node: info.Node, URL: info.URL, Agent: info.Agent,
		Session: info.Session, Turn: info.Turn, Cursor: info.Cursor,
	})
}

func readMarker(workDir string) (marker, bool) {
	var m marker
	if workDir == "" {
		return m, false
	}
	data, err := os.ReadFile(markerPath(workDir))
	if err != nil || len(data) == 0 {
		return m, false
	}
	if err := json.Unmarshal(data, &m); err != nil || m.Session == "" {
		return m, false
	}
	return m, true
}

func writeMarker(workDir string, m marker) error {
	if workDir == "" {
		return nil
	}
	path := markerPath(workDir)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	// Replace, do not append: a half-written marker would make the next steer
	// point at a session that never opened.
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// updateMarkerCursor records the stream position after a turn. It is
// best-effort: losing the cursor only costs a replay on the next steer, not
// correctness (the turn filter still protects the result).
func updateMarkerCursor(workDir, cursor string) {
	if workDir == "" || cursor == "" {
		return
	}
	m, ok := readMarker(workDir)
	if !ok {
		return
	}
	m.Cursor = cursor
	_ = writeMarker(workDir, m)
}

// CanResume implements executor.Resumable for a direct AOP executor, not only
// for the node Router. A resume must point at the same host: a marker that
// belongs to another endpoint would replay a session this connection cannot
// continue, so it is not a resumable trajectory here.
func (e *Executor) CanResume(_ string, workDir string) bool {
	m, ok := readMarker(workDir)
	if !ok {
		return false
	}
	if e != nil && strings.TrimSpace(e.BaseURL) != "" &&
		strings.TrimRight(m.URL, "/") != strings.TrimRight(e.BaseURL, "/") {
		return false
	}
	return true
}

// CanResume reports whether the case has an AOP session to continue. It is the
// transport-specific half of executor.CanResume: a case run by AOP has no
// session.aop.jsonl, and refusing every steer on such a case would quietly
// disable the feature for the transport that supports it best.
func CanResume(workDir string) bool {
	_, ok := readMarker(workDir)
	return ok
}

// CloseSession closes the case's AOP session when it is still open and removes
// the marker. A host that no longer knows the session counts as closed: cleanup
// is not a request to retry. A marker belonging to a different host is left
// alone — this executor cannot close another host's session.
func (e *Executor) CloseSession(ctx context.Context, _ string, workDir, reason string) error {
	m, ok := readMarker(workDir)
	if !ok {
		return nil
	}
	if e == nil || strings.TrimSpace(e.BaseURL) == "" {
		return errors.New("AOP 节点缺地址：无法关闭会话")
	}
	if strings.TrimRight(m.URL, "/") != strings.TrimRight(e.BaseURL, "/") {
		return nil
	}
	client := aop.New(e.BaseURL, e.Token)
	conn, err := client.Dial(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if err := conn.CloseSession(ctx, m.Session, "saker: "+reason); err != nil && !aop.IsConnectNotFound(err) {
		return err
	}
	if err := os.Remove(markerPath(workDir)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
