package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/kksty/saker/internal/traffic"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/kksty/saker/internal/access"
	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
)

const (
	secretRefresh         = time.Minute
	minSecretLen          = 8
	redactionPrefixLen    = 12
	maxRedactionPrefixLen = 512
	redactedValue         = "***"
)

type secretPattern struct {
	escaped      []string
	raw          []string
	plain        []string
	probeEscaped string
	probeRaw     string
	probePlain   string
}

func newSecretPattern(value string) (secretPattern, bool) {
	value = strings.TrimSpace(value)
	if len(value) < minSecretLen {
		return secretPattern{}, false
	}
	var pat secretPattern
	for _, prefix := range valuePrefixes(value) {
		pat.escaped = append(pat.escaped, jsonEscapedInner(prefix))
		pat.plain = append(pat.plain, prefix)
		if !strings.ContainsAny(prefix, "\\\"\n\r\t") {
			pat.raw = append(pat.raw, prefix)
		}
	}
	pat.probeEscaped = lastString(pat.escaped)
	pat.probeRaw = lastString(pat.raw)
	pat.probePlain = lastString(pat.plain)
	return pat, true
}

func valuePrefixes(value string) []string {
	out := []string{value}
	for l := min(len(value)-1, maxRedactionPrefixLen); l >= redactionPrefixLen; l-- {
		prefix := value[:l]
		if !utf8.ValidString(prefix) {
			continue
		}
		out = append(out, prefix)
	}
	return out
}

func lastString(values []string) string {
	if len(values) == 0 {
		return ""
	}
	return values[len(values)-1]
}

func (s *Server) secretPatterns() []secretPattern {
	if s == nil {
		return nil
	}
	s.secretMu.Lock()
	defer s.secretMu.Unlock()
	if !s.secretAt.IsZero() && time.Since(s.secretAt) < secretRefresh {
		return s.secretPats
	}
	values := access.SecretValues(s.CaseRoot)
	if s.Secrets != nil {
		values = append(values, s.Secrets()...)
	}
	pats := make([]secretPattern, 0, len(values))
	seen := make(map[string]bool, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if len(value) < minSecretLen || seen[value] {
			continue
		}
		seen[value] = true
		if pat, ok := newSecretPattern(value); ok {
			pats = append(pats, pat)
		}
	}
	s.secretPats, s.secretAt = pats, time.Now()
	return pats
}

func (s *Server) redactSecrets(text string) string {
	pats := s.secretPatterns()
	if len(pats) == 0 || text == "" {
		return text
	}
	for _, pat := range pats {
		if pat.probePlain == "" || !strings.Contains(text, pat.probePlain) {
			continue
		}
		for _, form := range pat.plain {
			text = strings.ReplaceAll(text, form, redactedValue)
		}
	}
	return text
}

func (s *Server) redactJSONLine(line []byte) []byte {
	pats := s.secretPatterns()
	if len(pats) == 0 || len(line) == 0 {
		return line
	}
	for _, pat := range pats {
		if !containsAny(line, pat.probeEscaped, pat.probeRaw) {
			continue
		}
		for _, form := range pat.escaped {
			line = bytes.ReplaceAll(line, []byte(form), []byte(redactedValue))
		}
		for _, form := range pat.raw {
			line = bytes.ReplaceAll(line, []byte(form), []byte(redactedValue))
		}
	}
	return line
}

func containsAny(line []byte, probes ...string) bool {
	for _, probe := range probes {
		if probe != "" && bytes.Contains(line, []byte(probe)) {
			return true
		}
	}
	return false
}

func jsonEscapedInner(s string) string {
	encoded, err := json.Marshal(s)
	if err != nil || len(encoded) < 2 {
		return s
	}
	return string(encoded[1 : len(encoded)-1])
}

var errNoJournal = errors.New("run journal is not open")

type runJournal struct {
	mu     sync.Mutex
	f      *os.File
	redact func([]byte) []byte
}

func newRunJournal(f *os.File, redact func([]byte) []byte) *runJournal {
	return &runJournal{f: f, redact: redact}
}

func (j *runJournal) append(v any) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.f == nil {
		return errNoJournal
	}
	versioned, err := versionedJournalLine(v)
	if err != nil {
		return err
	}
	line, err := json.Marshal(versioned)
	if err != nil {
		return err
	}
	if j.redact != nil {
		line = j.redact(line)
	}
	line = append(line, '\n')
	_, err = j.f.Write(line)
	return err
}

func versionedJournalLine(v any) (any, error) {
	switch line := v.(type) {
	case executor.Event:
		line.V = executor.JournalSchemaVersion
		return line, nil
	case map[string]any:
		line["v"] = executor.JournalSchemaVersion
		return line, nil
	case collabEvent:
		line.V = executor.JournalSchemaVersion
		return line, nil
	case injectedEvent:
		line.V = executor.JournalSchemaVersion
		return line, nil
	case runWarningEvent:
		line.V = executor.JournalSchemaVersion
		return line, nil
	case guardrailJournalEvent:
		line.V = executor.JournalSchemaVersion
		return line, nil
	case procPeakEvent:
		line.V = executor.JournalSchemaVersion
		return line, nil
	}
	return nil, fmt.Errorf("运行事件日志的行类型 %T 没有 schema 版本；在 versionedJournalLine 里登记该类型", v)
}

const journalVersionRefusalMessage = "该 run 的事件日志不是当前版本（缺 v 或版本不一致），当前构建不读，换当前构建重跑后才有"

var errJournalVersion = errors.New(journalVersionRefusalMessage)

func journalVersionRefusal(v int) string {
	if v == 0 {
		return journalVersionRefusalMessage + "：行里没有 v"
	}
	return fmt.Sprintf("%s：文件 v%d，当前 v%d", journalVersionRefusalMessage, v, executor.JournalSchemaVersion)
}

func journalFileVersion(line []byte) int {
	var v struct {
		V int `json:"v"`
	}
	if json.Unmarshal(line, &v) != nil {
		return 0
	}
	return v.V
}

func (j *runJournal) close() error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.f == nil {
		return nil
	}
	f := j.f
	j.f = nil
	return f.Close()
}

func (s *Server) noteRunStarted(runID, intentID, source, workDir string) {
	ev := map[string]any{
		"kind":      "run_started",
		"at":        time.Now(),
		"run_id":    runID,
		"intent_id": intentID,
		"source":    source,
		"pid":       os.Getpid(),
		"work_dir":  workDir,
	}
	if err := s.appendEvent(runID, ev); err != nil {
		s.noteRunLogFailure(runID, err)
	}
}

func (s *Server) noteRunCancelCause(runID string) {
	if s == nil || s.Lifecycle == nil {
		return
	}
	cause := strings.TrimSpace(s.Lifecycle.CancelCause(runID))
	if cause == "" {
		return
	}
	reason := ""
	if s.Store != nil {
		if run, ok := s.Store.GetRun(runID); ok {
			reason = s.redactSecrets(run.ExitReason)
		}
	}
	s.appendEventLogged(runID, "run_cancel", map[string]any{
		"kind": "run_cancel", "at": time.Now(), "run_id": runID, "cause": cause, "reason": reason,
	})
}

func (s *Server) appendEventLogged(runID, what string, v any) {
	if err := s.appendEvent(runID, v); err != nil {
		if errors.Is(err, errNoJournal) {
			return
		}
		log.Printf("run %s：写 %s 事件失败：%v", runID, what, err)
	}
}

func (s *Server) appendJournalOnDisk(runID string, v any) error {
	path := filepath.Join(s.DataDir, "runs", runID+".jsonl")
	if s.Store != nil {
		if run, ok := s.Store.GetRun(runID); ok && strings.TrimSpace(run.LogPath) != "" {
			path = run.LogPath
		}
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	j := newRunJournal(f, s.redactJSONLine)
	err = j.append(v)
	if closeErr := j.close(); err == nil {
		err = closeErr
	}
	return err
}

func (s *Server) openJournal(runID, logPath string) (*runJournal, error) {
	f, err := os.Create(logPath)
	if err != nil {
		return nil, err
	}
	j := newRunJournal(f, s.redactJSONLine)
	s.journalsMu.Lock()
	if s.journals == nil {
		s.journals = map[string]*runJournal{}
	}
	s.journals[runID] = j
	s.journalsMu.Unlock()
	return j, nil
}

func (s *Server) journal(runID string) *runJournal {
	s.journalsMu.Lock()
	defer s.journalsMu.Unlock()
	return s.journals[runID]
}

func (s *Server) closeJournal(runID string) {
	s.journalsMu.Lock()
	j := s.journals[runID]
	delete(s.journals, runID)
	s.journalsMu.Unlock()
	if j != nil {
		_ = j.close()
	}
}

func (s *Server) appendEvent(runID string, v any) error {
	j := s.journal(runID)
	if j == nil {
		return errNoJournal
	}
	return j.append(v)
}

func (s *Server) OpenPurposeRunLog(runID string) (func(executor.Event), func()) {
	noop := func(executor.Event) {}
	if s == nil || strings.TrimSpace(runID) == "" || strings.TrimSpace(s.DataDir) == "" {
		return noop, func() {}
	}
	logDir := filepath.Join(s.DataDir, "runs")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		s.noteRunLogFailure(runID, err)
		return noop, func() {}
	}
	logPath := filepath.Join(logDir, runID+".jsonl")
	if _, err := s.openJournal(runID, logPath); err != nil {
		s.noteRunLogFailure(runID, err)
		return noop, func() {}
	}
	if s.Store != nil {
		_, _ = s.Store.UpdateRun(runID, func(r *model.Run) { r.LogPath = logPath })
	}
	emit := func(ev executor.Event) {
		if err := s.appendRunEvent(runID, ev); err != nil {
			log.Printf("run %s: 写事件失败：%v", runID, err)
		}
	}
	return emit, func() { s.closeJournal(runID) }
}

func appendRunWarning(r *model.Run, text string) {
	text = strings.TrimSpace(text)
	if r == nil || text == "" || len(r.Warnings) >= model.MaxRunWarnings {
		return
	}
	if slices.Contains(r.Warnings, text) {
		return
	}
	r.Warnings = append(r.Warnings, text)
}

func (s *Server) noteRunLogFailure(runID string, err error) {
	log.Printf("run %s: 无法写运行事件日志：%v", runID, err)
	if s.Store == nil {
		return
	}
	_, _ = s.Store.UpdateRun(runID, func(r *model.Run) {
		appendRunWarning(r, "无法写运行事件日志："+err.Error())
	})
}

func (s *Server) appendRunEvent(runID string, ev executor.Event) error {
	if ev.NativeFlow != nil {
		run, ok := s.Store.GetRun(runID)
		if !ok {
			return fmt.Errorf("HTTP 观察所属 run 不存在：%s", runID)
		}
		s.artifactMu.Lock()
		record, err := traffic.SaveCapture(s.CaseRoot, runID, run.IntentID, ev.SessionID, ev.NativeEventID, ev.NativeFlow, ev.NativeOperation)
		s.artifactMu.Unlock()
		ev.NativeFlow, ev.NativeOperation = nil, nil
		if err != nil {
			ev.Kind, ev.Text = "warning", "保存 HTTP 观察失败："+err.Error()
			_, _ = s.Store.UpdateRun(runID, func(r *model.Run) { appendRunWarning(r, ev.Text) })
		} else {
			ev.FlowRef = record.Ref
		}
	}
	if w := strings.TrimSpace(ev.Warning); w != "" {
		_, _ = s.Store.UpdateRun(runID, func(r *model.Run) { appendRunWarning(r, w) })
	}
	childEvent := strings.TrimSpace(ev.ParentSessionID) != ""
	if !childEvent && (ev.SessionID != "" || (ev.Kind == executor.KindToolResult && ev.NotOK())) {
		if err := s.Store.ObserveRun(runID, ev.SessionID, ev.Kind == executor.KindToolResult && ev.NotOK()); err != nil {
			return err
		}
	}
	if !childEvent && ev.Kind == executor.KindToolResult {
		at := ev.At
		if at.IsZero() {
			at = time.Now()
		}
		s.Store.ObserveToolResult(runID, at)
	}
	if s.Metrics != nil {
		if run, ok := s.Store.GetRun(runID); ok {
			s.Metrics.Observe(runID, run.Purpose, run.IntentID, ev)
		}
	}
	if ev.Native != nil {
		run, ok := s.Store.GetRun(runID)
		if !ok {
			return fmt.Errorf("原生结果所属 run 不存在：%s", runID)
		}
		if err := s.captureArtifact(&ev, runID, run.IntentID); err != nil {
			ev.Kind, ev.Text, ev.Native = "warning", err.Error(), nil
			_, _ = s.Store.UpdateRun(runID, func(r *model.Run) { appendRunWarning(r, ev.Text) })
		}
	}
	return s.appendEvent(runID, ev)
}

func (s *Server) noteRunEvent(runID string, at time.Time, kind, tool, text string) {
	s.Store.NoteEvent(runID, at, kind, tool, s.redactSecrets(text))
}

type collabEvent struct {
	Kind      string    `json:"kind"`
	At        time.Time `json:"at"`
	MessageID string    `json:"message_id"`
	From      string    `json:"from"`
	To        string    `json:"to"`
	Direction string    `json:"direction"`
	Delivery  string    `json:"delivery"`
	Text      string    `json:"text,omitempty"`
	V         int       `json:"v,omitempty"`
}

func (s *Server) appendCollabEvent(runID string, m model.Message, direction, delivery string) {
	if runID == "" {
		return
	}
	if direction == "" {
		direction = "in"
	}
	err := s.appendEvent(runID, collabEvent{
		Kind: "collab_message", At: time.Now(), MessageID: m.ID,
		From: m.FromParticipantID, To: m.ToParticipantID,
		Direction: direction, Delivery: delivery, Text: clipRunes(m.Text, 400),
	})
	if err != nil && !errors.Is(err, errNoJournal) {
		log.Printf("run %s: 写消息事件失败：%v", runID, err)
	}
}

type injectedEvent struct {
	Kind          string    `json:"kind"`
	At            time.Time `json:"at"`
	RunID         string    `json:"run_id"`
	Source        string    `json:"source"`
	MessageID     string    `json:"message_id,omitempty"`
	Bytes         int       `json:"bytes"`
	PromptSection string    `json:"prompt_section"`
	V             int       `json:"v,omitempty"`
}

func (s *Server) NoteInjected(runID, source, messageID string, bytes int, section string) {
	if runID == "" {
		return
	}
	err := s.appendEvent(runID, injectedEvent{
		Kind: "injected", At: time.Now(), RunID: runID, Source: source,
		MessageID: messageID, Bytes: bytes, PromptSection: section,
	})
	if err != nil && !errors.Is(err, errNoJournal) {
		log.Printf("run %s: 写注入事件失败：%v", runID, err)
	}
}

const nativeSubagentTool = "subagent"
const nativeSubagentInfo = "本轮使用 harness 原生 subagent：子会话归父会话管理（父会话结束会取消并等待子会话），Saker 账本不单独登记其 run，usage 计入本 run 的观测，Saker 不单独取消；异步子会话的结果在后续回合到达，由父执行者声明为事实。"

func (s *Server) noteNativeSubagentUsage(runID string, ev executor.Event) {
	if runID == "" || ev.Tool != nativeSubagentTool || (ev.Kind != executor.KindToolCall && ev.Kind != executor.KindToolResult) {
		return
	}
	first := false
	if _, err := s.Store.UpdateRun(runID, func(r *model.Run) {
		if ev.Kind == executor.KindToolCall {
			first = r.NativeSubagentCalls == 0
			r.NativeSubagentCalls++
			if first {
				r.Infos = append(r.Infos, nativeSubagentInfo)
			}
		} else {
			r.NativeSubagentDurationMS += int64(ev.DurationMs)
		}
	}); err != nil {
		log.Printf("run %s: 记录原生 subagent 失败：%v", runID, err)
		return
	}
	if first {
		s.appendEventLogged(runID, "info", map[string]any{"kind": "info", "at": time.Now(), "text": nativeSubagentInfo})
	}
}

func (s *Server) markNativeSubagentObservation(runID string, ev *executor.Event) {
	if runID == "" || ev == nil || ev.Kind != executor.KindToolCall || ev.Tool != nativeSubagentTool {
		return
	}
	run, ok := s.Store.GetRun(runID)
	if !ok || run.SessionActivity == executor.SessionActivityActive {
		return
	}
	ev.SessionActivity = executor.SessionActivityUnknown
}

func (s *Server) noteSessionActivity(runID string, ev executor.Event) {
	activity := strings.TrimSpace(ev.SessionActivity)
	if runID == "" || activity == "" {
		return
	}
	before, _ := s.Store.GetRun(runID)
	if _, err := s.Store.UpdateRun(runID, func(r *model.Run) {
		r.SessionActivity = activity
	}); err != nil {
		log.Printf("run %s: 记录子会话状态失败：%v", runID, err)
		return
	}
	if before.SessionActivity == executor.SessionActivityActive && activity != executor.SessionActivityActive {
		s.kickRoute()
	}
}

func (s *Server) addRunWarning(runID, text string) {
	text = strings.TrimSpace(text)
	if s == nil || s.Store == nil || text == "" || runID == "" {
		return
	}
	_, _ = s.Store.UpdateRun(runID, func(r *model.Run) { appendRunWarning(r, text) })
}

func (s *Server) flushRunWarnings(runID string) {
	run, ok := s.Store.GetRun(runID)
	if !ok || len(run.Warnings) == 0 {
		return
	}
	clean := make([]string, len(run.Warnings))
	changed := false
	for i, w := range run.Warnings {
		clean[i] = s.redactSecrets(w)
		if clean[i] != w {
			changed = true
		}
	}
	if changed {
		run.Warnings = clean
		_, _ = s.Store.UpdateRun(runID, func(r *model.Run) { r.Warnings = clean })
	}
	for _, w := range run.Warnings {
		if err := s.appendEvent(runID, runWarningEvent{Kind: "warning", At: time.Now(), Text: w}); err != nil {
			log.Printf("run %s：写告警事件失败：%v", runID, err)
			break
		}
	}
}

func (s *Server) noteDispatchGaps(runID, intentID string, gaps []string) {
	if s == nil || s.Store == nil || runID == "" || len(gaps) == 0 {
		return
	}
	text := s.redactSecrets("派发缺证据（" + intentID + "）：" + strings.Join(gaps, "；"))
	s.noteRunEvent(runID, time.Now(), "dispatch_gap", "", text)
	if err := s.appendEvent(runID, runWarningEvent{Kind: "dispatch_gap", At: time.Now(), Text: text}); err != nil {
		log.Printf("run %s：写派发缺证据事件失败：%v", runID, err)
	}
}

func (s *Server) journalPath(run model.Run) string {
	if strings.TrimSpace(run.LogPath) != "" {
		return run.LogPath
	}
	return filepath.Join(s.DataDir, "runs", run.ID+".jsonl")
}
