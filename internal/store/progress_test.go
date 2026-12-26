package store

import (
	"path/filepath"
	"testing"

	"github.com/kksty/saker/internal/model"
)

func openProgressStore(t *testing.T, path string) *Store {
	t.Helper()
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func TestObserveDecisionRoundEscalatesOncePerDryEpisode(t *testing.T) {
	st := openProgressStore(t, filepath.Join(t.TempDir(), "ledger.json"))
	defer st.Close()

	for i := 1; i <= 3; i++ {
		obs, err := st.ObserveDecisionRound(3)
		if err != nil {
			t.Fatal(err)
		}
		if obs.Rounds != i {
			t.Fatalf("round %d: count = %d, want %d", i, obs.Rounds, i)
		}
		if want := i == 3; obs.Escalate != want {
			t.Fatalf("round %d: escalate = %v, want %v", i, obs.Escalate, want)
		}
	}
	next, err := st.ObserveDecisionRound(3)
	if err != nil {
		t.Fatal(err)
	}
	if next.Rounds != 4 || next.Escalate {
		t.Fatalf("round after the alert = %+v, want count 4 and no second alert", next)
	}
	if got := st.StallRounds(); got != 4 {
		t.Fatalf("stored count = %d, want 4", got)
	}
}

func TestProgressResetsStallCounter(t *testing.T) {
	st := openProgressStore(t, filepath.Join(t.TempDir(), "ledger.json"))
	defer st.Close()

	for i := 1; i <= 2; i++ {
		if _, err := st.ObserveDecisionRound(3); err != nil {
			t.Fatal(err)
		}
	}
	in, err := st.CreateIntent(model.Intent{Title: "已验收的意图"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateIntent(in.ID, func(i *model.Intent) { i.Status = model.StatusDone }); err != nil {
		t.Fatal(err)
	}
	obs, err := st.ObserveDecisionRound(3)
	if err != nil {
		t.Fatal(err)
	}
	if obs.Rounds != 0 || obs.Escalate || obs.ClosedIntents != 1 || obs.Acceptance != 1 {
		t.Fatalf("round with a closed direction = %+v, want count 0, acceptance 1 and no alert", obs)
	}
	for i := 1; i <= 2; i++ {
		obs, err = st.ObserveDecisionRound(3)
		if err != nil {
			t.Fatal(err)
		}
		if obs.Rounds != i || obs.Escalate {
			t.Fatalf("new episode round %d = %+v", i, obs)
		}
	}
	obs, err = st.ObserveDecisionRound(3)
	if err != nil {
		t.Fatal(err)
	}
	if obs.Rounds != 3 || !obs.Escalate {
		t.Fatalf("third dry round of the new episode = %+v, want count 3 and an alert", obs)
	}
}

func TestDeadEndNoteIsKnowledgeNotAcceptance(t *testing.T) {
	st := openProgressStore(t, filepath.Join(t.TempDir(), "ledger.json"))
	defer st.Close()
	observe := func() RoundProgress {
		t.Helper()
		got, err := st.ObserveDecisionRound(6)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	for i := 0; i < 5; i++ {
		observe()
	}
	if _, err := st.AddFact(model.Fact{
		Kind: "note", Title: "FTP 匿名登录被拒", EntityRef: "host:10.0.0.5",
		Tags: []string{model.TagAttempt, model.ResultDenied},
		Doc:  "vsftpd 2.3.4，530 Login incorrect；证据 ev_ftp_denied",
	}); err != nil {
		t.Fatal(err)
	}
	obs := observe()
	if obs.Knowledge != 1 || obs.Acceptance != 0 || obs.Rounds != 6 || !obs.Escalate {
		t.Fatalf("dead-end note counted as acceptance: %+v", obs)
	}

	e, err := st.AddEvidence(model.Evidence{URI: "fixture/result.txt", Name: "result.txt"})
	if err != nil {
		t.Fatal(err)
	}
	f, err := st.AddFact(model.Fact{Kind: "vuln", Title: "已验证的入口", EvidenceIDs: []string{e.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.ReviewFact(model.Review{FactID: f.ID, Verdict: "pass", VerifierRun: "verifier"}); err != nil {
		t.Fatal(err)
	}
	obs = observe()
	if obs.Rounds != 0 || obs.Acceptance != 1 || obs.Escalate || obs.NewProofs != 1 {
		t.Fatalf("acceptance evidence did not reset the episode: %+v", obs)
	}
}

func TestProgressCountsActivityKnowledgeAcceptance(t *testing.T) {
	st := openProgressStore(t, filepath.Join(t.TempDir(), "ledger.json"))
	defer st.Close()
	in, err := st.CreateIntent(model.Intent{Title: "在跑的方向"})
	if err != nil {
		t.Fatal(err)
	}
	in, run, err := st.StartIntentRun(in.ID, "local", "", model.Run{})
	_ = in
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateRun(run.ID, func(r *model.Run) { r.Events = 7 }); err != nil {
		t.Fatal(err)
	}
	first, err := st.ObserveDecisionRound(6)
	if err != nil {
		t.Fatal(err)
	}
	if first.Activity != 7 || first.Knowledge != 0 || first.Acceptance != 0 {
		t.Fatalf("first reading = %+v, want activity 7 only", first)
	}
	if _, err := st.UpdateRun(run.ID, func(r *model.Run) { r.Events = 10 }); err != nil {
		t.Fatal(err)
	}
	e, err := st.AddEvidence(model.Evidence{URI: "fixture/scan.txt", Name: "scan.txt"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddFact(model.Fact{Kind: "service", Title: "10.0.0.5:21", EvidenceIDs: []string{e.ID}}); err != nil {
		t.Fatal(err)
	}
	second, err := st.ObserveDecisionRound(6)
	if err != nil {
		t.Fatal(err)
	}
	if second.Activity != 3 || second.Knowledge != 2 || second.Acceptance != 0 {
		t.Fatalf("second reading = %+v, want activity 3, knowledge 2, acceptance 0", second)
	}
	done, err := st.CreateIntent(model.Intent{Title: "已完成的验收方向"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateIntent(done.ID, func(i *model.Intent) { i.Status = model.StatusDone }); err != nil {
		t.Fatal(err)
	}
	third, err := st.ObserveDecisionRound(6)
	if err != nil {
		t.Fatal(err)
	}
	if third.Acceptance != 1 || third.Rounds != 0 {
		t.Fatalf("closed direction acceptance = %+v, want acceptance 1 and a reset", third)
	}
}

func TestClosedIntentCountsAsProgress(t *testing.T) {
	st := openProgressStore(t, filepath.Join(t.TempDir(), "ledger.json"))
	defer st.Close()

	in, err := st.CreateIntent(model.Intent{Title: "待关闭的意图"})
	if err != nil {
		t.Fatal(err)
	}
	obs, err := st.ObserveDecisionRound(3)
	if err != nil {
		t.Fatal(err)
	}
	if obs.Rounds != 1 || obs.NewIntents != 1 || obs.Opened != 1 {
		t.Fatalf("new direction = %+v, want a counted dry round (opening is not progress)", obs)
	}
	if _, err := st.UpdateIntent(in.ID, func(i *model.Intent) { i.Status = model.StatusDone }); err != nil {
		t.Fatal(err)
	}
	obs, err = st.ObserveDecisionRound(3)
	if err != nil {
		t.Fatal(err)
	}
	if obs.Rounds != 0 || obs.ClosedIntents != 1 || obs.Opened != 0 {
		t.Fatalf("closed direction = %+v, want progress on the close and a reset", obs)
	}
	if _, err := st.UpdateIntent(in.ID, func(i *model.Intent) { i.Description = "结果已归档" }); err != nil {
		t.Fatal(err)
	}
	obs, err = st.ObserveDecisionRound(3)
	if err != nil {
		t.Fatal(err)
	}
	if obs.Rounds != 1 || obs.Escalate {
		t.Fatalf("edit of a settled direction counted as progress: %+v", obs)
	}
}

func TestNewDirectionIsNotProgress(t *testing.T) {
	st := openProgressStore(t, filepath.Join(t.TempDir(), "ledger.json"))
	defer st.Close()

	for i := 1; i <= 3; i++ {
		if _, err := st.CreateIntent(model.Intent{Title: "拆出来的意图"}); err != nil {
			t.Fatal(err)
		}
		obs, err := st.ObserveDecisionRound(3)
		if err != nil {
			t.Fatal(err)
		}
		if obs.Rounds != i || obs.Opened != i || obs.NewFacts != 0 {
			t.Fatalf("round %d with only a new direction = %+v", i, obs)
		}
		if want := i == 3; obs.Escalate != want {
			t.Fatalf("round %d escalate = %v, want %v", i, obs.Escalate, want)
		}
	}
	if _, err := st.CreateIntent(model.Intent{Title: "再拆一条"}); err != nil {
		t.Fatal(err)
	}
	obs, err := st.ObserveDecisionRound(3)
	if err != nil {
		t.Fatal(err)
	}
	if obs.Rounds != 4 || obs.Opened != 4 || obs.Escalate {
		t.Fatalf("round after the alert = %+v, want count 4, four directions, no repeat", obs)
	}
}

func TestStallCounterSurvivesReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger.json")
	st := openProgressStore(t, path)
	for i := 0; i < 2; i++ {
		if _, err := st.CreateIntent(model.Intent{Title: "重启前拆的意图"}); err != nil {
			t.Fatal(err)
		}
		if _, err := st.ObserveDecisionRound(3); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	reopened := openProgressStore(t, path)
	defer reopened.Close()
	if got := reopened.StallRounds(); got != 2 {
		t.Fatalf("count after reopen = %d, want 2", got)
	}
	if _, err := reopened.CreateIntent(model.Intent{Title: "重启后拆的意图"}); err != nil {
		t.Fatal(err)
	}
	obs, err := reopened.ObserveDecisionRound(3)
	if err != nil {
		t.Fatal(err)
	}
	if obs.Rounds != 3 || obs.Opened != 3 || !obs.Escalate {
		t.Fatalf("first round after reopen = %+v, want the episode (and its direction count) to continue", obs)
	}
}

func TestStallCountsIntentTransitionsWithoutReset(t *testing.T) {
	st := openProgressStore(t, filepath.Join(t.TempDir(), "ledger.json"))
	defer st.Close()
	for i := 0; i < 5; i++ {
		if _, err := st.ObserveDecisionRound(6); err != nil {
			t.Fatal(err)
		}
	}
	for _, failed := range []bool{false, true} {
		in, err := st.CreateIntent(model.Intent{Title: "stall"})
		if err != nil {
			t.Fatal(err)
		}
		if failed {
			_, run, err := st.StartIntentRun(in.ID, "local", "", model.Run{})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := st.SettleIntentForRun(in.ID, run.ID, model.RunFailed); err != nil {
				t.Fatal(err)
			}
		} else if _, err := st.UpdateIntent(in.ID, func(in *model.Intent) {
			in.Status = model.StatusParked
		}); err != nil {
			t.Fatal(err)
		}
	}
	obs, err := st.ObserveDecisionRound(6)
	if err != nil {
		t.Fatal(err)
	}
	if obs.Rounds != 6 || !obs.Escalate || obs.Opened != 2 || obs.Parked != 1 || obs.Stopped != 1 {
		t.Fatalf("sixth round with intent changes: %+v", obs)
	}
}

func TestStallResetsOnFirstCurrentProof(t *testing.T) {
	st := openProgressStore(t, filepath.Join(t.TempDir(), "ledger.json"))
	defer st.Close()
	e, err := st.AddEvidence(model.Evidence{URI: "fixture/result.txt", Name: "result.txt"})
	if err != nil {
		t.Fatal(err)
	}
	f, err := st.AddFact(model.Fact{Kind: "artifact", Origin: model.OriginDeclared, Title: "fixture", EvidenceIDs: []string{e.ID}})
	if err != nil {
		t.Fatal(err)
	}
	observe := func() RoundProgress {
		t.Helper()
		got, err := st.ObserveDecisionRound(6)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	review := func(verifier string) {
		t.Helper()
		if _, err := st.ReviewFact(model.Review{FactID: f.ID, Verdict: "pass", VerifierRun: verifier}); err != nil {
			t.Fatal(err)
		}
	}
	rewrite := func(summary string) {
		t.Helper()
		if _, err := st.UpdateFact(f.ID, func(f *model.Fact) { f.Summary = summary }); err != nil {
			t.Fatal(err)
		}
	}
	observe()
	for i := 0; i < 4; i++ {
		observe()
	}
	review("verifier-v1")
	rewrite("v2")
	if obs := observe(); obs.NewProofs != 0 || !obs.Escalate {
		t.Fatalf("superseded proof counted: %+v", obs)
	}
	review("verifier-v2")
	if obs := observe(); obs.NewProofs != 1 || obs.Rounds != 0 || obs.Escalate {
		t.Fatalf("first current proof did not reset: %+v", obs)
	}
	for i := 0; i < 5; i++ {
		observe()
	}
	review("verifier-repeat")
	if obs := observe(); obs.NewProofs != 0 || !obs.Escalate {
		t.Fatalf("repeated proof counted: %+v", obs)
	}
}

func TestGoalReceiptCountsAcceptanceAndStampsTheRun(t *testing.T) {
	st := openProgressStore(t, filepath.Join(t.TempDir(), "ledger.json"))
	defer st.Close()
	e, err := st.AddEvidence(model.Evidence{URI: "fixture/win.txt", Name: "win.txt"})
	if err != nil {
		t.Fatal(err)
	}
	f, err := st.AddFact(model.Fact{Kind: "vuln", Title: "拿到管理员权限", EvidenceIDs: []string{e.ID}})
	if err != nil {
		t.Fatal(err)
	}
	g, err := st.AddGoal(model.Goal{Statement: "拿到管理员权限"})
	if err != nil {
		t.Fatal(err)
	}
	in, err := st.CreateIntent(model.Intent{Title: "收口"})
	if err != nil {
		t.Fatal(err)
	}
	_, run, err := st.StartIntentRun(in.ID, "local", "", model.Run{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.PinGoalByRun(g.ID, e.ID, "证据足以证明目标达成", []string{f.ID}, run.ID, nil); err != nil {
		t.Fatal(err)
	}
	obs, err := st.ObserveDecisionRound(6)
	if err != nil {
		t.Fatal(err)
	}
	if obs.Acceptance != 1 || obs.NewReceipts != 1 || obs.Rounds != 0 {
		t.Fatalf("goal receipt = %+v, want acceptance 1 and a reset", obs)
	}
	got, ok := st.GetRun(run.ID)
	if !ok || got.LastAcceptanceAt == nil {
		t.Fatalf("run that stamped the goal has no acceptance time: %+v", got)
	}
}

func TestGoalScopeEditWhileMetDoesNotResetTheStallCounter(t *testing.T) {
	st := openProgressStore(t, filepath.Join(t.TempDir(), "ledger.json"))
	defer st.Close()
	e, err := st.AddEvidence(model.Evidence{URI: "fixture/win.txt", Name: "win.txt"})
	if err != nil {
		t.Fatal(err)
	}
	f, err := st.AddFact(model.Fact{Kind: "vuln", Title: "拿到管理员权限", EvidenceIDs: []string{e.ID}})
	if err != nil {
		t.Fatal(err)
	}
	g, err := st.AddGoal(model.Goal{Statement: "拿到管理员权限"})
	if err != nil {
		t.Fatal(err)
	}
	in, err := st.CreateIntent(model.Intent{Title: "收口"})
	if err != nil {
		t.Fatal(err)
	}
	_, run, err := st.StartIntentRun(in.ID, "local", "", model.Run{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.PinGoalByRun(g.ID, e.ID, "证据足以证明目标达成", []string{f.ID}, run.ID, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ObserveDecisionRound(6); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if _, err := st.ObserveDecisionRound(6); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := st.SetGoalCoverageScope(g.ID, &model.GoalCoverage{Hosts: []string{"10.0.0.5"}}); err != nil {
		t.Fatal(err)
	}
	obs, err := st.ObserveDecisionRound(6)
	if err != nil {
		t.Fatal(err)
	}
	if obs.NewReceipts != 0 || obs.Acceptance != 0 || obs.Rounds != 3 {
		t.Fatalf("scope edit while met counted a new receipt: %+v", obs)
	}
}
