package api

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/evidence"
	"github.com/kksty/saker/internal/model"
)

func TestHandoffBriefIsRebuiltFromTheFrozenPremise(t *testing.T) {
	f := newParentFixture(t)
	ex := &briefExec{}
	f.srv.Exec = ex
	t.Cleanup(func() { f.srv.CancelAll(); f.srv.WaitIdle(3 * time.Second) })

	source, err := f.p.Store.CreateIntent(model.Intent{Title: "source direction"})
	if err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(f.p.CaseDir, "in_other", "proof.txt")
	if err := os.MkdirAll(filepath.Dir(src), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src, []byte("handoff proof"), 0o644); err != nil {
		t.Fatal(err)
	}
	preserved, err := evidence.Preserve(f.p.CaseDir, src)
	if err != nil {
		t.Fatal(err)
	}
	ev, err := f.p.Store.AddEvidence(model.Evidence{
		IntentID: source.ID, URI: preserved.URI, Digest: preserved.Digest,
		Size: preserved.Size, Name: "proof.txt",
	})
	if err != nil {
		t.Fatal(err)
	}
	premise, err := f.p.Store.AddFact(model.Fact{
		IntentID: source.ID, Kind: "vuln", Title: "premise",
		Summary: "old premise", Origin: model.OriginDeclared, EvidenceIDs: []string{ev.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.p.Store.ReviewFact(model.Review{FactID: premise.ID, Verdict: "pass", VerifierRun: "run-old"}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if _, err := f.p.Store.UpdateRun(f.run.ID, func(r *model.Run) {
		r.Status, r.EndedAt = model.RunDone, &now
		r.BriefPath = ".saker/briefs/" + r.ID + ".md"
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.p.Store.UpdateIntent(f.ident.IntentID, func(i *model.Intent) {
		i.Status, i.RunID = model.StatusPending, ""
		i.FromFactIDs = []string{premise.ID}
		i.HandoffVersion = 1
		i.Handoff = &model.Handoff{
			FromRun: f.run.ID,
			Note:    "switch model",
			Facts:   []string{premise.ID, "f_vanished"},
			Evidence: []string{
				"in_other/proof.txt",
			},
		}
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.p.Store.UpdateFact(premise.ID, func(fact *model.Fact) {
		fact.Summary = "new premise after handoff"
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.p.Store.ReviewFact(model.Review{FactID: premise.ID, Verdict: "pass", VerifierRun: "run-new"}); err != nil {
		t.Fatal(err)
	}

	runID, err := f.srv.StartRun(f.ident.IntentID)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool { return ex.count() > 0 })
	prompt := ex.promptAt(0)
	for _, want := range []string{
		"new premise after handoff",
		"断言 v2",
		"## 交接（新执行者）",
		"f_vanished",
		"当前快照不存在",
		"../in_other/proof.txt",
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("rebuilt handoff brief missing %q:\n%s", want, prompt)
		}
	}
	if strings.Contains(prompt, "old premise") {
		t.Fatalf("brief reused the handoff-time premise text:\n%s", prompt)
	}

	run, ok := f.p.Store.GetRun(runID)
	if !ok || run.BriefPath == "" {
		t.Fatalf("handoff run did not archive its brief: %+v", run)
	}
	archived, err := os.ReadFile(filepath.Join(f.p.CaseDir, filepath.FromSlash(run.BriefPath)))
	if err != nil {
		t.Fatalf("archived handoff brief: %v", err)
	}
	if string(archived) != prompt {
		t.Fatalf("archived handoff brief is not the dispatched prompt:\nfile=%q\nprompt=%q", archived, prompt)
	}
}
