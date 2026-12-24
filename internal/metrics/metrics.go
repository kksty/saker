package metrics

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/kksty/saker/internal/executor"
)

const FileName = "phase1.jsonl"

const (
	ClassSessionFirst   = "session_first"
	ClassPostCompaction = "post_compaction_first"
	ClassWarmResume     = "warm_resume"
	ClassWarm           = "warm"
)

const (
	CancelShutdownRestart = "shutdown_restart"
	CancelOperatorPause   = "operator_pause"
	CancelRoundTimeout    = "round_timeout"
	CancelModelStall      = "model_stall"
	CancelIdleTimeout     = "idle_timeout"
	CancelProjectStop     = "project_stop"
	CancelOther           = "other"
)

type runState struct {
	firstSeen bool
	lastCtx   int
	compacted bool
}

type Recorder struct {
	mu       sync.Mutex
	path     string
	sessions map[string]bool
	runs     map[string]*runState
	broken   bool
}

func Open(dataDir string) *Recorder {
	if dataDir == "" {
		return nil
	}
	dir := filepath.Join(dataDir, "metrics")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil
	}
	return &Recorder{path: filepath.Join(dir, FileName), sessions: map[string]bool{}, runs: map[string]*runState{}}
}

func (r *Recorder) SeedSessions(ids ...string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, id := range ids {
		if id = strings.TrimSpace(id); id != "" {
			r.sessions[id] = true
		}
	}
}

func (r *Recorder) Path() string {
	if r == nil {
		return ""
	}
	return r.path
}

func (r *Recorder) Close() {}

func (r *Recorder) append(v map[string]any) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.broken {
		return
	}
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	f, err := os.OpenFile(r.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		r.broken = true
		return
	}
	if _, err := f.Write(append(b, '\n')); err != nil {
		r.broken = true
	}
	_ = f.Close()
}

func (r *Recorder) Observe(runID, purpose, intentID string, ev executor.Event) {
	if r == nil || runID == "" {
		return
	}
	switch ev.Kind {
	case executor.KindStatus:
		if ev.Compact != nil && ev.Compact.Error == "" {
			r.mu.Lock()
			st := r.state(runID)
			st.compacted = true
			r.mu.Unlock()
		}
	case executor.KindToolResult:
		if ev.Text != "" {
			r.append(map[string]any{
				"t": "tool", "at": time.Now().UnixMilli(), "run": runID,
				"bytes": len(ev.Text), "ok": ev.IsOK(), "tool": ev.Tool,
			})
		}
	case executor.KindUsage:
		r.usage(runID, purpose, intentID, ev)
	}
}

func (r *Recorder) state(runID string) *runState {
	st := r.runs[runID]
	if st == nil {
		st = &runState{}
		r.runs[runID] = st
	}
	return st
}

func (r *Recorder) usage(runID, purpose, intentID string, ev executor.Event) {
	r.mu.Lock()
	st := r.state(runID)
	runFirst := !st.firstSeen
	sessionFirst := ev.SessionID != "" && !r.sessions[ev.SessionID]
	postCompaction := st.compacted
	class := ClassWarm
	switch {
	case sessionFirst:
		class = ClassSessionFirst
	case postCompaction:
		class = ClassPostCompaction
	case runFirst:
		class = ClassWarmResume
	}
	st.firstSeen = true
	st.compacted = false
	st.lastCtx = ev.ContextTokens
	if ev.SessionID != "" {
		r.sessions[ev.SessionID] = true
	}
	r.mu.Unlock()

	r.append(map[string]any{
		"t": "request", "at": time.Now().UnixMilli(),
		"run": runID, "purpose": purpose, "intent": intentID,
		"session": ev.SessionID, "class": class,
		"run_first": runFirst, "session_first": sessionFirst, "post_compaction": postCompaction,
		"input": ev.InputTokens, "output": ev.OutputTokens,
		"cached": ev.CachedInputTokens, "cache_write": ev.CacheWriteTokens,
		"context": ev.ContextTokens, "window": ev.ContextWindow,
		"requests": ev.UsageRequests, "total": ev.Tokens,
	})
}

func (r *Recorder) Wake(reasons []string, heartbeat bool, promptBytes int) {
	r.append(map[string]any{
		"t": "wake", "at": time.Now().UnixMilli(),
		"reasons": reasons, "heartbeat": heartbeat, "bytes": promptBytes,
	})
}

func (r *Recorder) Cancel(runID, cause, reason, stopReason string) {
	r.append(map[string]any{
		"t": "cancel", "at": time.Now().UnixMilli(), "run": runID,
		"cause": cause, "reason": reason, "stop": stopReason,
		"class": ClassifyCancel(cause, reason),
	})
}

func ClassifyCancel(cause, reason string) string {
	switch cause {
	case "restart":
		return CancelShutdownRestart
	case "round_timeout":
		return CancelRoundTimeout
	case "model_stall":
		return CancelModelStall
	case "pause", "review_pause", "project_stop":
		return CancelProjectStop
	case "operator", "operator_wait", "park":
		return CancelOperatorPause
	case "watchdog":
		if containsAny(reason, "idle", "静默", "无事件", "no event") {
			return CancelIdleTimeout
		}
		return CancelOther
	default:
		return CancelOther
	}
}

func containsAny(s string, subs ...string) bool {
	low := strings.ToLower(s)
	for _, sub := range subs {
		if sub != "" && strings.Contains(low, strings.ToLower(sub)) {
			return true
		}
	}
	return false
}

type Summary struct {
	File          string         `json:"file"`
	Requests      int            `json:"requests"`
	ByClass       map[string]int `json:"by_class"`
	ByPurpose     map[string]int `json:"by_purpose"`
	CacheReadSum  int64          `json:"cache_read_sum"`
	ContextP50    int            `json:"context_p50"`
	ContextP90    int            `json:"context_p90"`
	FirstCacheP50 int            `json:"first_cache_p50"`
	FirstCacheP90 int            `json:"first_cache_p90"`
	Wakes         int            `json:"wakes"`
	WakeReasons   map[string]int `json:"wake_reasons"`
	Heartbeats    int            `json:"heartbeats"`
	Cancels       map[string]int `json:"cancels"`
}

func (r *Recorder) Summary() Summary {
	out := Summary{ByClass: map[string]int{}, ByPurpose: map[string]int{}, WakeReasons: map[string]int{}, Cancels: map[string]int{}}
	if r == nil {
		return out
	}
	out.File = r.path
	f, err := os.Open(r.path)
	if err != nil {
		return out
	}
	defer f.Close()
	var ctxs []int
	var firsts []int
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		var row map[string]any
		if json.Unmarshal(sc.Bytes(), &row) != nil {
			continue
		}
		switch row["t"] {
		case "request":
			out.Requests++
			if c, ok := row["class"].(string); ok {
				out.ByClass[c]++
			}
			if p, ok := row["purpose"].(string); ok && p != "" {
				out.ByPurpose[p]++
			} else {
				out.ByPurpose["executor"]++
			}
			ctxs = append(ctxs, intOf(row["context"]))
			out.CacheReadSum += int64(intOf(row["cached"]))
			if row["run_first"] == true {
				firsts = append(firsts, intOf(row["cached"]))
			}
		case "wake":
			out.Wakes++
			if hb, _ := row["heartbeat"].(bool); hb {
				out.Heartbeats++
			}
			if rs, ok := row["reasons"].([]any); ok {
				for _, v := range rs {
					if s, ok := v.(string); ok {
						out.WakeReasons[s]++
					}
				}
			}
		case "cancel":
			if c, ok := row["class"].(string); ok {
				out.Cancels[c]++
			}
		}
	}
	out.ContextP50, out.ContextP90 = percentile(ctxs, 50), percentile(ctxs, 90)
	out.FirstCacheP50, out.FirstCacheP90 = percentile(firsts, 50), percentile(firsts, 90)
	return out
}

func intOf(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case int64:
		return int(n)
	case json.Number:
		i, _ := n.Int64()
		return int(i)
	}
	return 0
}

func percentile(xs []int, p int) int {
	if len(xs) == 0 {
		return 0
	}
	sort.Ints(xs)
	idx := (len(xs) - 1) * p / 100
	return xs[idx]
}

func (s Summary) String() string {
	return fmt.Sprintf("requests=%d wakes=%d cancels=%v", s.Requests, s.Wakes, s.Cancels)
}
