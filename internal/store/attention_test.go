package store

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
)

// A review record is not a fact change: appending a pass must not buy the
// commander a round. Before 4.1 a pass rewrote the fact row and woke attention;
// the ledger now keeps reviews append-only, so "the premise was reviewed" is
// visible in the record list and nowhere else. Readiness of a parked direction's
// premise is the readiness surface's answer, not an attention reason.
func TestReviewRecordDoesNotRaiseParkedPremiseAttention(t *testing.T) {
	s := open(t)
	e, err := s.AddEvidence(model.Evidence{
		IntentID: "in_1", Name: "proof.txt", URI: "in_1/raw/proof.txt",
		Digest: strings.Repeat("b", 64), Size: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	f, err := s.AddFact(model.Fact{
		IntentID: "in_1", Kind: "host", Title: "premise host",
		ClaimVersion: 1, EvidenceIDs: []string{e.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	in, err := s.CreateIntent(model.Intent{Title: "parked direction", FromFactIDs: []string{f.ID}})
	if err != nil {
		t.Fatal(err)
	}
	in, err = s.UpdateIntent(in.ID, func(i *model.Intent) {
		i.Status = model.StatusParked
		i.ParkedPremiseFactIDs = []string{f.ID}
		i.ParkedPremiseClaims = map[string]uint64{f.ID: 1}
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AdvanceCommanderAttention(s.CommanderAttention().Through); err != nil {
		t.Fatal(err)
	}

	if _, err := s.ReviewFact(model.Review{FactID: f.ID, Verdict: "pass", VerifierRun: "r_verify"}); err != nil {
		t.Fatal(err)
	}
	for _, r := range s.CommanderAttention().Reasons {
		if r.Code == "parked_premise_ready" && r.IntentID == in.ID {
			t.Fatalf("a review record woke the commander: %+v", r)
		}
	}
	// The record is readable, and the row was not rewritten by it.
	if reviews := s.Reviews(f.ID); len(reviews) != 1 || reviews[0].Verdict != "pass" {
		t.Fatalf("review record not kept: %+v", reviews)
	}
	if got, _ := s.FactByID(f.ID); got.ClaimVersion != f.ClaimVersion || got.Withdrawn() {
		t.Fatalf("review record changed the fact: %+v", got)
	}
}

func TestAttentionCheckpointSurvivesRestartAndDoesNotConsumeNewEvents(t *testing.T) {
	s := open(t)
	g1, _ := s.AddGoal(model.Goal{Statement: "first"})
	batch := s.CommanderAttention()
	g2, _ := s.AddGoal(model.Goal{Statement: "later"})
	if err := s.AdvanceCommanderAttention(batch.Through); err != nil {
		t.Fatal(err)
	}
	path := s.Path()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	a := reopened.CommanderAttention()
	if len(a.Reasons) != 1 || a.Reasons[0].ID != g2.ID || a.Reasons[0].ID == g1.ID {
		t.Fatalf("restart lost or replayed consumed event: %+v", a)
	}
}

func TestDiscoveryWithAnExplicitConsumerStaysLocal(t *testing.T) {
	s := open(t)
	f, _ := s.AddFact(model.Fact{Title: "shared"})
	in, _ := s.CreateIntent(model.Intent{Title: "consumer", FromFactIDs: []string{f.ID}})
	_, _ = s.UpdateIntent(in.ID, func(i *model.Intent) { i.Status = model.StatusRunning })
	if err := s.AdvanceCommanderAttention(s.CommanderAttention().Through); err != nil {
		t.Fatal(err)
	}
	_, _ = s.UpdateFact(f.ID, func(f *model.Fact) { f.Summary = "changed observation" })
	if a := s.CommanderAttention(); len(a.Reasons) != 0 {
		t.Fatalf("explicitly owned fact bought a global round: %+v", a)
	}
}

// A fact recorded by a finished direction has no live consumer, but it is still
// a local record: it belongs to the directions that read it and to the board.
// Before this change an unconsumed discovery was a global reason, so every
// post-run fact bought a commander round.
func TestDiscoveryWithoutAConsumerStaysLocal(t *testing.T) {
	s := open(t)
	in, err := s.CreateIntent(model.Intent{Title: "已结束的意图"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateIntent(in.ID, func(i *model.Intent) { i.Status = model.StatusDone }); err != nil {
		t.Fatal(err)
	}
	if err := s.AdvanceCommanderAttention(s.CommanderAttention().Through); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddFact(model.Fact{IntentID: in.ID, Kind: "host", Title: "收尾观察"}); err != nil {
		t.Fatal(err)
	}
	for _, r := range s.CommanderAttention().Reasons {
		if r.Code == "unowned_discovery" || r.IntentID == in.ID {
			t.Fatalf("a finished direction's fact woke the commander: %+v", r)
		}
	}
}

func TestSuccessfulCommanderGoalCreationDoesNotWakeItself(t *testing.T) {
	s := open(t)
	run, _ := s.AddRun(model.Run{Purpose: "commander"})
	_, _ = s.AddGoal(model.Goal{Statement: "created by this round", CreatedByRun: run.ID})
	_, _ = s.UpdateRun(run.ID, func(r *model.Run) { r.Status = model.RunDone })
	if a := s.CommanderAttention(); len(a.Reasons) != 0 {
		t.Fatalf("commander woke on its own successful goal creation: %+v", a)
	}
	failed, _ := s.AddRun(model.Run{Purpose: "commander"})
	_, _ = s.AddGoal(model.Goal{Statement: "partially created before API failure", CreatedByRun: failed.ID})
	_, _ = s.UpdateRun(failed.ID, func(r *model.Run) { r.Status = model.RunFailed })
	if a := s.CommanderAttention(); len(a.Reasons) == 0 {
		t.Fatal("partial failed planning was silently consumed")
	}
}

func TestAttentionCheckpointFailureDoesNotConsumeEvents(t *testing.T) {
	s := open(t)
	_, _ = s.AddGoal(model.Goal{Statement: "pending"})
	a := s.CommanderAttention()
	if _, err := s.sqlite.db.Exec("CREATE TRIGGER fail_attention BEFORE UPDATE ON meta BEGIN SELECT RAISE(ABORT,'fixture checkpoint failure'); END"); err != nil {
		t.Fatal(err)
	}
	if err := s.AdvanceCommanderAttention(a.Through); err == nil {
		t.Fatal("checkpoint failure was swallowed")
	}
	if got := s.CommanderAttention(); got.DeliveredThrough != 0 || len(got.Reasons) == 0 {
		t.Fatal("failed checkpoint lost demand")
	}
}

func TestNativeSchedulingReplayIsFencedPerObserverAcrossRestart(t *testing.T) {
	s := open(t)
	if err := s.NoteCommanderNativeMailAt("a1", "host-a", 10); err != nil {
		t.Fatal(err)
	}
	if err := s.NoteCommanderNativeMailAt("b1", "host-b", 5); err != nil {
		t.Fatal(err)
	}
	if err := s.CompleteCommanderAttention(s.CommanderAttention()); err != nil {
		t.Fatal(err)
	}
	path := s.Path()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	// The observer crashed before saving its receipt, after another host's
	// mail was already consumed. Neither replay may create a new model round.
	for _, seq := range []int64{10, 9} {
		if err := s.NoteCommanderNativeMailAt("a1", "host-a", seq); err != nil {
			t.Fatal(err)
		}
	}
	if a := s.CommanderAttention(); len(a.Reasons) != 0 {
		t.Fatalf("consumed native mail replayed: %+v", a)
	}
	if err := s.NoteCommanderNativeMailAt("a2", "host-a", 11); err != nil {
		t.Fatal(err)
	}
	if a := s.CommanderAttention(); len(a.Reasons) != 1 {
		t.Fatalf("new native mail was lost: %+v", a)
	}
}

func TestNativeSchedulingCommitFailureDoesNotAdvanceObserver(t *testing.T) {
	s := open(t)
	defer s.Close()
	if _, err := s.sqlite.db.Exec("CREATE TRIGGER fail_native BEFORE UPDATE ON meta BEGIN SELECT RAISE(ABORT,'fixture native failure'); END"); err != nil {
		t.Fatal(err)
	}
	if err := s.NoteCommanderNativeMailAt("a1", "host-a", 1); err == nil {
		t.Fatal("failed scheduling transaction reported success")
	}
	if _, err := s.sqlite.db.Exec("DROP TRIGGER fail_native"); err != nil {
		t.Fatal(err)
	}
	if err := s.NoteCommanderNativeMailAt("a1", "host-a", 1); err != nil {
		t.Fatal(err)
	}
	if a := s.CommanderAttention(); len(a.Reasons) != 1 {
		t.Fatalf("failed transaction consumed notification: %+v", a)
	}
}

func TestNativeSchedulingSurvivesRestartWithoutCopyingMail(t *testing.T) {
	path := filepath.Join(t.TempDir(), "store.json")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.NoteCommanderNativeMail("native-1"); err != nil {
		t.Fatal(err)
	}
	first := s.CommanderAttention()
	if err = s.NoteCommanderNativeMail("native-1"); err != nil {
		t.Fatal(err)
	}
	if s.CommanderAttention().NativeThrough != first.NativeThrough {
		t.Fatal("duplicate native signal advanced")
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got := s.CommanderAttention(); len(got.Reasons) != 1 || got.Reasons[0].Code != "native_request" {
		t.Fatal("restart lost native demand")
	}
	if err = s.NoteCommanderNativeMail("native-2"); err != nil {
		t.Fatal(err)
	}
	if err = s.CompleteCommanderAttention(first); err != nil {
		t.Fatal(err)
	}
	if got := s.CommanderAttention(); len(got.Reasons) != 1 || got.Reasons[0].ID != "native-2" {
		t.Fatal("old round consumed new native mail")
	}
	if err = s.CompleteCommanderAttention(s.CommanderAttention()); err != nil {
		t.Fatal(err)
	}
	if got := s.CommanderAttention(); len(got.Reasons) != 0 {
		t.Fatal("native signal not completed")
	}
	if len(s.Messages(0)) != 0 || len(s.ListFacts("", 0)) != 0 {
		t.Fatal("native signal copied mailbox contents")
	}
}

// Intent transitions are local: settling, parking or failing a direction is the
// executors' business, and its settled row is visible on the board. It must not
// wake a global round. Only "queued work with nobody running" is global, and a
// parked or settled row is not queued work.
func TestIntentLifecycleChangesStayLocal(t *testing.T) {
	s := open(t)
	parked, err := s.CreateIntent(model.Intent{Title: "EyouCMS WAF 编码层绕过"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateIntent(parked.ID, func(i *model.Intent) {
		i.Status = model.StatusParked
		i.ParkReason = "测定完成：全阴性，不再重开"
	}); err != nil {
		t.Fatal(err)
	}
	done, err := s.CreateIntent(model.Intent{Title: "已经做完的意图"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateIntent(done.ID, func(i *model.Intent) { i.Status = model.StatusDone }); err != nil {
		t.Fatal(err)
	}
	if err := s.AdvanceCommanderAttention(s.CommanderAttention().Through); err != nil {
		t.Fatal(err)
	}
	for _, r := range s.CommanderAttention().Reasons {
		if r.IntentID == parked.ID || r.IntentID == done.ID {
			t.Fatalf("a parked/settled direction woke the commander: %+v", r)
		}
	}
}

// A parked direction whose blocked premise was re-declared by its author — a new
// unverified assertion replacing the withdrawn one — is readiness information.
// Before this change the fact write raised parked_premise_ready, so a correction
// any peer produced bought a global round. The readiness endpoint and the board
// answer it now; attention stays local.
func TestParkedPremiseCorrectionDoesNotWake(t *testing.T) {
	s := open(t)
	f, err := s.AddFact(model.Fact{
		IntentID: "in_1", Kind: "host", Title: "premise host", DeclarationID: "output",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.WithdrawFact(f.ID, "author", "r_1", "判断不成立"); err != nil {
		t.Fatal(err)
	}
	in, err := s.CreateIntent(model.Intent{Title: "parked direction", FromFactIDs: []string{f.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateIntent(in.ID, func(i *model.Intent) {
		i.Status = model.StatusParked
		i.ParkedPremiseFactIDs = []string{f.ID}
		i.ParkedPremiseClaims = map[string]uint64{f.ID: f.ClaimVersion}
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.AdvanceCommanderAttention(s.CommanderAttention().Through); err != nil {
		t.Fatal(err)
	}
	corrected, err := s.UpdateFact(f.ID, func(x *model.Fact) { x.Summary = "重新观察到的断言" })
	if err != nil {
		t.Fatal(err)
	}
	if corrected.Withdrawn() || corrected.Unusable() || corrected.ClaimVersion != f.ClaimVersion+1 {
		t.Fatalf("re-declared fact = %+v", corrected)
	}
	for _, r := range s.CommanderAttention().Reasons {
		if r.IntentID == in.ID {
			t.Fatalf("a corrected premise woke the commander: %+v", r)
		}
	}
}

// A pending direction whose last run failed has no holder: its run is over and
// the row waits for the next dispatch. It is queued work. When nothing is
// running or waiting, one project_idle_open_work reason names the count and the
// recorded failure; a direction an actor stopped is a decision, not queued work.
func TestQueuedWorkIdleNamesTheQueueAndFailures(t *testing.T) {
	s := open(t)
	in, err := s.CreateIntent(model.Intent{Title: "上一轮失败的方向"})
	if err != nil {
		t.Fatal(err)
	}
	_, run, err := s.StartIntentRun(in.ID, "local", "", model.Run{})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AdvanceCommanderAttention(s.CommanderAttention().Through); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateRun(run.ID, func(r *model.Run) {
		r.Status = model.RunFailed
		r.ExitReason = "拨号失败"
		r.EndedAt = nowPointer()
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SettleIntentForRun(in.ID, run.ID, model.RunFailed); err != nil {
		t.Fatal(err)
	}

	batch := s.CommanderAttention()
	var idle *AttentionReason
	for i := range batch.Reasons {
		if batch.Reasons[i].Code == "project_idle_open_work" {
			idle = &batch.Reasons[i]
		}
	}
	if idle == nil {
		t.Fatalf("a failed pending direction with nobody running raised no queue reason: %+v", batch.Reasons)
	}
	if !strings.Contains(idle.Detail, "1 条") || !strings.Contains(idle.Detail, "拨号失败") {
		t.Fatalf("queue detail = %q, want the count and the failure", idle.Detail)
	}

	// A second queued direction changes the count; a stopped one does not count.
	second, err := s.CreateIntent(model.Intent{Title: "还在排队的下一步"})
	if err != nil {
		t.Fatal(err)
	}
	if got := queueDetail(s.CommanderAttention()); !strings.Contains(got, "2 条") {
		t.Fatalf("queue detail after a second pending = %q", got)
	}
	if _, err := s.UpdateIntent(second.ID, func(i *model.Intent) {
		i.StoppedBy, i.StoppedReason = model.StopActorWatchdog, "守卫取消"
	}); err != nil {
		t.Fatal(err)
	}
	if got := queueDetail(s.CommanderAttention()); !strings.Contains(got, "1 条") {
		t.Fatalf("a stopped pending still counted as queued work: %q", got)
	}

	// A running or waiting direction means someone is working: no queue reason.
	if _, err := s.UpdateIntent(in.ID, func(i *model.Intent) { i.Status = model.StatusRunning }); err != nil {
		t.Fatal(err)
	}
	if got := queueDetail(s.CommanderAttention()); got != "" {
		t.Fatalf("running work still raised project_idle_open_work: %q", got)
	}
	if _, err := s.UpdateIntent(in.ID, func(i *model.Intent) { i.Status = model.StatusWaiting }); err != nil {
		t.Fatal(err)
	}
	if got := queueDetail(s.CommanderAttention()); got != "" {
		t.Fatalf("waiting work still raised project_idle_open_work: %q", got)
	}
}

func queueDetail(a AttentionBatch) string {
	for _, r := range a.Reasons {
		if r.Code == "project_idle_open_work" {
			return r.Detail
		}
	}
	return ""
}

func nowPointer() *time.Time {
	t := time.Now()
	return &t
}

// B9: the last run of a project with an unmet goal and nothing queued used to
// raise no reason at all — intent transitions are local, and the queue was the
// only intent-side demand — so the commander was never called for the state its
// contract hands it. The reason must name the goal and the idle reading, ride
// the window that holds the intent change, and not repeat after it is consumed.
func TestIdleProjectWithAnOpenGoalRaisesOneReason(t *testing.T) {
	s := open(t)
	goal, err := s.AddGoal(model.Goal{Statement: "拿到初始立足点"})
	if err != nil {
		t.Fatal(err)
	}
	in, err := s.CreateIntent(model.Intent{Title: "执行者收口的一步"})
	if err != nil {
		t.Fatal(err)
	}
	_, run, err := s.StartIntentRun(in.ID, "local", "", model.Run{})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AdvanceCommanderAttention(s.CommanderAttention().Through); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateRun(run.ID, func(r *model.Run) {
		r.Status = model.RunDone
		r.EndedAt = nowPointer()
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SettleIntentForRun(in.ID, run.ID, model.RunDone); err != nil {
		t.Fatal(err)
	}

	batch := s.CommanderAttention()
	detail := projectIdleDetail(batch)
	if detail == "" {
		t.Fatalf("an idle project with an unmet goal raised no reason: %+v", batch.Reasons)
	}
	if !strings.Contains(detail, "目标未达成") || !strings.Contains(detail, goal.ID) {
		t.Fatalf("idle detail = %q, want the unmet goal %s", detail, goal.ID)
	}
	if !strings.Contains(detail, "没有 running 或 waiting") {
		t.Fatalf("idle detail = %q, want the idle reading", detail)
	}
	// The window is one ask: consumed with its cursor, the same rows are silent.
	if err := s.AdvanceCommanderAttention(batch.Through); err != nil {
		t.Fatal(err)
	}
	if again := projectIdleDetail(s.CommanderAttention()); again != "" {
		t.Fatalf("the same idle rows asked twice: %q", again)
	}
}

func projectIdleDetail(a AttentionBatch) string {
	for _, r := range a.Reasons {
		if r.Code == "project_idle_open_work" {
			return r.Detail
		}
	}
	return ""
}
