package decider

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/board"
	"github.com/kksty/saker/internal/contract"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/state"
	"github.com/kksty/saker/internal/store"
)

func TestCommanderRoundPromptCarriesDocumentTextVerbatim(t *testing.T) {
	docs := "## 约束\n不要删除或修改真实数据。\n\n## 起点\n10.0.0.0/24\n\n"
	p := CommanderRoundPrompt(board.View{}, "", docs, ContextStatus{}, RoundContext{})
	if strings.Count(p, docs) != 1 {
		t.Fatalf("documents rendered %d times, want 1:\n%s", strings.Count(p, docs), p)
	}
	if strings.Count(p, contract.OperatorPriority) != 1 {
		t.Fatalf("priority sentence rendered %d times, want 1:\n%s", strings.Count(p, contract.OperatorPriority), p)
	}
	empty := CommanderRoundPrompt(board.View{}, "", "", ContextStatus{}, RoundContext{})
	if strings.Contains(empty, "## 约束") || strings.Contains(empty, "## 起点") {
		t.Fatalf("empty documents must not create empty sections:\n%s", empty)
	}
}

func newStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func TestRoundPromptReportsContextPressure(t *testing.T) {
	p := CommanderRoundPrompt(board.View{}, "笔记", "", ContextStatus{Used: 90000, Window: 128000}, RoundContext{})
	if !strings.Contains(p, "90000/128000（70%）") {
		t.Fatalf("prompt does not report pressure:\n%s", p)
	}
	if strings.Contains(p, "## 交接（本轮必做）") {
		t.Fatalf("70%% must not be a handoff round:\n%s", p)
	}
}

func TestCommanderPromptStatesConcurrencyAndPremiseDiscipline(t *testing.T) {
	p := CommanderRoundPrompt(board.View{}, "", "", ContextStatus{}, RoundContext{})
	for _, want := range []string{
		"max_runs 限制同时 running 的 run 数",
		"不是意图数",
		"也不是机器数",
		"槽不按机器分配",
		"commander/verifier/report 不计入",
		"意图之间的衔接靠挂载体现",
		"挂载的事实被更正后，重读相关的 pending 意图",
	} {
		if !strings.Contains(p, want) {
			t.Fatalf("commander prompt missing %q:\n%s", want, p)
		}
	}
}

func TestCommanderPromptSeparatesMachinesIntentsAndSlots(t *testing.T) {
	p := CommanderRoundPrompt(board.View{}, "", "", ContextStatus{}, RoundContext{})
	for _, want := range []string{
		"目标机器数不是意图数",
		"就可以有几条意图同时测试它",
		"已有意图在跑不妨碍再派",
		"意图之间相关联时（同机、共用现场、互为前提）分工与合作是必须的",
		"说明里写明相关联的意图",
		"怎么配合由他们按现场协调",
		"鼓励他们主动交流",
	} {
		if !strings.Contains(p, want) {
			t.Fatalf("commander prompt missing %q:\n%s", want, p)
		}
	}
}

func TestCommanderPromptWritesSceneJudgementsAsPossibilities(t *testing.T) {
	p := CommanderRoundPrompt(board.View{}, "", "", ContextStatus{}, RoundContext{})
	for _, want := range []string{
		"你不在现场",
		"写成可能性并带上依据的事实 id",
		"不写成定论",
		"执行者会把定论当成已确认的前提，而先到现场的是它",
	} {
		if !strings.Contains(p, want) {
			t.Fatalf("commander prompt missing %q:\n%s", want, p)
		}
	}
}

func TestHandoffRoundAtEightyFivePercent(t *testing.T) {
	p := CommanderRoundPrompt(board.View{}, "笔记", "", ContextStatus{Used: 110000, Window: 128000}, RoundContext{})
	for _, needle := range []string{
		"上下文已经到 85%", "不派新意图", "## 交接（本轮必做）",
		"笔记 API", "整份重写", "留什么、删什么由你定",
		"不是轮次日志",
		"从账本重新推导", "上一版只当待核对清单", "当前存在的 fact id",
	} {
		if !strings.Contains(p, needle) {
			t.Fatalf("handoff prompt missing %q:\n%s", needle, p)
		}
	}
}

func TestHandoffLineStaysBeforeHarnessCompactionForEveryWindow(t *testing.T) {
	for _, window := range []int{32768, 65536, 100000, 128000, 200000, 1000000} {
		status := ContextStatus{Window: window}
		boundary := window - harnessCompactionReserveFor(window)
		at := status.HandoffAt()
		if at >= boundary {
			t.Fatalf("window %d: handoff line %d is not before the harness compaction boundary %d", window, at, boundary)
		}
		if at > window*HandoffPercent/100 {
			t.Fatalf("window %d: handoff line %d exceeds the %d%% ceiling", window, at, HandoffPercent)
		}
		before := ContextStatus{Used: at - 1, Window: window}
		reached := ContextStatus{Used: at, Window: window}
		if before.Handoff() || !reached.Handoff() {
			t.Fatalf("window %d: handoff line %d does not switch pressure at the token boundary", window, at)
		}
		if !before.Warn() {
			t.Fatalf("window %d: warning at %d did not start before the handoff line %d", window, before.WarnAt(), at)
		}
		if reached.Warn() {
			t.Fatalf("window %d: warning must yield to the handoff round at %d", window, at)
		}
	}
	want := map[int]int{32768: 16384, 65536: 32768, 100000: 67232, 128000: 95232, 200000: 167232, 1000000: 850000}
	for window, tokens := range want {
		if got := (ContextStatus{Window: window}).HandoffAt(); got != tokens {
			t.Errorf("window %d: handoff at %d tokens, want %d", window, got, tokens)
		}
	}
	if (ContextStatus{Used: 110000, Window: 128000}).Handoff() != true {
		t.Fatal("the old 85% pressure point on a 128k window must already be past the new handoff line")
	}
	if old := 100000 * HandoffPercent / 100; old < 100000-harnessCompactionReserveFor(100000) {
		t.Fatal("fixture assumption broken: the old 85% line on a 100k window was still before compaction")
	}
}

func TestHandoffNoteDerivesFromTheLedger(t *testing.T) {
	for _, want := range []string{
		"从账本重新推导", "上一版只当待核对清单", "当前存在的 fact id",
		"先处理下方「事实已变化」清单", "逐条回到事实/意图/目标", "写完前逐条自查",
		"留什么、删什么由你定", "笔记里留什么、写多长由你判断", "未决问题可以保持未决",
	} {
		if !strings.Contains(handoffSection, want) {
			t.Fatalf("handoff contract lost %q:\n%s", want, handoffSection)
		}
	}
	for _, kept := range []string{"不是轮次日志", "别抄事实正文"} {
		if !strings.Contains(handoffSection, kept) {
			t.Fatalf("handoff contract lost %q:\n%s", kept, handoffSection)
		}
	}
	for _, banned := range []string{
		"至少写清", "- 目标与证据进度", "已确认的结论：用 fact id", "待验证线索 / 已排除死路", "活跃意图与停放", "你回来后的第一个动作",
	} {
		if strings.Contains(handoffSection, banned) {
			t.Fatalf("handoff contract still carries a mandatory checklist item %q:\n%s", banned, handoffSection)
		}
	}
	listFirst := strings.Index(handoffSection, "先处理")
	staleFirst := strings.Index(handoffSection, "先处理下方")
	entryByEntry := strings.Index(handoffSection, "逐条回到")
	if listFirst < 0 || staleFirst < 0 || entryByEntry < 0 || listFirst >= entryByEntry || staleFirst >= entryByEntry {
		t.Fatalf("stale list must be processed before the per-entry re-check (first=%d stale=%d entries=%d):\n%s",
			listFirst, staleFirst, entryByEntry, handoffSection)
	}
}

func TestHandoffRoundWithStaleFactsCarriesListAndDerivation(t *testing.T) {
	p := CommanderRoundPrompt(board.View{}, testNote, "",
		ContextStatus{Used: 110000, Window: 128000},
		RoundContext{Resume: true, StaleNoteFacts: []string{"f_x"}})
	for _, want := range []string{
		"## 交接（本轮必做）",
		"笔记引用的事实已变化，按 ID 重读再判断：f_x",
		"从账本重新推导",
		"上一版只当待核对清单",
		"先处理下方",
		"逐条回到",
		"当前存在的 fact id",
	} {
		if !strings.Contains(p, want) {
			t.Fatalf("handoff prompt missing %q:\n%s", want, p)
		}
	}
	contract := strings.Index(p, "## 交接（本轮必做）")
	staleList := strings.Index(p, "笔记引用的事实已变化")
	if contract < 0 || staleList < 0 || staleList < contract {
		t.Fatalf("the stale-fact list must be present below the handoff contract (contract=%d list=%d):\n%s", contract, staleList, p)
	}
}

func TestStatePromptSaysTheNoteIsEditable(t *testing.T) {
	for _, rc := range []RoundContext{
		{Resume: false, StatePath: "/data/state.md"},
		{Resume: true, StatePath: "/data/state.md"},
	} {
		p := CommanderRoundPrompt(board.View{}, "笔记", "", ContextStatus{}, rc)
		for _, needle := range []string{"不是轮次日志", "只写对下一轮有价值的判断与线索", "别抄正文", "直接删掉", "整份重写或删改"} {
			if !strings.Contains(p, needle) {
				t.Fatalf("note prompt (resume=%v) missing %q:\n%s", rc.Resume, needle, p)
			}
		}
	}
}

func TestWarnRoundBeforeHandoff(t *testing.T) {
	p := CommanderRoundPrompt(board.View{}, "笔记", "", ContextStatus{Used: 90000, Window: 128000}, RoundContext{})
	if !strings.Contains(p, "接近交接线") {
		t.Fatalf("70%% must warn about the handoff line:\n%s", p)
	}
	if strings.Contains(p, "## 交接（本轮必做）") {
		t.Fatalf("70%% must not be a handoff round:\n%s", p)
	}
}

func TestCompactedRoundContinuesFromNote(t *testing.T) {
	p := CommanderRoundPrompt(board.View{}, "笔记", "", ContextStatus{Used: 20000, Window: 128000, Compacted: true}, RoundContext{})
	for _, needle := range []string{"压缩过上下文", "按当前有效指令和新观察自行决定下一步", "当时条件与判断"} {
		if !strings.Contains(p, needle) {
			t.Fatalf("post-compaction prompt missing %q:\n%s", needle, p)
		}
	}
	if strings.Contains(p, "## 交接（本轮必做）") {
		t.Fatalf("a compacted 16%% session is not a handoff round:\n%s", p)
	}
}

func TestUnknownWindowHasNoPressureSection(t *testing.T) {
	p := CommanderRoundPrompt(board.View{}, "笔记", "", ContextStatus{Used: 50000}, RoundContext{})
	if strings.Contains(p, "## 上下文") {
		t.Fatalf("unknown window must not invent pressure:\n%s", p)
	}
	if (ContextStatus{Used: 50000, Window: 0}).Handoff() {
		t.Fatal("unknown window must never schedule a handoff")
	}
}

func TestHandoffHappensOncePerPressureCycle(t *testing.T) {
	c := ContextStatus{Used: 110000, Window: 128000}
	if !c.Handoff() {
		t.Fatal("85% must schedule the first handoff")
	}
	c.HandoffDone = true
	if c.Handoff() {
		t.Fatal("a second round in the same cycle repeated the handoff")
	}
}

func TestRunnerCarriesContextAcrossRounds(t *testing.T) {
	st := newStore(t)
	mem := state.New(filepath.Join(t.TempDir(), "state.md"))
	var prompts []string
	r := NewRunner(st, mem, "")
	r.ModelName = "test-model"
	r.ContextWindow = 128000
	r.Commander = func(ctx context.Context, round string, resume bool) (RoundResult, error) {
		prompts = append(prompts, round)
		switch len(prompts) {
		case 1:
			return RoundResult{Tokens: 10, ContextTokens: 110000}, nil
		case 2:
			return RoundResult{Tokens: 5, ContextTokens: 20000, Compacted: true,
				RunID:   completeNoteRound(t, st, ctx, "交接"),
				Actions: []Action{{Kind: "state", Text: "交接"}}}, nil
		default:
			return RoundResult{Tokens: 1}, nil
		}
	}

	r.Run(context.Background(), "first", true)
	before := r.Status().Stalled
	d := r.Run(context.Background(), "second", true)
	if !strings.Contains(prompts[1], "## 交接（本轮必做）") {
		t.Fatalf("second round is not a handoff round:\n%s", prompts[1])
	}
	if r.Status().Stalled != before {
		t.Fatal("a handoff round must not count as a stalled direction")
	}
	if !hasNote(d.Notes, "交接轮") || hasNote(d.Notes, "没有写笔记") {
		t.Fatalf("handoff notes = %v", d.Notes)
	}

	r.Run(context.Background(), "third", true)
	if !strings.Contains(prompts[2], "压缩过上下文") {
		t.Fatalf("third round does not know it was compacted:\n%s", prompts[2])
	}
}

func TestHandoffRoundWithoutNoteIsRecorded(t *testing.T) {
	st := newStore(t)
	r := NewRunner(st, state.New(filepath.Join(t.TempDir(), "state.md")), "")
	r.ModelName = "test-model"
	r.ContextWindow = 128000
	var rounds int
	var prompts []string
	r.Commander = func(ctx context.Context, round string, resume bool) (RoundResult, error) {
		rounds++
		prompts = append(prompts, round)
		if rounds == 1 {
			return RoundResult{Tokens: 1, ContextTokens: 110000}, nil
		}
		return RoundResult{Tokens: 1, ContextTokens: 112000}, nil
	}
	r.Run(context.Background(), "first", true)
	d := r.Run(context.Background(), "handoff", true)
	if !hasNote(d.Notes, "没有写笔记") {
		t.Fatalf("missing handoff was not recorded: %v", d.Notes)
	}
	d = r.Run(context.Background(), "after", true)
	if !strings.Contains(prompts[2], "## 交接（本轮必做）") {
		t.Fatalf("a missing note must retry the handoff:\n%s", prompts[2])
	}
	if !hasNote(d.Notes, "没有写笔记") {
		t.Fatalf("the retry did not record the missing note: %v", d.Notes)
	}
}

func TestCompactionPreservesEarlierHandoff(t *testing.T) {
	r := NewRunner(newStore(t), nil, "")
	r.ModelName = "fixture"
	r.ContextWindow = 128000
	r.lastContext = 110000
	var prompts []string
	r.Commander = func(ctx context.Context, prompt string, _ bool) (RoundResult, error) {
		prompts = append(prompts, prompt)
		switch len(prompts) {
		case 1:
			return RoundResult{RunID: completeNoteRound(t, r.Store, ctx, "交接"), ContextTokens: 111000, Actions: []Action{{Kind: "state"}}}, nil
		case 2:
			return RoundResult{ContextTokens: 20000, Compacted: true}, nil
		default:
			return RoundResult{ContextTokens: 21000}, nil
		}
	}
	for range 3 {
		r.Run(context.Background(), "manual", true)
	}
	if !strings.Contains(prompts[0], "## 交接（本轮必做）") {
		t.Fatal("fixture did not complete an initial handoff")
	}
	if strings.Contains(prompts[2], "## 交接（本轮必做）") {
		t.Fatal("compaction discarded the earlier handoff and requested a redundant repair")
	}
	if !strings.Contains(prompts[2], "压缩过上下文") {
		t.Fatal("post-compaction round lost the compaction notice")
	}
	r.lastContext = 110000
	r.Run(context.Background(), "manual", true)
	if !strings.Contains(prompts[3], "## 交接（本轮必做）") {
		t.Fatal("the next pressure cycle skipped its handoff")
	}
}

func TestUnreadableNoteBlocksRoundUntilRepaired(t *testing.T) {
	st := newStore(t)
	if _, err := st.AddGoal(model.Goal{Statement: "fixture goal"}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "state.md")
	if err := os.Mkdir(path, 0o755); err != nil {
		t.Fatal(err)
	}
	mem := state.New(path)
	r := NewRunner(st, mem, "")
	r.ModelName = "fixture"
	calls := 0
	var received string
	r.Commander = func(_ context.Context, prompt string, _ bool) (RoundResult, error) {
		calls++
		received = prompt
		return RoundResult{Tokens: 1}, nil
	}
	before := st.CommanderAttention().DeliveredThrough
	d := r.Run(context.Background(), "manual", true)
	if d == nil || !strings.Contains(d.Error, "读取指挥官笔记") || d.Tokens != 0 || d.AttentionDelivered {
		t.Fatalf("unreadable memory was not reported as a blocked round: %+v", d)
	}
	if calls != 0 || st.CommanderAttention().DeliveredThrough != before {
		t.Fatal("a note read failure called the model or consumed its input")
	}
	if _, ok := st.PendingDelivery("commander"); ok {
		t.Fatal("a note read failure marked undelivered context as shown")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := mem.Save("recovered note"); err != nil {
		t.Fatal(err)
	}
	if d = r.Run(context.Background(), "manual", true); d == nil || d.Error != "" || calls != 1 {
		t.Fatalf("repaired note did not unblock the round: %+v (calls=%d)", d, calls)
	}
	if !strings.Contains(received, "recovered note") {
		t.Fatal("recovered round did not receive its note")
	}
}

func hasNote(notes []string, want string) bool {
	for _, n := range notes {
		if strings.Contains(n, want) {
			return true
		}
	}
	return false
}

func TestSeedContextAfterRestart(t *testing.T) {
	st := newStore(t)
	run, err := st.AddRun(model.Run{Purpose: "commander"})
	if err != nil {
		t.Fatal(err)
	}
	st.ProgressRun(run.ID, 900000)
	if _, err := st.UpdateRun(run.ID, func(r *model.Run) { r.ContextWindow = 1000000 }); err != nil {
		t.Fatal(err)
	}
	r := NewRunner(st, state.New(filepath.Join(t.TempDir(), "state.md")), "")
	r.ContextWindow = 128000
	r.seedContext()
	if got := r.windowLocked(); got != 1000000 {
		t.Fatalf("seeded window = %d, want the harness-reported 1000000", got)
	}
	status := ContextStatus{Used: r.lastContext, Window: r.windowLocked()}
	if status.Percent() != 90 || !status.Handoff() {
		t.Fatalf("seeded pressure = %d%%, want a 90%% handoff", status.Percent())
	}
}

func TestRunnerUsesHarnessReportedWindow(t *testing.T) {
	st := newStore(t)
	var prompts []string
	r := NewRunner(st, state.New(filepath.Join(t.TempDir(), "state.md")), "")
	r.ModelName = "test-model"
	r.ContextWindow = 128000
	r.Commander = func(ctx context.Context, round string, resume bool) (RoundResult, error) {
		prompts = append(prompts, round)
		if len(prompts) == 1 {
			return RoundResult{Tokens: 1, ContextTokens: 500000, ContextWindow: 1000000}, nil
		}
		return RoundResult{Tokens: 1}, nil
	}
	r.Run(context.Background(), "first", true)
	r.Run(context.Background(), "second", true)
	if !strings.Contains(prompts[1], "500000/1000000（50%）") {
		t.Fatalf("second round did not use the harness window:\n%s", prompts[1])
	}
	if strings.Contains(prompts[1], "## 交接（本轮必做）") {
		t.Fatal("50% of the harness window must not be a handoff round")
	}
}

func TestCommanderRunsTheRound(t *testing.T) {
	st := newStore(t)
	mem := state.New(filepath.Join(t.TempDir(), "state.md"))
	var got string
	var resume bool
	r := NewRunner(st, mem, "")
	r.ModelName = "test-model"
	r.Session = func() RoundContext { return RoundContext{Resume: true} }
	r.Commander = func(ctx context.Context, round string, res bool) (RoundResult, error) {
		got, resume = round, res
		return RoundResult{Tokens: 1234, Actions: []Action{{Kind: "intent", ID: "in_1", Text: "验证"}}}, nil
	}
	d := r.Run(context.Background(), "test", true)
	if d == nil || d.Error != "" {
		t.Fatalf("decision = %+v", d)
	}
	if !resume {
		t.Fatal("the runner should ask to continue the session")
	}
	for _, needle := range []string{"## board", "## 本轮"} {
		if !strings.Contains(got, needle) {
			t.Fatalf("round prompt missing %q: %q", needle, got)
		}
	}
	if len(d.Actions) != 1 || d.Actions[0].Kind != "intent" {
		t.Fatalf("actions = %+v, want the API-recorded action", d.Actions)
	}
	if d.Tokens != 1234 {
		t.Fatalf("tokens = %d, want the session's total", d.Tokens)
	}
}

func TestCommanderStallIsRecordedAsRoundError(t *testing.T) {
	st := newStore(t)
	r := NewRunner(st, state.New(filepath.Join(t.TempDir(), "state.md")), "")
	r.ModelName = "test-model"
	r.Commander = func(ctx context.Context, round string, resume bool) (RoundResult, error) {
		return RoundResult{Tokens: 7}, ErrCommanderStalled
	}
	d := r.Run(context.Background(), "first", true)
	if d == nil || !strings.Contains(d.Error, "model_stall") {
		t.Fatalf("decision = %+v, want the stall as the round error", d)
	}
	if hasNote(d.Notes, "由 harness 指挥官会话执行") {
		t.Fatalf("a stalled round was recorded as a normal round: %v", d.Notes)
	}
	if got := r.Status().LastError; !strings.Contains(got, "model_stall") {
		t.Fatalf("decider last_error = %q, want the stall reason", got)
	}
}
