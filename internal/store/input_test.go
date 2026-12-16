package store

import (
	"errors"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
)

func gapsText(gaps []string) string { return strings.Join(gaps, "；") }

func TestDispatchInputAndRecordedVersionsUseSameObservation(t *testing.T) {
	s := open(t)
	e, _ := s.AddEvidence(model.Evidence{URI: "proof.txt", Digest: testDigest})
	f, _ := s.AddFact(model.Fact{Kind: "vuln", Title: "premise", Summary: "first", EvidenceIDs: []string{e.ID}})
	if _, err := s.ReviewFact(model.Review{FactID: f.ID, Verdict: "pass", VerifierRun: "run-1"}); err != nil {
		t.Fatal(err)
	}
	in, _ := s.CreateIntent(model.Intent{Title: "task", FromFactIDs: []string{f.ID}})
	_, run, _ := s.StartIntentRun(in.ID, "local", "", model.Run{})
	db, gaps, err := s.PrepareRunInput(run.ID, in)
	if err != nil {
		t.Fatal(err)
	}
	if len(gaps) != 0 {
		t.Fatalf("a verified, digested premise produced gaps: %v", gaps)
	}
	_, version, _ := s.FactVersion(f.ID)
	saved, _ := s.GetRun(run.ID)
	if saved.PremiseVersions[f.ID] != version || db.Facts[0].Summary != "first" {
		t.Fatal("input and provenance differ")
	}
	_, _ = s.UpdateFact(f.ID, func(f *model.Fact) { f.Summary = "second" })
	if db.Facts[0].Summary != "first" {
		t.Fatal("frozen input changed")
	}
	// A mounted fact that has since been withdrawn is frozen the same way:
	// mounting records the basis, it does not judge it. A repeat preparation must
	// not replace that freeze: the correction and withdrawal are later
	// observations, not a rewrite of what this run read.
	if _, err := s.WithdrawFact(f.ID, "operator", "", "撤回该观察"); err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.PrepareRunInput(run.ID, in); !errors.Is(err, ErrRunInputFrozen) {
		t.Fatalf("repeat preparation = %v, want ErrRunInputFrozen", err)
	}
	if saved, _ = s.GetRun(run.ID); saved.PremiseVersions[f.ID] != version || saved.PremiseClaimVersions[f.ID] != 1 {
		t.Fatalf("frozen input changed after later observations: %+v", saved)
	}
}

// Repeating PrepareRunInput with the same state is idempotent: it returns the
// same frozen versions without a second rewrite. Only a changed proposed freeze
// is refused (the correction case above).
func TestPrepareRunInputRepeatIsIdempotentWhenUnchanged(t *testing.T) {
	s := open(t)
	e, _ := s.AddEvidence(model.Evidence{URI: "proof.txt", Digest: testDigest})
	f, _ := s.AddFact(model.Fact{Kind: "vuln", Title: "premise", Summary: "first", EvidenceIDs: []string{e.ID}})
	in, _ := s.CreateIntent(model.Intent{Title: "task", FromFactIDs: []string{f.ID}})
	_, run, _ := s.StartIntentRun(in.ID, "local", "", model.Run{})
	first, _, err := s.PrepareRunInput(run.ID, in)
	if err != nil {
		t.Fatal(err)
	}
	before, _ := s.GetRun(run.ID)
	second, _, err := s.PrepareRunInput(run.ID, in)
	if err != nil {
		t.Fatalf("unchanged repeat preparation = %v, want idempotent success", err)
	}
	after, _ := s.GetRun(run.ID)
	if !sameVersionSet(before.PremiseVersions, after.PremiseVersions) ||
		!sameVersionSet(before.PremiseClaimVersions, after.PremiseClaimVersions) ||
		!sameVersionSet(before.ContextFactVersions, after.ContextFactVersions) {
		t.Fatalf("idempotent repeat changed frozen versions: before=%+v after=%+v", before, after)
	}
	if first.Facts[0].ID != second.Facts[0].ID || first.Facts[0].Summary != "first" || second.Facts[0].Summary != "first" {
		t.Fatalf("idempotent repeat changed the frozen snapshot: %+v / %+v", first.Facts[0], second.Facts[0])
	}
}

// A context-only input is frozen too: a later correction to a referenced fact
// must not rewrite the run's context_fact_versions on a repeat preparation.
func TestPrepareRunInputRepeatRefusesChangedContextVersion(t *testing.T) {
	s := open(t)
	ref, _ := s.AddFact(model.Fact{Title: "参考", Summary: "before"})
	in, _ := s.CreateIntent(model.Intent{Title: "task", ContextFactIDs: []string{ref.ID}})
	_, run, _ := s.StartIntentRun(in.ID, "local", "", model.Run{})
	if _, _, err := s.PrepareRunInput(run.ID, in); err != nil {
		t.Fatal(err)
	}
	before, _ := s.GetRun(run.ID)
	if before.ContextFactVersions[ref.ID] == 0 {
		t.Fatalf("context version not frozen: %+v", before.ContextFactVersions)
	}
	if _, err := s.UpdateFact(ref.ID, func(cur *model.Fact) { cur.Summary = "after" }); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.PrepareRunInput(run.ID, in); !errors.Is(err, ErrRunInputFrozen) {
		t.Fatalf("repeat context preparation = %v, want ErrRunInputFrozen", err)
	}
	after, _ := s.GetRun(run.ID)
	if after.ContextFactVersions[ref.ID] != before.ContextFactVersions[ref.ID] {
		t.Fatalf("frozen context version changed: before=%+v after=%+v", before.ContextFactVersions, after.ContextFactVersions)
	}
}

func TestDispatchPreparationRefusesAnIntentOwnedByAnotherRun(t *testing.T) {
	s := open(t)
	in, _ := s.CreateIntent(model.Intent{Title: "task"})
	_, run, _ := s.StartIntentRun(in.ID, "local", "", model.Run{})
	_, _ = s.UpdateIntent(in.ID, func(in *model.Intent) { in.RunID = "replacement" })
	if _, _, err := s.PrepareRunInput(run.ID, in); err == nil {
		t.Fatal("superseded run prepared an input")
	}
}

func TestPreparationAllowsUnreviewedReplacementClaim(t *testing.T) {
	s := open(t)
	e, err := s.AddEvidence(model.Evidence{URI: "proof.txt"})
	if err != nil {
		t.Fatal(err)
	}
	f, err := s.AddFact(model.Fact{Kind: "vuln", Title: "premise", Summary: "first", EvidenceIDs: []string{e.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReviewFact(model.Review{FactID: f.ID, Verdict: "pass", VerifierRun: "run-1"}); err != nil {
		t.Fatal(err)
	}
	in, _ := s.CreateIntent(model.Intent{Title: "task", FromFactIDs: []string{f.ID}})
	_, run, _ := s.StartIntentRun(in.ID, "local", "", model.Run{})
	if _, err := s.UpdateFact(f.ID, func(f *model.Fact) { f.Summary = "unreviewed replacement" }); err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.PrepareRunInput(run.ID, in); err != nil {
		t.Fatalf("an unreviewed replacement was refused: %v", err)
	}
}

func TestGoalReceiptPinsClaimsAndRejectsRefutedSupport(t *testing.T) {
	s := open(t)
	e, _ := s.AddEvidence(model.Evidence{URI: "proof.txt", Digest: testDigest})
	f := verifiedSupport(t, s, e.ID, "support")
	g, _ := s.AddGoal(model.Goal{Statement: "goal"})
	pinned, err := s.PinGoal(g.ID, e.ID, "observed evidence satisfies the goal", []string{f.ID})
	if err != nil {
		t.Fatal(err)
	}
	if pinned.FromClaimVersions[f.ID] != f.ClaimVersion {
		t.Fatal("claim receipt missing")
	}
	pinned.FromClaimVersions[f.ID] = 999
	if s.Goals()[0].FromClaimVersions[f.ID] != f.ClaimVersion {
		t.Fatal("returned receipt aliases store")
	}
	if _, err = s.ReopenGoal(g.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.WithdrawFact(f.ID, "operator", "", "撤回该观察"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.PinGoal(g.ID, e.ID, "refuted support", []string{f.ID}); err == nil {
		t.Fatal("withdrawn support accepted")
	}
}

// The freeze judges nothing but existence: an unreviewed reviewable fact and a
// withdrawn one both mount without a state gap, and a note mounts too.
func TestPrepareRunInputFreezesActiveWithdrawnAndNoteFacts(t *testing.T) {
	s := open(t)
	e, _ := s.AddEvidence(model.Evidence{URI: "proof.txt", Digest: testDigest})
	f, _ := s.AddFact(model.Fact{Kind: "vuln", Title: "premise", Summary: "first", EvidenceIDs: []string{e.ID}})
	in, _ := s.CreateIntent(model.Intent{Title: "task", FromFactIDs: []string{f.ID}})
	_, run, _ := s.StartIntentRun(in.ID, "local", "", model.Run{})
	_, gaps, err := s.PrepareRunInput(run.ID, in)
	if err != nil {
		t.Fatalf("dispatch refused an unreviewed premise: %v", err)
	}
	if strings.Contains(gapsText(gaps), "未核验") {
		t.Fatalf("unreviewed premise should not produce an unverified gap: %v", gaps)
	}
	if _, err := s.WithdrawFact(f.ID, "operator", "", "撤回该观察"); err != nil {
		t.Fatal(err)
	}
	in2, _ := s.CreateIntent(model.Intent{Title: "task2", FromFactIDs: []string{f.ID}})
	_, run2, _ := s.StartIntentRun(in2.ID, "local", "", model.Run{})
	if _, _, err = s.PrepareRunInput(run2.ID, in2); err != nil {
		t.Fatalf("a withdrawn premise stopped the dispatch: %v", err)
	}
	note, _ := s.AddFact(model.Fact{Kind: "note", Title: "memo", Summary: "y"})
	in3, _ := s.CreateIntent(model.Intent{Title: "b", FromFactIDs: []string{note.ID}})
	_, run3, _ := s.StartIntentRun(in3.ID, "local", "", model.Run{})
	if _, gaps, err := s.PrepareRunInput(run3.ID, in3); err != nil || len(gaps) != 0 {
		t.Fatalf("a note fact should mount with no gaps: err=%v gaps=%v", err, gaps)
	}
}

// A registered original that is not in the ledger is recorded as a gap; the
// dispatch still runs. An empty evidence list (nothing ever registered) produces
// no gap at all, because there is nothing to be missing.
func TestPrepareRunInputRecordsPremiseWithBrokenOriginal(t *testing.T) {
	s := open(t)
	f, _ := s.AddFact(model.Fact{Kind: "vuln", Title: "ghost original", Summary: "x", EvidenceIDs: []string{"e_ghost"}})
	in, _ := s.CreateIntent(model.Intent{Title: "a", FromFactIDs: []string{f.ID}})
	_, run, _ := s.StartIntentRun(in.ID, "local", "", model.Run{})
	_, gaps, err := s.PrepareRunInput(run.ID, in)
	if err != nil {
		t.Fatalf("a missing original stopped the dispatch: %v", err)
	}
	if !strings.Contains(gapsText(gaps), "不在账本里") {
		t.Fatalf("the missing original was not recorded: %v", gaps)
	}
}

// A multi-round direction's settled first run does not make its facts final
// while that direction is running a second round: the assertion can still be
// corrected. The freeze used to refuse the premise outright, which blocked the
// real-time relay — the next round could only mount older facts. Now the
// dispatch carries forward: the assertion is frozen at its current claim
// version, the unsettled source is recorded as a gap with the re-read
// reminder, and a later correction surfaces as premise_changed.
func TestPremiseFromARunningDirectionFreezesAndRecordsAGap(t *testing.T) {
	s := open(t)
	a, _ := s.CreateIntent(model.Intent{Title: "A"})
	first, _ := s.AddRun(model.Run{IntentID: a.ID, Node: "local"})
	if _, err := s.UpdateRun(first.ID, func(r *model.Run) { r.Status = model.RunDone }); err != nil {
		t.Fatal(err)
	}
	f, _ := s.AddFact(model.Fact{Kind: "service", Title: "obs", Summary: "s", IntentID: a.ID, SourceRunID: first.ID})
	// A starts its second round: the run is live again, the fact is from run one.
	_, second, err := s.StartIntentRun(a.ID, "local", "", model.Run{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateRun(second.ID, func(r *model.Run) { r.Status = model.RunRunning }); err != nil {
		t.Fatal(err)
	}
	b, _ := s.CreateIntent(model.Intent{Title: "B", FromFactIDs: []string{f.ID}})
	_, runB, _ := s.StartIntentRun(b.ID, "local", "", model.Run{})
	db, gaps, err := s.PrepareRunInput(runB.ID, b)
	if err != nil {
		t.Fatalf("a premise from a running direction still refused the dispatch: %v", err)
	}
	// The reminder names the live owner and what protects the reader: the
	// frozen version and premise_changed.
	if !strings.Contains(gapsText(gaps), a.ID) || !strings.Contains(gapsText(gaps), "还没收口") ||
		!strings.Contains(gapsText(gaps), "premise_changed") {
		t.Fatalf("gap should record the unsettled source and the re-read reminder: %v", gaps)
	}
	// The freeze actually happened: the run pins the claim version the dispatch
	// was built on, which is what premise_changed is measured against.
	var frozen *model.Run
	for i := range db.Runs {
		if db.Runs[i].ID == runB.ID {
			frozen = &db.Runs[i]
			break
		}
	}
	if frozen == nil || frozen.PremiseClaimVersions[f.ID] != f.ClaimVersion {
		t.Fatalf("premise claim version not frozen: %+v", db.Runs)
	}
}

// A direction may cite what its own earlier run produced: the retry/continue
// path would otherwise refuse every downstream of its own work.
func TestPremiseAllowsOwnEarlierRunFact(t *testing.T) {
	s := open(t)
	a, _ := s.CreateIntent(model.Intent{Title: "A"})
	first, _ := s.AddRun(model.Run{IntentID: a.ID, Node: "local", Status: model.RunDone})
	f, _ := s.AddFact(model.Fact{Kind: "service", Title: "own", Summary: "s", IntentID: a.ID, SourceRunID: first.ID})
	in, _ := s.CreateIntent(model.Intent{Title: "A2", FromFactIDs: []string{f.ID}})
	// Point the citing direction at the same direction id as the fact's owner.
	if _, err := s.UpdateIntent(in.ID, func(i *model.Intent) { i.ID = a.ID }); err != nil {
		t.Fatal(err)
	}
	self, ok := s.GetIntent(a.ID)
	if !ok {
		t.Fatal("intent lost")
	}
	if owner := s.PremiseOwnerStillLive(f, self.ID); owner != "" {
		t.Fatalf("own fact treated as foreign: %s", owner)
	}
}

// A parent that waits on this direction cannot correct its own facts while it
// waits. Treating it as live would deadlock exactly the case it is waiting for:
// the child could never cite the fact its waiting parent just produced.
