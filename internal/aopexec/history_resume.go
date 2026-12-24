package aopexec

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kksty/saker/internal/aop"
	"github.com/kksty/saker/internal/aop/types"
	"github.com/kksty/saker/internal/executor"
)

const historyFileRel = ".saker/history.aop.jsonl"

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
		result, cmdErr := conn.CommandResult(cmdCtx, id, "/resume "+historyFileRel)
		cancel()
		if cmdErr != nil {
			return "", fmt.Errorf("宿主执行 /resume 失败：%w", cmdErr)
		}
		rotated, err := continuationFromResult(result)
		if err != nil {
			return "", err
		}
		waitSessionKnown(ctx, client, rotated)
		return rotated, nil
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
	events, err := pageSessionTimeline(ctx, client, sessionID)
	if err != nil {
		var incomplete *timelineIncomplete
		if errors.As(err, &incomplete) {
			return nil, err
		}
		return nil, fmt.Errorf("读取旧会话事件失败：%w", err)
	}
	return events, nil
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

func continuationFromResult(result *types.CommandResult) (string, error) {
	id := strings.TrimSpace(result.GetSessionId())
	if id == "" {
		return "", fmt.Errorf("宿主没有报告 /resume 的续接会话（CommandResult.session_id 为空）")
	}
	return id, nil
}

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
