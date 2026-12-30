package metrics

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kksty/saker/internal/executor"
)

func usage(session string, input, cached, ctx int) executor.Event {
	return executor.Event{
		Kind: executor.KindUsage, SessionID: session,
		InputTokens: input, OutputTokens: 10, CachedInputTokens: cached,
		ContextTokens: ctx, ContextWindow: 1_000_000, UsageRequests: 1,
	}
}

func TestContextPercentUsesEachReportedWindowAndSkipsUnknownCounts(t *testing.T) {
	r := Open(t.TempDir())
	defer r.Close()
	for _, tc := range [][2]int{{850, 1000}, {8500, 10000}, {0, 100}, {13000, 0}} {
		ev := usage("s1", 500, 100, tc[0])
		ev.ContextWindow = tc[1]
		r.Observe("r1", "commander", "", ev)
	}
	if s := r.Summary(); s.WindowSamples != 2 || s.ContextPercentP50 != 85 || s.ContextPercentP90 != 85 {
		t.Fatalf("窗口统计错误 %+v", s)
	}
}

func TestBoundaryClassification(t *testing.T) {
	r := Open(t.TempDir())
	defer r.Close()
	if r == nil {
		t.Fatal("recorder should open in a temp dir")
	}
	r.Observe("r1", "commander", "", usage("s1", 1000, 0, 1000))
	r.Observe("r1", "commander", "", usage("s1", 1200, 1000, 1200))
	r.Observe("r1", "commander", "", executor.Event{
		Kind: executor.KindStatus, State: "compact_end",
		Compact: &executor.CompactInfo{TokensBefore: 1200, TokensAfter: 300, KeptMessages: 12},
	})
	r.Observe("r1", "commander", "", usage("s1", 300, 200, 300))
	r.Observe("r2", "commander", "", usage("s1", 400, 300, 400))
	r.Observe("r3", "executor", "in_1", usage("s2", 500, 0, 500))

	sum := r.Summary()
	if sum.Requests != 5 {
		t.Fatalf("requests = %d", sum.Requests)
	}
	if sum.ByClass[ClassSessionFirst] != 2 {
		t.Fatalf("session_first = %d, want 2", sum.ByClass[ClassSessionFirst])
	}
	if sum.ByClass[ClassPostCompaction] != 1 {
		t.Fatalf("post_compaction = %d, want 1", sum.ByClass[ClassPostCompaction])
	}
	if sum.ByClass[ClassWarmResume] != 1 {
		t.Fatalf("warm_resume = %d, want 1", sum.ByClass[ClassWarmResume])
	}
	if sum.ByClass[ClassWarm] != 1 {
		t.Fatalf("warm = %d, want 1", sum.ByClass[ClassWarm])
	}
	if sum.ByPurpose["commander"] != 4 || sum.ByPurpose["executor"] != 1 {
		t.Fatalf("purpose counts = %v", sum.ByPurpose)
	}
}

func TestSeedSessionsMakesTheFirstPostRestartRequestWarm(t *testing.T) {
	r := Open(t.TempDir())
	defer r.Close()
	r.SeedSessions("s-warm")
	r.Observe("r-new", "commander", "", usage("s-warm", 1000, 800, 1000))
	sum := r.Summary()
	if sum.ByClass[ClassSessionFirst] != 0 {
		t.Fatalf("seeded session was classified session_first: %v", sum.ByClass)
	}
	if sum.ByClass[ClassWarmResume] != 1 {
		t.Fatalf("seeded session class = %v, want one warm_resume", sum.ByClass)
	}
}

func TestCancelVocabularyKeepsRawStrings(t *testing.T) {
	cases := map[[2]string]string{
		{"restart", "进程重启"}:           CancelShutdownRestart,
		{"round_timeout", "本轮超墙钟"}:    CancelRoundTimeout,
		{"model_stall", "空回复"}:        CancelModelStall,
		{"pause", "项目暂停"}:             CancelProjectStop,
		{"project_stop", "删除项目"}:      CancelProjectStop,
		{"operator", "人工取消"}:          CancelOperatorPause,
		{"operator_wait", "等待操作员"}:    CancelOperatorPause,
		{"watchdog", "run 无事件 30m"}:   CancelIdleTimeout,
		{"unknown_cause", "whatever"}: CancelOther,
	}
	for in, want := range cases {
		if got := ClassifyCancel(in[0], in[1]); got != want {
			t.Fatalf("ClassifyCancel(%q,%q) = %q, want %q", in[0], in[1], got, want)
		}
	}

	r := Open(t.TempDir())
	defer r.Close()
	r.Cancel("r1", "restart", "进程重启", "canceled")
	sum := r.Summary()
	if sum.Cancels[CancelShutdownRestart] != 1 {
		t.Fatalf("cancels = %v", sum.Cancels)
	}
}

func TestWakeHistogram(t *testing.T) {
	r := Open(t.TempDir())
	defer r.Close()
	r.Wake([]string{"heartbeat"}, true, 100)
	r.Wake([]string{"fact_notice", "goal"}, false, 120)
	r.Wake([]string{"fact_notice"}, false, 110)
	sum := r.Summary()
	if sum.Wakes != 3 || sum.Heartbeats != 1 {
		t.Fatalf("wakes=%d heartbeats=%d", sum.Wakes, sum.Heartbeats)
	}
	if sum.WakeReasons["fact_notice"] != 2 || sum.WakeReasons["heartbeat"] != 1 {
		t.Fatalf("reason histogram = %v", sum.WakeReasons)
	}
}

func TestNilRecorderIsNoop(t *testing.T) {
	var r *Recorder
	r.Observe("r", "commander", "", usage("s", 1, 0, 1))
	r.Wake([]string{"heartbeat"}, true, 0)
	r.Cancel("r", "operator", "", "")
	r.Close()
	if sum := r.Summary(); sum.Requests != 0 {
		t.Fatalf("summary on nil recorder = %+v", sum)
	}
	if r.Path() != "" {
		t.Fatalf("path on nil recorder = %q", r.Path())
	}
}

func TestOpenInUnwritableDirIsNil(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "metrics")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Skipf("cannot create blocker: %v", err)
	}
	if r := Open(dir); r != nil {
		t.Fatalf("Open should fail when metrics path is a file")
	}
}

func TestMessageDelayMatchesOnlyExactFirstObservationsAndSeparatesPromptFromSession(t *testing.T) {
	r := Open(t.TempDir())
	at := time.Unix(1700000000, 0)
	r.MessageStage("prompt_built", "r", []string{"a", "unknown"}, at.Add(2*time.Second))
	r.MessageStage("sent", "", []string{"a", "b", "c"}, at)
	r.MessageStage("session_message", "r", []string{"b"}, at.Add(5*time.Second))
	r.MessageStage("session_message", "next", []string{"b"}, at.Add(time.Minute))
	r.Observe("r", "", "", executor.Event{Kind: executor.KindMessage, Role: "assistant", MessageID: "c"})
	r.Observe("r", "", "", executor.Event{Kind: executor.KindMessage, Role: "user", MessageID: "c", ParentSessionID: "child"})
	s := r.Summary()
	if s.MessagesSent != 3 || s.PromptBuilt.Samples != 1 || s.PromptBuilt.P50MS != 2000 || s.SessionMessage.Samples != 1 || s.SessionMessage.P90MS != 5000 {
		t.Fatalf("delivery timings: %+v", s)
	}
}
