package aopexec

// History rebuild for a continued turn.
//
// A host restart can leave a session shell that accepts turns but has lost its
// in-memory transcript. Saker pages the Hub timeline, writes it as a history
// JSONL inside the case workspace, and asks the host's workspace-scoped /resume
// to load it. /resume rotates onto a snapshot continuation; the continuation's
// SessionStarted (parent = the history session, history mode set, no parent tool
// call) is the id the retried turn runs on.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kksty/saker/internal/aop"
	pb "github.com/kksty/saker/internal/aop/pb"
	"github.com/kksty/saker/internal/executor"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/encoding/protowire"
)

const historyFileRel = ".saker/history.aop.jsonl"

// rebuildFromHistory rebuilds a session's transcript and returns the rotated
// continuation. It first tries the existing session (a live host); a host that
// rejects it gets a fresh session with the same workspace. The rotating command
// may only be receipted, so the continuation is found on the Hub timeline.
func (e *Executor) rebuildFromHistory(ctx context.Context, conn *aop.Conn, req executor.Request, sessionID string) (string, error) {
	client := aop.New(e.BaseURL, e.Token)
	events, err := sessionTimeline(ctx, client, sessionID)
	if err != nil {
		return "", err
	}
	if len(events) == 0 {
		return "", fmt.Errorf("旧会话在 Hub 上没有可恢复的事件")
	}
	absWork, err := filepath.Abs(req.WorkDir)
	if err != nil {
		return "", err
	}
	if err := writeHistoryFile(absWork, events); err != nil {
		return "", err
	}
	load := func(id string) (string, error) {
		cmdCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		text, cmdErr := conn.Command(cmdCtx, id, "/resume "+historyFileRel)
		cancel()
		fromResult := ""
		if cmdErr == nil {
			fromResult = resumeSessionID(text)
		}
		// The hub creates the continuation's record from its SessionStarted. A
		// turn submitted before that lands is rejected as NOT_FOUND, so wait
		// until the hub can list the new session (or the event shows up on the
		// parent timeline), whichever the hub makes visible first.
		if fromResult != "" && waitSessionKnown(ctx, client, fromResult) {
			return fromResult, nil
		}
		if rotated, err := waitContinuation(ctx, client, sessionID); err == nil {
			return rotated, nil
		}
		if fromResult != "" {
			return fromResult, nil
		}
		return "", fmt.Errorf("宿主没有报告 /resume 的续接会话")
	}
	if strings.TrimSpace(sessionID) != "" {
		if rotated, err := load(sessionID); err == nil {
			return rotated, nil
		}
	}
	nodeID, err := client.NodeID(ctx, e.Agent)
	if err != nil {
		return "", err
	}
	fresh, err := conn.OpenSession(ctx, nodeID, "saker: history", absWork)
	if err != nil {
		return "", err
	}
	if err := conn.Watch(ctx, fresh.GetId(), ""); err != nil {
		return "", err
	}
	rotated, err := load(fresh.GetId())
	if err != nil {
		cctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = conn.CloseSession(cctx, fresh.GetId(), "saker: 历史恢复失败")
		return "", err
	}
	return rotated, nil
}

func sessionTimeline(ctx context.Context, client *aop.Client, sessionID string) ([]json.RawMessage, error) {
	var out []json.RawMessage
	cursor := ""
	for page := 0; page < 40; page++ {
		readCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		result, err := client.Events(readCtx, sessionID, cursor, 500)
		cancel()
		if err != nil {
			return nil, fmt.Errorf("读取旧会话事件失败：%w", err)
		}
		for _, event := range result.Events {
			if len(event.Event) > 0 {
				out = append(out, event.Event)
			}
		}
		if result.NextCursor == "" || result.NextCursor == cursor || len(result.Events) == 0 {
			break
		}
		cursor = result.NextCursor
	}
	return out, nil
}

func writeHistoryFile(workDir string, events []json.RawMessage) error {
	path := filepath.Join(workDir, filepath.FromSlash(historyFileRel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	var body bytes.Buffer
	for _, event := range events {
		line := bytes.TrimSpace(event)
		if len(line) == 0 {
			continue
		}
		body.Write(line)
		body.WriteByte('\n')
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, body.Bytes(), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// waitContinuation polls the history session's timeline for the rotated
// session. A continuation has no parent tool call and carries the explicit
// history mode; a subagent child has a parent tool call and is skipped.
func waitContinuation(ctx context.Context, client *aop.Client, historySession string) (string, error) {
	for attempt := 0; attempt < 50; attempt++ {
		readCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		page, err := client.Events(readCtx, historySession, "", 200)
		cancel()
		if err == nil {
			for _, item := range page.Events {
				var ev pb.Event
				if protojson.Unmarshal(item.Event, &ev) != nil {
					continue
				}
				started := ev.GetSessionStarted()
				if started == nil || ev.GetSessionId() == "" || ev.GetSessionId() == historySession {
					continue
				}
				if started.GetParentSessionId() != historySession || started.GetParentToolCallId() != "" {
					continue
				}
				if !hasHistoryMode(&ev) {
					continue
				}
				return ev.GetSessionId(), nil
			}
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
	return "", fmt.Errorf("宿主没有报告 /resume 的续接会话")
}

func hasHistoryMode(ev *pb.Event) bool {
	for _, ext := range ev.GetExtensions() {
		if ext == nil || ext.GetTypeUrl() != "type.googleapis.com/cyber.chat.SessionHistory" {
			continue
		}
		raw := ext.GetValue()
		for len(raw) > 0 {
			number, kind, n := protowire.ConsumeTag(raw)
			if n < 0 {
				return false
			}
			raw = raw[n:]
			if number == 1 && kind == protowire.VarintType {
				mode, n := protowire.ConsumeVarint(raw)
				return n >= 0 && mode != 0
			}
			n = protowire.ConsumeFieldValue(number, kind, raw)
			if n < 0 {
				return false
			}
			raw = raw[n:]
		}
	}
	return false
}

// resumeSessionID reads the continuation id from the /resume result text.
func resumeSessionID(text string) string {
	i := strings.LastIndex(text, "session=")
	if i < 0 {
		return ""
	}
	id := strings.TrimSpace(text[i+len("session="):])
	if j := strings.IndexAny(id, " \t\r\n（()）"); j >= 0 {
		id = id[:j]
	}
	return id
}

// waitSessionKnown waits until the hub answers ListEvents for a continuation.
// The list is the hub's own readiness signal: once it resolves, a RunTurn on the
// id has a session record to dispatch to.
func waitSessionKnown(ctx context.Context, client *aop.Client, sessionID string) bool {
	for attempt := 0; attempt < 50; attempt++ {
		readCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		_, err := client.Events(readCtx, sessionID, "", 1)
		cancel()
		if err == nil {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(200 * time.Millisecond):
		}
	}
	return false
}
