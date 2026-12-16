package board

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

// A report must not turn stale because writing it added a run. Run bookkeeping
// belongs to the decider's wake-up digest, not to "is this report still true".
func TestContentDigestIgnoresRunsButNotFacts(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateIntent(model.Intent{Title: "查一遍"}); err != nil {
		t.Fatal(err)
	}

	content := ContentDigest(Build(st, 20))
	decider := Digest(Build(st, 20))

	if _, err := st.AddRun(model.Run{Node: "local"}); err != nil {
		t.Fatal(err)
	}
	if got := ContentDigest(Build(st, 20)); got != content {
		t.Fatalf("a run changed the report digest: %s → %s", content, got)
	}
	if got := Digest(Build(st, 20)); got == decider {
		t.Fatalf("a run did not change the decider digest")
	}

	if _, err := st.AddFact(model.Fact{Kind: "vuln", Title: "新结论"}); err != nil {
		t.Fatal(err)
	}
	if got := ContentDigest(Build(st, 20)); got == content {
		t.Fatalf("a fact did not change the report digest")
	}
}

// The frontier names the mounted facts that no longer stand, so the decider
// sees them before proposing the same thing again. Ready only says the
// direction itself can start; the annotation is judgement input, not a refusal.
func TestFrontierMarksWithdrawnAndMissingPremises(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	good, _ := st.AddFact(model.Fact{Kind: "service", Title: "10.0.0.5:8080"})
	bad, _ := st.AddFact(model.Fact{Kind: "vuln", Title: "被撤回的结论"})
	if _, err := st.WithdrawFact(bad.ID, "operator", "", "fixture 撤回"); err != nil {
		t.Fatal(err)
	}

	ready, _ := st.CreateIntent(model.Intent{Title: "前提成立", FromFactIDs: []string{good.ID}})
	blocked, _ := st.CreateIntent(model.Intent{Title: "前提没了", FromFactIDs: []string{bad.ID, "f_gone"}})

	byID := map[string]FrontierItem{}
	for _, f := range Build(st, 20).Frontier {
		byID[f.ID] = f
	}
	if got := byID[ready.ID]; !got.Ready || len(got.Blocked) != 0 {
		t.Fatalf("ready direction = %+v", got)
	}
	if got := byID[blocked.ID]; len(got.Blocked) != 2 {
		t.Fatalf("blocked direction = %+v", got)
	}
}

// A review is an append-only record beside a fact: it is not a ledger fact
// change, so it must not wake the decider (no revision bump, no count change).
// The report content watermark still moves — that is TestContentDigestSeesReviewRecords.
func TestReviewRecordDoesNotWakeTheDecider(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	f, _ := st.AddFact(model.Fact{Kind: "vuln", Title: "待判定"})
	before := Digest(Build(st, 20))
	if _, err := st.ReviewFact(model.Review{FactID: f.ID, Verdict: "reject", Notes: "复现不了"}); err != nil {
		t.Fatal(err)
	}
	if after := Digest(Build(st, 20)); after != before {
		t.Fatalf("a review record woke the decider: %s → %s", before, after)
	}
}

// The digest used to be counts plus the bounded id lists, so an edit that moves
// no count and no id was skipped as "nothing changed": a fact's doc or summary
// rewritten, a ref added, or any edit to a row that had already fallen out of
// the top-N. The commander was awake-able only when the board changed shape, not
// when it changed meaning (D79). A doc edit below changes facts.total,
// facts.with_evidence, facts.with_refs and facts.withdrawn by zero, so only the
// ledger's write counter can make this test pass.
func TestDigestCoversEditsNoCountCanSee(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	var oldest model.Fact
	for i := 0; i < 25; i++ {
		f, err := st.AddFact(model.Fact{Kind: "note", Title: fmt.Sprintf("观察 %02d", i)})
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			oldest = f
		}
	}
	before := Digest(Build(st, 20))
	if _, err := st.UpdateFact(oldest.ID, func(f *model.Fact) {
		f.Doc = "重放命令：curl -s http://10.0.0.5:8080/healthz"
	}); err != nil {
		t.Fatal(err)
	}
	after := Digest(Build(st, 20))
	if after == before {
		t.Fatalf("a doc edit outside the top-N did not change the digest: %s", before)
	}
}

// A live run's pulse is "still alive", not news: NoteEvent and ProgressRun
// deliberately do not flush, so the write counter and the digest do not move.
// Waking on them would spend one commander round per executor event.
func TestDigestIgnoresLivePulse(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	in, err := st.CreateIntent(model.Intent{Title: "跑着"})
	if err != nil {
		t.Fatal(err)
	}
	run, err := st.AddRun(model.Run{IntentID: in.ID, Node: "local"})
	if err != nil {
		t.Fatal(err)
	}
	before := Digest(Build(st, 20))
	st.NoteEvent(run.ID, time.Now(), "tool_call", "bash", "nmap -p- 10.0.0.5")
	st.ProgressRun(run.ID, 12000)
	if after := Digest(Build(st, 20)); after != before {
		t.Fatalf("a live pulse woke the decider: %s → %s", before, after)
	}
}

// A stopped direction (operator stamp, watchdog stamp, or the last run's
// failure) waits in pending; the scheduler will never take it and only an
// explicit run/retry/continue clears the stop. The frontier must say so, or the
// decider waits for a direction it has itself stopped.
func TestStoppedDirectionIsNotReady(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	in, _ := st.CreateIntent(model.Intent{Title: "被停止的意图"})
	if _, err := st.UpdateIntent(in.ID, func(i *model.Intent) {
		i.StoppedBy, i.StoppedReason = model.StopActorOperator, "操作员停止"
	}); err != nil {
		t.Fatal(err)
	}
	for _, f := range Build(st, 20).Frontier {
		if f.ID == in.ID && f.Ready {
			t.Fatalf("stopped direction advertised as ready: %+v", f)
		}
	}
}

// A stopped pending direction is not queued work: the scheduler skips it, and
// it is counted once in Pending and once in Stopped — it stays visible so the
// commander can retry it. A parked direction is out of the working view.
func TestStoppedPendingIsNotOpen(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	stopped, _ := st.CreateIntent(model.Intent{Title: "停止的意图"})
	if _, err := st.UpdateIntent(stopped.ID, func(i *model.Intent) {
		i.StoppedBy, i.StoppedReason = model.StopActorOperator, "操作员停止"
	}); err != nil {
		t.Fatal(err)
	}
	parked, _ := st.CreateIntent(model.Intent{Title: "停放的意图"})
	if _, err := st.UpdateIntent(parked.ID, func(i *model.Intent) { i.Status = model.StatusParked }); err != nil {
		t.Fatal(err)
	}
	pending, _ := st.CreateIntent(model.Intent{Title: "可派的意图"})

	v := Build(st, 20)
	if len(v.Open) != 1 || v.Open[0].ID != pending.ID {
		t.Fatalf("open = %+v", v.Open)
	}
	if len(v.Stopped) != 1 || v.Stopped[0].ID != stopped.ID {
		t.Fatalf("stopped = %+v", v.Stopped)
	}
	if v.Intents.Stopped != 1 || v.Intents.Pending != 2 || v.Intents.Parked != 1 {
		t.Fatalf("counts = %+v", v.Intents)
	}
	for _, f := range v.Frontier {
		if f.ID == stopped.ID && (f.Ready || f.Status != model.StatusPending) {
			t.Fatalf("stopped frontier must be not-ready pending: %+v", f)
		}
	}
	if len(v.Frontier) != 2 {
		t.Fatalf("frontier must exclude parked directions: %+v", v.Frontier)
	}
}

// Coverage is what the ledger has actually seen, with a text-derived "someone
// is working on it" flag — not a scope parser and not a target assignment.
func TestCoverageShowsKnownHosts(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, title := range []string{"10.0.0.5:80", "10.0.0.6:22", "10.0.0.5:443"} {
		if _, err := st.AddFact(model.Fact{Kind: "service", Title: title, ClaimForm: model.ClaimFormObservation}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.AddFact(model.Fact{Kind: "host", Title: "10.0.0.7", ClaimForm: model.ClaimFormObservation}); err != nil {
		t.Fatal(err)
	}
	run, _ := st.CreateIntent(model.Intent{Title: "打 10.0.0.5", Description: "80/443"})
	_, _ = st.UpdateIntent(run.ID, func(i *model.Intent) { i.Status = model.StatusRunning })
	open, _ := st.CreateIntent(model.Intent{Title: "打 10.0.0.6", Description: "22"})
	_, _ = st.UpdateIntent(open.ID, func(i *model.Intent) { i.Status = model.StatusPending })

	v := Build(st, 20)
	by := map[string]CoverageItem{}
	for _, c := range v.Coverage {
		by[c.Host] = c
	}
	if got := by["10.0.0.5"]; got.Services != 2 || !got.Running {
		t.Fatalf("10.0.0.5 coverage = %+v", got)
	}
	if got := by["10.0.0.6"]; !got.Open || got.Running {
		t.Fatalf("10.0.0.6 coverage = %+v", got)
	}
	if got := by["10.0.0.7"]; got.Open || got.Running || got.Services != 0 {
		t.Fatalf("10.0.0.7 coverage = %+v", got)
	}
	if len(v.Coverage) == 0 || v.Coverage[0].Host != "10.0.0.7" {
		t.Fatalf("uncovered host should sort first: %+v", v.Coverage)
	}
}

// The port aggregate is an observation, not a family judgment: it must group
// the service facts the ledger holds and nothing more (D54).
func TestPortsGroupHostsByPort(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, title := range []string{"10.0.0.5:8080", "10.0.0.9:8080", "10.0.0.5:22", "http://10.0.0.7:8080/login"} {
		if _, err := st.AddFact(model.Fact{Kind: "service", Title: title, ClaimForm: model.ClaimFormObservation}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.AddFact(model.Fact{Kind: "vuln", Title: "10.0.0.5:8080 未授权"}); err != nil {
		t.Fatal(err)
	}

	ports := Build(st, 20).Ports
	var p8080, p22 *PortGroup
	for i := range ports {
		switch ports[i].Port {
		case "8080":
			p8080 = &ports[i]
		case "22":
			p22 = &ports[i]
		}
	}
	if p8080 == nil || len(p8080.Hosts) != 3 || len(p8080.Members) != 3 {
		t.Fatalf("8080 group = %+v (all %+v)", p8080, ports)
	}
	if p22 == nil || len(p22.Hosts) != 1 {
		t.Fatalf("single-host port must still be visible: %+v", ports)
	}
}

// A goal the decider may complete must arrive with its id and quantified
// target, not just a sentence (D54).
func TestGoalsOpenCarryIDAndTarget(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	g, err := st.AddGoal(model.Goal{Statement: "拿到管理员权限", QuantifiedTarget: "至少一条 verified 的 vault fact"})
	if err != nil {
		t.Fatal(err)
	}
	open := Build(st, 20).Goals.Open
	if len(open) != 1 || open[0].ID != g.ID || open[0].Quantified != "至少一条 verified 的 vault fact" {
		t.Fatalf("goals open = %+v", open)
	}
}

// The commander must see which model tier each direction is on without opening
// the run API: a running direction reports the binding frozen on its run, and a
// direction that has not started reports the profile it asked for (its tier is
// not in the ledger until dispatch freezes it).
func TestItemsCarryProfileAndTier(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	running, err := st.CreateIntent(model.Intent{Title: "有同伴的攻坚", Description: "d", Profile: "strong-1"})
	if err != nil {
		t.Fatal(err)
	}
	run, err := st.AddRun(model.Run{IntentID: running.ID, Node: "local", ResolvedProfile: "strong-1", Tier: "strong"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateIntent(running.ID, func(i *model.Intent) {
		i.Status = model.StatusRunning
		i.RunID = run.ID
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateIntent(model.Intent{Title: "还没派", Description: "d", Profile: "cheap-1"}); err != nil {
		t.Fatal(err)
	}

	v := Build(st, 20)
	if len(v.Running) != 1 || v.Running[0].Profile != "strong-1" || v.Running[0].Tier != "strong" {
		t.Fatalf("running item = %+v", v.Running)
	}
	if len(v.Open) != 1 || v.Open[0].Profile != "cheap-1" || v.Open[0].Tier != "" {
		t.Fatalf("queued item = %+v", v.Open)
	}
}

// A running intent carries a live pulse; nothing else does. Without it the
// decider cannot tell a thinking run from a dead one (D57).
func TestBuildAttachesRunPulse(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	in, err := st.CreateIntent(model.Intent{Title: "查 8080", Description: "d"})
	if err != nil {
		t.Fatal(err)
	}
	run, err := st.AddRun(model.Run{IntentID: in.ID, Node: "local"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateIntent(in.ID, func(i *model.Intent) {
		i.Status = model.StatusRunning
		i.RunID = run.ID
	}); err != nil {
		t.Fatal(err)
	}
	st.NoteEvent(run.ID, time.Now().Add(-7*time.Minute), "", "", "")
	if _, err := st.UpdateRun(run.ID, func(r *model.Run) {
		// A long bash command: the start event is the last thing heard, and the
		// tool is still open. The pulse must say so next to the idle seconds.
		r.OpenToolCalls = map[string]bool{"call-1": true}
	}); err != nil {
		t.Fatal(err)
	}

	v := Build(st, 20)
	if len(v.Running) != 1 || v.Running[0].Pulse == nil {
		t.Fatalf("running = %+v", v.Running)
	}
	if p := v.Running[0].Pulse; p.Run != run.ID || p.IdleSeconds < 6*60 || !v.HasIdleRun(5*time.Minute) {
		t.Fatalf("pulse = %+v", p)
	} else if p.OpenTools != 1 {
		t.Fatalf("pulse open tools = %d, want 1", p.OpenTools)
	}
}

// A run's pulse carries the last meaningful event, so a round can tell
// "exploiting" from "stuck in a retry loop" without opening the journal. Usage
// and delta events are liveness, not content: they must not overwrite the
// glance.
func TestPulseCarriesLastMeaningfulEvent(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	in, err := st.CreateIntent(model.Intent{Title: "查 8080", Description: "d"})
	if err != nil {
		t.Fatal(err)
	}
	run, err := st.AddRun(model.Run{IntentID: in.ID, Node: "local"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateIntent(in.ID, func(i *model.Intent) {
		i.Status = model.StatusRunning
		i.RunID = run.ID
	}); err != nil {
		t.Fatal(err)
	}

	long := strings.Repeat("nmap -sV ", 60)
	st.NoteEvent(run.ID, time.Now(), "tool_call", "bash", long)
	st.NoteEvent(run.ID, time.Now(), "usage", "", `{"tokens":123}`)

	v := Build(st, 20)
	if len(v.Running) != 1 || v.Running[0].Pulse == nil {
		t.Fatalf("running = %+v", v.Running)
	}
	p := v.Running[0].Pulse
	if p.LastKind != "tool_call" || p.LastTool != "bash" {
		t.Fatalf("glance = %q/%q, want tool_call/bash", p.LastKind, p.LastTool)
	}
	if n := len([]rune(p.LastText)); n > 161 {
		t.Fatalf("last_text = %d runes, want clipped", n)
	}
	if p.Events != 2 {
		t.Fatalf("events = %d, want 2 (usage still counts)", p.Events)
	}
}

// A parent held on a live child has to read as that. The run row carried the
// child session's state from its own events, but the pulse left it out: the
// board showed last_tool=inbox_wait and open_tools=1 and nothing about what the
// wait was for, so the commander read it as waiting for peers and told the
// executor to stop waiting and wrap up while its subagent was still running
// (r_ubdgfto, 2026-12-11).
func TestPulseCarriesSubagentSessionActivity(t *testing.T) {
	newRunning := func(t *testing.T) (*store.Store, model.Run) {
		t.Helper()
		st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
		if err != nil {
			t.Fatal(err)
		}
		in, err := st.CreateIntent(model.Intent{Title: "解 challenge 7", Description: "d"})
		if err != nil {
			t.Fatal(err)
		}
		run, err := st.AddRun(model.Run{IntentID: in.ID, Node: "local"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.UpdateIntent(in.ID, func(i *model.Intent) {
			i.Status = model.StatusRunning
			i.RunID = run.ID
		}); err != nil {
			t.Fatal(err)
		}
		return st, run
	}

	st, run := newRunning(t)
	st.NoteHarnessEvent(run.ID, time.Now(), "tool_call", "inbox_wait", "", "call-1")
	if _, err := st.UpdateRun(run.ID, func(r *model.Run) {
		r.SessionActivity = executor.SessionActivityActive
	}); err != nil {
		t.Fatal(err)
	}
	v := Build(st, 20)
	if len(v.Running) != 1 || v.Running[0].Pulse == nil {
		t.Fatalf("running = %+v", v.Running)
	}
	p := v.Running[0].Pulse
	if p.LastTool != "inbox_wait" || p.OpenTools != 1 {
		t.Fatalf("glance = %q with %d open tools, want inbox_wait with 1", p.LastTool, p.OpenTools)
	}
	if p.SessionActivity != executor.SessionActivityActive {
		t.Fatalf("session_activity = %q, want %q next to the open wait", p.SessionActivity, executor.SessionActivityActive)
	}
	// The commander's round reads the prompt copy as JSON; the state has to
	// survive that projection under its field name.
	body, err := json.Marshal(ForPrompt(v).Running[0].Pulse)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `"session_activity":"active"`) {
		t.Fatalf("prompt pulse lost the child state: %s", body)
	}

	// A run that never delegated says nothing: the field stays absent instead
	// of claiming a state about sessions that do not exist.
	bare, bareRun := newRunning(t)
	bare.NoteHarnessEvent(bareRun.ID, time.Now(), "tool_call", "bash", "", "call-2")
	pv := ForPrompt(Build(bare, 20))
	if pv.Running[0].Pulse.SessionActivity != "" {
		t.Fatalf("a run without children reports %q", pv.Running[0].Pulse.SessionActivity)
	}
	body, err = json.Marshal(pv.Running[0].Pulse)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), "session_activity") {
		t.Fatalf("a run without children carries a session state: %s", body)
	}
}

// A review record changes what a report should say, so it must move the report
// digest even though no count of facts changed (D27/D52).
func TestContentDigestSeesReviewRecords(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	ev, err := st.AddEvidence(model.Evidence{IntentID: "in_1", URI: "in_1/proof.txt", Name: "proof.txt"})
	if err != nil {
		t.Fatal(err)
	}
	f, err := st.AddFact(model.Fact{IntentID: "in_1", Kind: "vuln", Title: "待复核", EvidenceIDs: []string{ev.ID}})
	if err != nil {
		t.Fatal(err)
	}
	before := ContentDigest(Build(st, 20))
	if _, err := st.ReviewFact(model.Review{FactID: f.ID, Verdict: "pass", Notes: "复现成功"}); err != nil {
		t.Fatal(err)
	}
	if got := ContentDigest(Build(st, 20)); got == before {
		t.Fatal("a review did not change the report digest: a stale candidate can pass as current")
	}
}

// A fact that cited something the ledger cannot open must not look like a fact
// with no citation at all: the decider's next move differs (D44).
func TestBuildSeparatesRefsFromEvidence(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddFact(model.Fact{Kind: "vuln", Title: "有文件", EvidenceIDs: []string{"e_1"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddFact(model.Fact{Kind: "vuln", Title: "只有出处", Refs: []model.Ref{
		{Scheme: model.RefURL, Locator: "https://target/admin"},
	}}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddFact(model.Fact{Kind: "note", Title: "什么都没有"}); err != nil {
		t.Fatal(err)
	}

	// A mixed fact is in both existing aggregates and cannot be shown as only a reference.
	if _, err := st.AddFact(model.Fact{Kind: "note", Title: "原件和引用", EvidenceIDs: []string{"e_1"}, Refs: []model.Ref{
		{Scheme: model.RefURL, Locator: "https://example.invalid/reference"},
	}}); err != nil {
		t.Fatal(err)
	}
	v := Build(st, 20)
	if v.Facts.Total != 4 || v.Facts.WithEvidence != 2 || v.Facts.WithRefs != 2 || v.Facts.WithRefsOnly != 1 {
		t.Fatalf("stats = %+v", v.Facts)
	}
	byTitle := map[string]Item{}
	for _, it := range recentAll(v) {
		byTitle[it.Title] = it
	}
	if got := byTitle["只有出处"]; got.Evidence != 0 || got.Refs != 1 {
		t.Fatalf("cited fact = %+v", got)
	}
	if got := byTitle["有文件"]; got.Evidence != 1 || got.Refs != 0 {
		t.Fatalf("backed fact = %+v", got)
	}
	if got := byTitle["什么都没有"]; got.Evidence != 0 || got.Refs != 0 {
		t.Fatalf("bare fact = %+v", got)
	}
}

// The board fact row states the declared claim form the same way the task
// book and the report snapshot do: one assertion shape across all entries.
func TestFactItemCarriesClaimForm(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddFact(model.Fact{
		Kind: "vuln", Title: "泛化结论",
		ClaimForm: model.ClaimFormGeneralization,
	}); err != nil {
		t.Fatal(err)
	}

	v := Build(st, 20)
	if len(recentAll(v)) != 1 {
		t.Fatalf("recent facts = %+v, want the declared row", recentAll(v))
	}
	raw, err := json.Marshal(recentAll(v)[0])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"claim_form":"`+model.ClaimFormGeneralization+`"`) {
		t.Fatalf("fact item JSON lost the claim_form key: %s", raw)
	}
}

// Playbooks are knowledge, not findings: the board must not count them as facts
// or let their presence change the fact digest (D70).
func TestBoardCountsPlaybooksSeparately(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddFact(model.Fact{Kind: "vuln", Title: "一个结论"}); err != nil {
		t.Fatal(err)
	}
	// The board counts the derived label, not the writer's declaration: a
	// confirmed row is confirmed only while its sources are active (not
	// withdrawn) and carry evidence. Without a qualified source it counts as a
	// candidate, exactly like the playbook list shows it. The evidence row is
	// real: production only ever cites ids that ingest created, and the read
	// side requires the source to have original evidence.
	proof, err := st.AddEvidence(model.Evidence{URI: "in_1/proof.txt", Name: "proof.txt"})
	if err != nil {
		t.Fatal(err)
	}
	src, err := st.AddFact(model.Fact{Kind: "vuln", Title: "打法来源", EvidenceIDs: []string{proof.ID}})
	if err != nil {
		t.Fatal(err)
	}
	unbacked, err := st.AddFact(model.Fact{Kind: "vuln", Title: "来源无证据"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.UpsertPlaybook(model.Playbook{Title: "确认的打法", When: "x", Origin: model.PlaybookFromExecutor, Status: model.PlaybookConfirmed, FromFactIDs: []string{src.ID}}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.UpsertPlaybook(model.Playbook{Title: "候选", When: "y", Origin: model.PlaybookFromCommander, Status: model.PlaybookCandidate}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.UpsertPlaybook(model.Playbook{Title: "来源无证据的打法", When: "y2", Origin: model.PlaybookFromExecutor, Status: model.PlaybookConfirmed, FromFactIDs: []string{unbacked.ID}}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.UpsertPlaybook(model.Playbook{Title: "退役", When: "z", Origin: model.PlaybookFromExecutor, Status: model.PlaybookRetired}); err != nil {
		t.Fatal(err)
	}

	v := Build(st, 20)
	if v.Facts.Total != 3 {
		t.Fatalf("facts.total = %d, want 3", v.Facts.Total)
	}
	if v.Playbooks.Total != 4 || v.Playbooks.Confirmed != 1 || v.Playbooks.Candidates != 2 || v.Playbooks.Retired != 1 {
		t.Fatalf("playbook stats = %+v", v.Playbooks)
	}
	before := ContentDigest(v)
	if _, _, err := st.UpsertPlaybook(model.Playbook{Title: "又一条候选", When: "w", Origin: model.PlaybookFromCommander, Status: model.PlaybookCandidate, FromFactIDs: []string{"f_1"}}); err != nil {
		t.Fatal(err)
	}
	if after := ContentDigest(Build(st, 20)); after != before {
		t.Fatalf("a playbook changed the report digest: %s → %s", before, after)
	}
}

// A withdrawn fact is audit material, not work: it drops out of the fact
// counts and the recent list, and a direction that still cites it as a
// premise is blocked with its own reason.
func TestWithdrawnFactsLeaveTheWorkBoard(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	keep, _ := st.AddFact(model.Fact{IntentID: "in_1", Kind: "note", Title: "保留的观察"})
	probe, _ := st.AddFact(model.Fact{IntentID: "in_1", Kind: "note", Title: "9006 测试B1"})
	if _, err := st.WithdrawFact(probe.ID, "operator", "", "写入探针，不承载结论"); err != nil {
		t.Fatal(err)
	}
	blocked, _ := st.CreateIntent(model.Intent{Title: "还引用着撤回的前提", FromFactIDs: []string{probe.ID}})

	b := Build(st, 20)
	if b.Facts.Total != 1 {
		t.Fatalf("board facts = %d, want only the kept row", b.Facts.Total)
	}
	// The withdrawn row is audit material: it leaves the work counts and the
	// recent list, but the board still reports how many rows were withdrawn so
	// the decider can see the usable fact base shrink.
	if b.Facts.Withdrawn != 1 {
		t.Fatalf("board withdrawn count = %d, want 1", b.Facts.Withdrawn)
	}
	for _, item := range recentAll(b) {
		if item.ID == probe.ID {
			t.Fatalf("withdrawn fact still listed: %+v", item)
		}
	}
	for _, item := range b.Frontier {
		if item.ID != blocked.ID {
			continue
		}
		// Ready only says the direction itself can start; the withdrawn mount is
		// an annotation, not a start refusal.
		if len(item.Blocked) != 1 || !strings.Contains(item.Blocked[0], "已撤回") {
			t.Fatalf("blocked reason = %v, want 已撤回", item.Blocked)
		}
	}
	if keep.ID == "" {
		t.Fatal("fixture")
	}
}

// The board has to show motion, shared-memory growth and acceptance at the same
// time. Before this, a single "progress" reading could not distinguish a run
// that retried a dead end from one that produced acceptance evidence, which is
// what let the b-02 dry hours look productive. The boundary: a ledger with no
// counted decision round omits the reading (nil) instead of claiming zeros.
func TestBoardShowsThreeProgressCounters(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	if v := Build(st, 20); v.Progress != nil {
		t.Fatalf("board without a counted round reported progress: %+v", v.Progress)
	}
	in, err := st.CreateIntent(model.Intent{Title: "在跑的方向"})
	if err != nil {
		t.Fatal(err)
	}
	_, run, err := st.StartIntentRun(in.ID, "local", "", model.Run{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateRun(run.ID, func(r *model.Run) { r.Events = 4 }); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddFact(model.Fact{
		Kind: "note", Title: "FTP 匿名被拒", EntityRef: "host:10.0.0.5",
		Tags: []string{model.TagAttempt, model.ResultDenied},
	}); err != nil {
		t.Fatal(err)
	}
	done, err := st.CreateIntent(model.Intent{Title: "已验收的方向"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateIntent(done.ID, func(i *model.Intent) { i.Status = model.StatusDone }); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ObserveDecisionRound(6); err != nil {
		t.Fatal(err)
	}
	v := Build(st, 20)
	if v.Progress == nil {
		t.Fatal("board did not publish the counted round's progress")
	}
	if v.Progress.Activity != 4 || v.Progress.Knowledge != 1 || v.Progress.Acceptance != 1 {
		t.Fatalf("progress = %+v, want activity 4, knowledge 1, acceptance 1", *v.Progress)
	}
	if v.Progress.At == nil {
		t.Fatal("progress reading has no ledger time")
	}
}

// recentAll is the test view of the two split lists. The board itself keeps
// findings and notes apart; a test that only checks "is this row visible"
// reads both.
func recentAll(v View) []Item {
	out := append([]Item{}, v.RecentFindings...)
	return append(out, v.RecentNotes...)
}

// Findings and notes are separate lists: hundreds of notes used to push the
// findings out of the top 20 the prompt shows. The session projection keeps a
// finding's clipped summary and a note's title plus result polarity only.
func TestRecentFindingsAndNotesAreSplit(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	note, err := st.AddFact(model.Fact{Kind: "note", Title: "线索甲", Summary: "不应进入决策上下文的正文",
		Tags: []string{"result:denied", "product:x"}})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if _, err := st.AddFact(model.Fact{Kind: "vuln", Title: "发现" + string(rune('A'+i)),
			Summary: strings.Repeat("细", PromptSummaryRunes+50)}); err != nil {
			t.Fatal(err)
		}
	}
	v := ForSession(Build(st, 2))
	if len(v.RecentFindings) != 2 {
		t.Fatalf("findings = %d, want the limit 2", len(v.RecentFindings))
	}
	if len(v.RecentNotes) != 1 || v.RecentNotes[0].ID != note.ID {
		t.Fatalf("notes = %+v, want the one note", v.RecentNotes)
	}
	if strings.Contains(v.RecentNotes[0].Summary, "不应进入") {
		t.Fatalf("note body leaked into the session board: %q", v.RecentNotes[0].Summary)
	}
	if len(v.RecentNotes[0].Tags) != 1 || v.RecentNotes[0].Tags[0] != "result:denied" {
		t.Fatalf("note tags = %v, want only result:denied", v.RecentNotes[0].Tags)
	}
	if n := len([]rune(v.RecentFindings[0].Summary)); n > PromptSummaryRunes+1 {
		t.Fatalf("finding summary = %d runes, want clipped", n)
	}
	if v.Facts.Total != 4 || v.Facts.Notes != 1 {
		t.Fatalf("fact counts changed: %+v", v.Facts)
	}
}

// A running row is status, not the assignment: no summary, and the newest fact
// recorded under it when there is one.
func TestRunningRowsNameTheLatestFactAndDropTheSummary(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	in, err := st.CreateIntent(model.Intent{Title: "在跑的意图", Description: "很长的说明"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateIntent(in.ID, func(i *model.Intent) { i.Status = model.StatusRunning }); err != nil {
		t.Fatal(err)
	}
	v := Build(st, 20)
	if len(v.Running) != 1 || v.Running[0].Summary != "" {
		t.Fatalf("running row = %+v, want no summary", v.Running)
	}
	if v.Running[0].LatestFactID != "" {
		t.Fatalf("running row invented latest_fact_id %q", v.Running[0].LatestFactID)
	}
	first, err := st.AddFact(model.Fact{IntentID: in.ID, Kind: "vuln", Title: "第一条"})
	if err != nil {
		t.Fatal(err)
	}
	last, err := st.AddFact(model.Fact{IntentID: in.ID, Kind: "vuln", Title: "第二条"})
	if err != nil {
		t.Fatal(err)
	}
	_ = first
	v = Build(st, 20)
	if v.Running[0].LatestFactID != last.ID {
		t.Fatalf("latest_fact_id = %q, want %q", v.Running[0].LatestFactID, last.ID)
	}
	if _, err := st.WithdrawFact(last.ID, "author", "r_x", "撤回"); err != nil {
		t.Fatal(err)
	}
	v = Build(st, 20)
	if v.Running[0].LatestFactID != first.ID {
		t.Fatalf("withdrawn fact still latest: %q", v.Running[0].LatestFactID)
	}
}
