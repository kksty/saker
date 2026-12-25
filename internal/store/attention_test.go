package store

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
)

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

func TestParkedAttentionCarriesTheReason(t *testing.T) {
	s := open(t)
	in, err := s.CreateIntent(model.Intent{Title: "EyouCMS WAF 编码层绕过"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateIntent(in.ID, func(i *model.Intent) {
		i.Status = model.StatusParked
		i.ParkReason = "测定完成：全阴性，不再重开"
	}); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, r := range s.CommanderAttention().Reasons {
		if r.IntentID == in.ID && r.Code == "unowned_result" {
			found = strings.Contains(r.Detail, "不是待办") && strings.Contains(r.Detail, "不再重开")
			if !found {
				t.Fatalf("parked attention detail = %q", r.Detail)
			}
		}
	}
	if !found {
		t.Fatalf("no parked attention for %s: %+v", in.ID, s.CommanderAttention().Reasons)
	}
}

func TestParkedPremiseReadyAfterRedeclaration(t *testing.T) {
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
	in, err = s.UpdateIntent(in.ID, func(i *model.Intent) {
		i.Status = model.StatusParked
		i.ParkedPremiseFactIDs = []string{f.ID}
		i.ParkedPremiseClaims = map[string]uint64{f.ID: f.ClaimVersion}
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AdvanceCommanderAttention(s.CommanderAttention().Through); err != nil {
		t.Fatal(err)
	}

	found := false
	for _, r := range s.CommanderAttention().Reasons {
		if r.Code == "parked_premise_ready" && r.IntentID == in.ID {
			found = true
		}
	}
	if found {
		t.Fatal("a still-withdrawn blocker raised parked_premise_ready")
	}

	corrected, err := s.UpdateFact(f.ID, func(x *model.Fact) { x.Summary = "重新观察到的断言" })
	if err != nil {
		t.Fatal(err)
	}
	if corrected.Withdrawn() || corrected.Unusable() || corrected.ClaimVersion != f.ClaimVersion+1 || corrected.DeclarationID != f.DeclarationID {
		t.Fatalf("re-declared fact = %+v", corrected)
	}
	found = false
	for _, r := range s.CommanderAttention().Reasons {
		if r.Code == "parked_premise_ready" && r.IntentID == in.ID {
			found = true
		}
	}
	if !found {
		t.Fatalf("parked premise readiness was not raised after the redeclaration: %+v", s.CommanderAttention().Reasons)
	}
}

func TestFailedPendingRaisesUnownedResult(t *testing.T) {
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
	found := false
	for _, r := range batch.Reasons {
		if r.IntentID == in.ID && strings.Contains(r.Detail, "运行失败") && strings.Contains(r.Detail, "拨号失败") {
			found = true
		}
	}
	if !found {
		t.Fatalf("failed pending direction produced no global reason: %+v", batch)
	}

	in2, err := s.CreateIntent(model.Intent{Title: "看门狗停下的方向"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateIntent(in2.ID, func(i *model.Intent) {
		i.StoppedBy, i.StoppedReason = model.StopActorWatchdog, "守卫取消"
	}); err != nil {
		t.Fatal(err)
	}
	in3, err := s.CreateIntent(model.Intent{Title: "操作员停下的方向"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateIntent(in3.ID, func(i *model.Intent) {
		i.StoppedBy, i.StoppedReason = model.StopActorOperator, "操作员停测"
	}); err != nil {
		t.Fatal(err)
	}

	batch = s.CommanderAttention()
	hasFailure, hasWatchdog := false, false
	for _, r := range batch.Reasons {
		if r.IntentID == in3.ID {
			t.Fatalf("operator-stopped pending raised a global reason: %+v", r)
		}
		if r.IntentID == in2.ID && r.Code == "unowned_result" && strings.Contains(r.Detail, "守卫") {
			hasWatchdog = true
		}
		if r.IntentID == in.ID {
			hasFailure = true
		}
	}
	if !hasFailure {
		t.Fatalf("the failed-pending reason disappeared: %+v", batch)
	}
	if !hasWatchdog {
		t.Fatalf("watchdog-stopped pending raised no global reason: %+v", batch)
	}
}

func nowPointer() *time.Time {
	t := time.Now()
	return &t
}
