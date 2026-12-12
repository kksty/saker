package board

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

// The frontier used to carry only LastStop, the harness's turn outcome. An
// evaluator that judged the work unfinished therefore looked completed:
// directions with a stated next step were never revisited. The verdict now
// rides the same row, and a run without a verdict stays absent rather than
// reading as "not passed".
func TestFrontierCarriesLatestEvaluatorVerdict(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	pass, fail := true, false
	newIntentWithRun := func(title string, run model.Run) string {
		t.Helper()
		in, err := st.CreateIntent(model.Intent{Title: title})
		if err != nil {
			t.Fatal(err)
		}
		run.IntentID = in.ID
		started, err := st.AddRun(run)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.UpdateIntent(in.ID, func(i *model.Intent) { i.RunID = started.ID }); err != nil {
			t.Fatal(err)
		}
		return in.ID
	}
	approved := newIntentWithRun("approved", model.Run{
		EvalPass: &pass, EvalReason: "验收标准已满足", EvalRounds: 2,
	})
	rejected := newIntentWithRun("rejected", model.Run{
		EvalPass: &fail, EvalReason: "还有可推进的方向：从已登录会话继续读配置", EvalRounds: 1,
	})
	unjudged := newIntentWithRun("unjudged", model.Run{StopReason: "completed", EvalRounds: 4})

	byID := map[string]FrontierItem{}
	for _, fi := range Build(st, 20).Frontier {
		byID[fi.ID] = fi
	}
	if fi := byID[approved]; fi.EvalPass == nil || !*fi.EvalPass || fi.EvalReason != "验收标准已满足" || fi.EvalRounds != 2 {
		t.Fatalf("approved frontier = %+v", fi)
	}
	if fi := byID[rejected]; fi.EvalPass == nil || *fi.EvalPass || !strings.Contains(fi.EvalReason, "可推进") || fi.EvalRounds != 1 {
		t.Fatalf("rejected frontier = %+v", fi)
	}
	if fi := byID[unjudged]; fi.EvalPass != nil || fi.EvalReason != "" || fi.EvalRounds != 0 {
		t.Fatalf("unjudged frontier claims a verdict: %+v", fi)
	}
}

// The round prompt carries a clipped reason; the API view keeps it whole. The
// new fields are run bookkeeping, not report material, so they must not move
// the content digest.
func TestFrontierEvalReasonIsClippedOnlyInThePromptView(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	in, err := st.CreateIntent(model.Intent{Title: "long reason"})
	if err != nil {
		t.Fatal(err)
	}
	fail := false
	long := strings.Repeat("可继续推进的线索。", 40)
	run, err := st.AddRun(model.Run{IntentID: in.ID, EvalPass: &fail, EvalReason: long, EvalRounds: 3})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateIntent(in.ID, func(i *model.Intent) { i.RunID = run.ID }); err != nil {
		t.Fatal(err)
	}

	v := Build(st, 20)
	if got := v.Frontier[0].EvalReason; got != long {
		t.Fatalf("Build clipped the interface view: %q", got)
	}
	pv := ForPrompt(v)
	if got := []rune(pv.Frontier[0].EvalReason); len(got) != PromptSummaryRunes+1 || got[len(got)-1] != '…' {
		t.Fatalf("prompt reason has %d runes, want %d plus an ellipsis", len(got), PromptSummaryRunes)
	}

	// The digest is built from intents, facts, evidence and goals. The verdict
	// is a run field, so a frontend that starts showing it must not make old
	// reports look stale.
	without := v
	without.Frontier = append([]FrontierItem(nil), v.Frontier...)
	without.Frontier[0].EvalReason = ""
	without.Frontier[0].EvalRounds = 0
	without.Frontier[0].EvalPass = nil
	if ContentDigest(v) != ContentDigest(without) {
		t.Fatalf("evaluator verdict changed the content digest: %s vs %s", ContentDigest(v), ContentDigest(without))
	}
}
