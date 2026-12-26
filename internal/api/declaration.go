package api

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/ledger"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

type structuredDeclarationRequest struct {
	SessionID string `json:"session_id"`
	TurnID    string `json:"turn_id"`
	CallID    string `json:"call_id"`
	ledger.DeclaredFact
}

func (q *structuredDeclarationRequest) UnmarshalJSON(data []byte) error {
	var meta struct {
		SessionID string `json:"session_id"`
		TurnID    string `json:"turn_id"`
		CallID    string `json:"call_id"`
	}
	if err := json.Unmarshal(data, &meta); err != nil {
		return err
	}
	var fact ledger.DeclaredFact
	if err := json.Unmarshal(data, &fact); err != nil {
		return err
	}
	q.SessionID, q.TurnID, q.CallID = meta.SessionID, meta.TurnID, meta.CallID
	q.DeclaredFact = fact
	return nil
}

type structuredDeclarationResponse struct {
	FactID        string   `json:"fact_id,omitempty"`
	PlaybookID    string   `json:"playbook_id,omitempty"`
	DeclarationID string   `json:"declaration_id,omitempty"`
	Created       bool     `json:"created,omitempty"`
	Changed       bool     `json:"changed"`
	EvidenceIDs   []string `json:"evidence_ids,omitempty"`
	Warnings      []string `json:"warnings,omitempty"`
}

var declarationInvocationWait = 2 * time.Second

func (s *Server) declareStructured(w http.ResponseWriter, r *http.Request) {
	id, ok := identityOf(r)
	if !ok {
		writeErr(w, http.StatusUnauthorized, "需要运行凭据")
		return
	}
	if strings.TrimSpace(id.IntentID) == "" {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "该身份没有意图，结构化声明需要意图归属", "code": "no_intent",
		})
		return
	}
	var req structuredDeclarationRequest
	body := http.MaxBytesReader(w, r.Body, 1<<20)
	if err := json.NewDecoder(body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error": "声明不是合法 JSON：" + s.redactSecrets(err.Error()), "code": "invalid_json",
		})
		return
	}
	req.SessionID = strings.TrimSpace(req.SessionID)
	req.TurnID = strings.TrimSpace(req.TurnID)
	req.CallID = strings.TrimSpace(req.CallID)
	if req.SessionID == "" || req.TurnID == "" || req.CallID == "" {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
			"error": "缺少工具调用身份：需要 session_id、turn_id、call_id（由 harness 的 CYBER_INVOCATION_* 环境提供）",
			"code":  "invocation_required",
		})
		return
	}
	run, ok := s.Store.GetRun(id.RunID)
	if !ok || run.IntentID != id.IntentID {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": "运行凭据不属于该意图的当前 run", "code": "run_not_current",
		})
		return
	}
	intent, ok := s.Store.GetIntent(run.IntentID)
	if !ok || intent.RunID != run.ID || (intent.Status != model.StatusRunning) {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": "该 run 已不是意图的当前持有者，声明不能写入（轮换或取消后的迟到提交）", "code": "run_not_current",
		})
		return
	}
	if id.Generation != run.Generation {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": "运行凭据的认领代次已过期，声明不能写入", "code": "stale_generation",
		})
		return
	}
	if run.Status != model.RunRunning {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": "该 run 已结束，迟到声明不写入账本", "code": "run_not_running",
		})
		return
	}
	if strings.TrimSpace(run.SessionID) == "" {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": "该 run 还没有已登记的原生会话，无法核对工具调用身份", "code": "no_native_session",
		})
		return
	}
	if s.Ingest == nil {
		writeErr(w, http.StatusServiceUnavailable, "账本未就绪，无法写入声明")
		return
	}

	deadline := time.Now().Add(declarationInvocationWait)
	for {
		allowed, reason, code := s.declarationInvocationAllowed(run, req.SessionID, req.TurnID, req.CallID)
		if allowed {
			break
		}
		if time.Now().After(deadline) {
			if code == "" {
				code = "invocation_mismatch"
			}
			writeJSON(w, http.StatusConflict, map[string]any{
				"error": "工具调用身份与运行记录不符：" + reason, "code": code,
			})
			return
		}
		time.Sleep(50 * time.Millisecond)
	}

	req.Invocation = &model.DeclarationInvocation{
		RunID: run.ID, SessionID: req.SessionID, TurnID: req.TurnID, CallID: req.CallID,
	}
	req.DeclaredByRun = run.ID
	workDir := s.runWorkDir(run)
	res, warnings, evidenceIDs, err := s.Ingest.DeclareStructuredOwned(run.ID, run.IntentID, id.Generation, s.CaseRoot, workDir, req.DeclaredFact)
	if err != nil {
		if errors.Is(err, store.ErrRunNotCurrent) {
			writeJSON(w, http.StatusConflict, map[string]any{
				"error": "该 run 已不是意图的当前持有者，声明不能写入（轮换或取消后的迟到提交）", "code": "run_not_current",
			})
			return
		}
		if errors.Is(err, ledger.ErrInvalidDeclaration) {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
				"error": s.redactSecrets(err.Error()), "code": "invalid_declaration", "warnings": warnings,
			})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"error": "写入声明失败：" + s.redactSecrets(err.Error()), "code": "declaration_write_failed", "warnings": warnings,
		})
		return
	}
	if res.FactID != "" && res.Changed {
		s.routeAndDeliver()
		s.wakeCommanderIfNeeded("fact")
	}
	writeJSON(w, http.StatusOK, structuredDeclarationResponse{
		FactID: res.FactID, PlaybookID: res.PlaybookID, DeclarationID: strings.TrimSpace(req.DeclarationID),
		Created: res.Created, Changed: res.Changed, EvidenceIDs: evidenceIDs, Warnings: warnings,
	})
}

func (s *Server) runWorkDir(run model.Run) string {
	return filepath.Join(s.CaseRoot, run.IntentID)
}

func (s *Server) declarationInvocationAllowed(run model.Run, sessionID, turnID, callID string) (bool, string, string) {
	path := s.journalPath(run)
	f, err := os.Open(path)
	if err != nil {
		return false, "运行 journal 打不开：" + err.Error(), ""
	}
	defer f.Close()
	root := sessionID == run.SessionID
	childStart := false
	call := false
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64*1024), 32<<20)
	first := true
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		if first {
			first = false
			if journalFileVersion([]byte(line)) != executor.JournalSchemaVersion {
				return false, "运行 journal 不是当前版本，无法核对工具调用身份", ""
			}
		}
		var ev struct {
			Kind             string `json:"kind"`
			SessionID        string `json:"session_id"`
			TurnID           string `json:"turn_id"`
			CallID           string `json:"call_id"`
			ParentSessionID  string `json:"parent_session_id"`
			ParentToolCallID string `json:"parent_tool_call_id"`
		}
		if json.Unmarshal([]byte(line), &ev) != nil {
			continue
		}
		if !root && ev.Kind == executor.KindSession && ev.SessionID == sessionID &&
			ev.ParentSessionID == run.SessionID && ev.ParentToolCallID != "" {
			childStart = true
		}
		if !call && ev.Kind == executor.KindToolCall && ev.SessionID == sessionID &&
			ev.TurnID == turnID && ev.CallID == callID {
			call = true
		}
	}
	if err := scanner.Err(); err != nil {
		return false, "读运行 journal 失败：" + err.Error(), ""
	}
	if childStart {
		return false, "子会话只返回材料，不是事实；请父会话（run 根会话）用本轮工具调用身份提炼后 declare", "child_session_declaration"
	}
	if !root {
		return false, fmt.Sprintf("会话 %s 不是 run %s 的根会话，也没有登记为本 run 的子会话；子会话只返回材料，请父会话提炼后 declare", sessionID, run.ID), "invocation_mismatch"
	}
	if !call {
		return false, fmt.Sprintf("journal 中没有 session=%s turn=%s call=%s 的工具调用", sessionID, turnID, callID), "invocation_mismatch"
	}
	return true, "", ""
}
