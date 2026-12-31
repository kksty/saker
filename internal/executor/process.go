package executor

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

func runProcess(ctx context.Context, bin string, args []string, dir string, env []string, emit func(Event)) (Result, error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = dir
	if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	}
	setProcAttr(cmd)
	cmd.Cancel = func() error { killGroup(cmd); return nil }
	cmd.WaitDelay = 5 * time.Second

	var stderr cappedWriter
	cmd.Stderr = &stderr
	outPipe, err := cmd.StdoutPipe()
	if err != nil {
		return Result{ExitCode: -1}, err
	}

	if err := cmd.Start(); err != nil {
		return Result{ExitCode: -1}, err
	}

	res := Result{}
	var deltas strings.Builder
	sawMessage := false
	readFailed := false
	stopWatcher := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = outPipe.Close()
		case <-stopWatcher:
		}
	}()
	defer close(stopWatcher)

	reader := bufio.NewReaderSize(outPipe, 1<<20)
	for {
		line, readErr := reader.ReadString('\n')
		if len(strings.TrimSpace(line)) > 0 {
			ev := parseEvent(line)
			switch {
			case ev.Kind == KindMessageDelta:
				if deltas.Len() < 8<<10 {
					deltas.WriteString(ev.Text)
				}
			default:
				if ev.Kind == KindMessage && ev.Role == "assistant" && ev.Text != "" {
					sawMessage = true
				}
				res.Events++
				absorb(&res, ev)
				emit(ev)
			}
		}
		if readErr != nil {
			if readErr != io.EOF {
				readFailed = true
			}
			break
		}
	}
	if !sawMessage && deltas.Len() > 0 {
		ev := Event{Kind: KindMessage, Role: "assistant", Text: truncate(deltas.String(), 400), At: time.Now()}
		res.Events++
		absorb(&res, ev)
		emit(ev)
	}

	waitErr := cmd.Wait()
	stderrText := strings.TrimSpace(stderr.String())
	res = finishResult(res, waitErr, stderrText, readFailed)
	return res, nil
}

type cappedWriter struct {
	buf strings.Builder
}

const cappedWriterLimit = 64 << 10

func (w *cappedWriter) Write(p []byte) (int, error) {
	if room := cappedWriterLimit - w.buf.Len(); room > 0 {
		if len(p) <= room {
			w.buf.Write(p)
		} else {
			w.buf.Write(p[:room])
		}
	}
	return len(p), nil
}

func (w *cappedWriter) String() string { return w.buf.String() }

func finishResult(res Result, waitErr error, stderr string, readFailed bool) Result {
	res.ExitCode = 0
	if waitErr != nil {
		if ee, ok := waitErr.(*exec.ExitError); ok {
			res.ExitCode = ee.ExitCode()
		} else {
			res.ExitCode = -1
		}
	}
	if readFailed {
		if res.ExitCode == 0 {
			res.ExitCode = -1
		}
		detail := stderr
		if detail == "" && waitErr != nil {
			detail = waitErr.Error()
		}
		if detail == "" {
			res.Output = "读取 harness 事件流失败"
		} else {
			res.Output = "读取 harness 事件流失败：" + detail
		}
		return res
	}
	if stderr != "" {
		res.Output = stderr
		return res
	}
	if res.ExitCode != 0 && res.Output == "" && waitErr != nil {
		res.Output = waitErr.Error()
	}
	return res
}

func absorb(res *Result, ev Event) {
	if ev.ContextWindow > 0 {
		res.ContextWindow = ev.ContextWindow
	}
	if ev.ContextTokens > 0 {
		res.FinalContextTokens = ev.ContextTokens
		if ev.ContextTokens > res.ContextTokens {
			res.ContextTokens = ev.ContextTokens
		}
	}
	switch ev.Kind {
	case KindTurnEnd:
		res.StopReason = ev.StopReason
		res.IsError = ev.NotOK()
		if ev.Tokens > 0 {
			res.Tokens = ev.Tokens
		}
	case KindUsage:
		if res.Tokens == 0 && ev.Tokens > 0 {
			res.Tokens = ev.Tokens
		}
	case KindError:
		res.IsError = true
		if res.StopReason == "" {
			res.StopReason = "error"
		}
	case KindStatus:
		if ev.State != "" {
			res.LastState = ev.State
			lower := strings.ToLower(strings.TrimSpace(ev.State))
			switch {
			case ev.Compact != nil && ev.Compact.Error != "":
				res.CompactError = ev.Compact.Error
				res.CompactionUnknown = true
			case ev.Compact != nil:
				res.Compacted = true
				res.CompactionUnknown = false
				res.CompactBefore = ev.Compact.TokensBefore
				res.CompactAfter = ev.Compact.TokensAfter
				res.CompactKept = ev.Compact.KeptMessages
				res.FinalContextTokens = 0
			case strings.Contains(lower, "compact_start") || strings.Contains(lower, "compact_error"):
				res.CompactionUnknown = true
			case IsCompactionState(ev.State):
				res.Compacted = true
				res.CompactionUnknown = false
				res.FinalContextTokens = 0
			}
		}
	case KindMessage:
		if ev.Role == "assistant" && ev.Text != "" {
			res.Text = ev.Text
		}
	}
}

func ParseLine(line string) Event { return parseEvent(line) }

func parseEvent(line string) Event {
	trimmed := strings.TrimSpace(line)
	ev := Event{Kind: KindRaw, At: time.Now(), Text: truncate(trimmed, 400)}
	if !json.Valid([]byte(trimmed)) {
		return ev
	}
	ev.Raw = json.RawMessage(trimmed)

	var obj map[string]json.RawMessage
	if err := json.Unmarshal([]byte(trimmed), &obj); err != nil {
		return ev
	}
	_ = json.Unmarshal(obj["session_id"], &ev.SessionID)
	if ev.SessionID == "" {
		_ = json.Unmarshal(obj["sessionId"], &ev.SessionID)
	}
	payload := func(key string) bool { _, ok := obj[key]; return ok }

	switch {
	case payload("message"):
		var m struct {
			ID      string            `json:"id"`
			Role    string            `json:"role"`
			Content []json.RawMessage `json:"content"`
		}
		_ = json.Unmarshal(obj["message"], &m)
		ev.Kind, ev.Role = KindMessage, m.Role
		ev.MessageID = m.ID
		ev.Text = truncate(contentText(m.Content), 400)

	case payload("message_delta"):
		var md struct {
			Text string `json:"text"`
		}
		_ = json.Unmarshal(obj["message_delta"], &md)
		ev.Kind, ev.Role = KindMessageDelta, "assistant"
		ev.Text = truncate(md.Text, 400)

	case payload("tool_call"):
		var tc struct {
			ID   string `json:"id"`
			Name string `json:"name"`
			Kind string `json:"kind"`
		}
		_ = json.Unmarshal(obj["tool_call"], &tc)
		ev.Kind = KindToolCall
		ev.Tool = tc.Name
		ev.CallID = tc.ID
		ev.Text = truncate(strings.TrimSpace(tc.Name+" "+tc.Kind), 400)
		ev.Raw, ev.Warning = PlainToolArguments(ev.Raw)

	case payload("tool_result"):
		var tr struct {
			CallID     string            `json:"call_id"`
			Name       string            `json:"name"`
			IsError    bool              `json:"is_error"`
			DurationMs flexInt           `json:"duration_ms"`
			Output     []json.RawMessage `json:"output"`
		}
		_ = json.Unmarshal(obj["tool_result"], &tr)
		ev.Kind, ev.Tool = KindToolResult, tr.Name
		ev.OK = BoolPtr(!tr.IsError)
		ev.CallID = tr.CallID
		ev.DurationMs = int(tr.DurationMs)
		ev.Text = truncate(contentText(tr.Output), 400)

	case payload("turn_ended"):
		var te struct {
			StopReason    string         `json:"stop_reason"`
			Error         map[string]any `json:"error"`
			ContextTokens flexInt        `json:"context_tokens"`
			Usage         struct {
				TotalTokens flexInt            `json:"total_tokens"`
				Detail      map[string]flexInt `json:"detail"`
			} `json:"usage"`
		}
		_ = json.Unmarshal(obj["turn_ended"], &te)
		ev.Kind = KindTurnEnd
		ev.StopReason = te.StopReason
		ev.OK = BoolPtr(len(te.Error) == 0)
		ev.Tokens = int(te.Usage.TotalTokens)
		ev.ContextTokens = int(te.ContextTokens)
		if ev.ContextTokens == 0 {
			ev.ContextTokens = int(te.Usage.Detail["context_tokens"])
		}
		ev.ContextWindow = int(te.Usage.Detail["context_window"])
		ev.Text = truncate(te.StopReason, 400)

	case payload("turn_started"):
		ev.Kind = KindTurnStart

	case payload("usage"):
		var u struct {
			TotalTokens flexInt            `json:"total_tokens"`
			Detail      map[string]flexInt `json:"detail"`
		}
		_ = json.Unmarshal(obj["usage"], &u)
		ev.Kind, ev.Tokens = KindUsage, int(u.TotalTokens)
		ev.ContextTokens = int(u.Detail["context_tokens"])
		ev.ContextWindow = int(u.Detail["context_window"])

	case payload("error"):
		var perr struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		}
		_ = json.Unmarshal(obj["error"], &perr)
		ev.Kind = KindError
		ev.Text = truncate(strings.TrimSpace(perr.Code+" "+perr.Message), 400)

	case payload("status"):
		var st struct {
			State string `json:"state"`
		}
		if err := json.Unmarshal(obj["status"], &st); err != nil {
			var s string
			if json.Unmarshal(obj["status"], &s) == nil {
				st.State = s
			}
		}
		ev.Kind, ev.State = KindStatus, strings.TrimSpace(st.State)
		ev.Text = truncate(ev.State, 400)

	case payload("session_started"):
		ev.Kind = KindSession

	case payload("session_ended"):
		var se struct {
			Reason string `json:"reason"`
		}
		_ = json.Unmarshal(obj["session_ended"], &se)
		ev.Kind = KindSessionEnd
		ev.Text = truncate(se.Reason, 400)
	}
	return ev
}

func truncate(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

type flexInt int64

func (f *flexInt) UnmarshalJSON(b []byte) error {
	s := strings.Trim(strings.TrimSpace(string(b)), `"`)
	if s == "" || s == "null" {
		*f = 0
		return nil
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		*f = 0
		return nil
	}
	*f = flexInt(n)
	return nil
}

func contentText(items []json.RawMessage) string {
	var b strings.Builder
	for _, item := range items {
		var holder struct {
			Text json.RawMessage `json:"text"`
		}
		if json.Unmarshal(item, &holder) != nil {
			continue
		}
		raw := strings.TrimSpace(string(holder.Text))
		switch {
		case raw == "" || raw == "null":
			continue
		case strings.HasPrefix(raw, `"`):
			var s string
			if json.Unmarshal(holder.Text, &s) == nil {
				b.WriteString(s)
			}
		default:
			var nested struct {
				Text string `json:"text"`
			}
			if json.Unmarshal(holder.Text, &nested) == nil {
				b.WriteString(nested.Text)
			}
		}
	}
	return b.String()
}

func ResolveBin(name string) string {
	candidates := []string{name}
	if runtime.GOOS == "windows" && !strings.HasSuffix(name, ".exe") {
		candidates = []string{name + ".exe", name}
	}
	dirs := []string{"bin"}
	if self, err := os.Executable(); err == nil {
		dirs = append([]string{filepath.Dir(self)}, dirs...)
	}
	for _, dir := range dirs {
		for _, c := range candidates {
			p := filepath.Join(dir, c)
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				return p
			}
		}
	}
	for _, c := range candidates {
		if p, err := exec.LookPath(c); err == nil {
			return p
		}
	}
	return ""
}

func NormalizePath(p string) string {
	if p == "" {
		return ""
	}
	if st, err := os.Stat(p); err == nil && !st.IsDir() {
		return p
	}
	if runtime.GOOS == "windows" && !strings.HasSuffix(strings.ToLower(p), ".exe") {
		if st, err := os.Stat(p + ".exe"); err == nil && !st.IsDir() {
			return p + ".exe"
		}
	}
	return p
}
