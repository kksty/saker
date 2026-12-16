package api

// A continued run on a replacement session used to render the handoff snapshot
// again with the replacement heading: the same prompt carried「本轮续跑」and
//「交接（新执行者）」side by side and presented the handoff-time wait as the
// current one. The snapshot has to stay readable as history — which run this
// session replaced, at which versions — while the current identity, source run,
// premises and open items come from this round's task book and ledger.
//
// The fixture runs the real sequence: a handoff starts the replacement session,
// the replacement settles, and only then does a continue run on the same
// direction. The assertions compare the two delivered prompts.

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func TestContinueAfterHandoffDescribesTheContinuationNotANewHandoff(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	ex := &blockingExec{}
	s := New(st, ex, dir, filepath.Join(dir, "cases"))
	s.Timeout = 0
	t.Cleanup(func() { teardownRuns(t, s) })

	in, err := st.CreateIntent(model.Intent{Title: "接班的意图", Description: "d"})
	if err != nil {
		t.Fatal(err)
	}
	src, err := st.AddRun(model.Run{IntentID: in.ID, Node: "local", Status: model.RunDone})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateRun(src.ID, func(r *model.Run) {
		r.BriefPath = ".saker/briefs/" + r.ID + ".md"
	}); err != nil {
		t.Fatal(err)
	}
	fact, err := st.AddFact(model.Fact{
		IntentID: in.ID, Kind: "host", Title: "10.0.0.9:80", Summary: "入口可达",
	})
	if err != nil {
		t.Fatal(err)
	}
	// A real unresolved external action keeps the wait not-ready, which is the
	// boundary this case concerns: the handoff must not present it as current.
	if _, err := st.UpdateIntent(in.ID, func(i *model.Intent) {
		i.Status, i.RunID, i.Attempts = model.StatusRunning, src.ID, 1
	}); err != nil {
		t.Fatal(err)
	}
	waited, _, err := st.BeginAction(in.ID, src.ID, "old-wait", "fixture action", "ref")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateIntent(in.ID, func(i *model.Intent) {
		i.Status, i.RunID, i.Attempts = model.StatusPending, src.ID, 1
		i.Wait = &model.Wait{Actions: []string{waited.ID}, Mode: model.WaitAll, RegisteredAt: time.Now()}
	}); err != nil {
		t.Fatal(err)
	}

	// 1) The handoff starts the replacement session. It is this round's handoff,
	// so the replacement block is correct here.
	_, _, replacementID, err := s.HandoffIntent(context.Background(), in.ID, "", "接班说明：入口已确认，未决：凭据来源", 0)
	if err != nil {
		t.Fatalf("handoff: %v", err)
	}
	waitFor(t, 5*time.Second, func() bool { return len(ex.requests()) == 1 })
	handoffPrompt := ex.requests()[0].Prompt
	for _, want := range []string{"## 交接（新执行者）", "接班说明：入口已确认", waited.ID} {
		if !strings.Contains(handoffPrompt, want) {
			t.Fatalf("handoff round missing %q:\n%s", want, handoffPrompt)
		}
	}
	// The fresh/reopen handoff path stores the old wait in the snapshot; it must
	// be labelled as a handoff-time condition, not as this round's current wait.
	for _, want := range []string{
		"### 交接时记录的等待条件（本轮是否仍有效看当前输入）",
		"交接时记录仍在等待：" + waited.ID,
		"交接快照：交接 v1，记录于 ",
	} {
		if !strings.Contains(handoffPrompt, want) {
			t.Fatalf("fresh handoff round does not mark the wait as a snapshot (%q):\n%s", want, handoffPrompt)
		}
	}
	if strings.Contains(handoffPrompt, "### 外部动作等待") {
		t.Fatalf("fresh handoff round presents the snapshot wait as the current wait section:\n%s", handoffPrompt)
	}

	// 2) The replacement settles; the next turn is an ordinary continue on the
	// same direction (same session marker on disk).
	if err := s.CancelRun(replacementID); err != nil {
		t.Fatalf("cancel replacement: %v", err)
	}
	waitFor(t, 5*time.Second, func() bool {
		r, ok := st.GetRun(replacementID)
		return ok && r.Status != model.RunRunning
	})
	writeSayMarker(t, filepath.Join(s.CaseRoot, in.ID))
	if _, err := st.UpdateIntent(in.ID, func(i *model.Intent) {
		// The test's own cancel is an operator-side stop; clear it so the next
		// turn is the ordinary continue this case is about.
		i.Status, i.RunID = model.StatusDone, replacementID
		i.StoppedBy, i.StoppedReason = "", ""
	}); err != nil {
		t.Fatal(err)
	}

	if _, _, err := s.continueIntentRun(in.ID, "补完未决的凭据核对"); err != nil {
		t.Fatalf("continue after handoff: %v", err)
	}
	waitFor(t, 5*time.Second, func() bool { return len(ex.requests()) == 2 })
	prompt := ex.requests()[1].Prompt
	curIntent, _ := st.GetIntent(in.ID)
	curRun, _ := st.GetRun(curIntent.RunID)
	if curRun.ID == "" {
		t.Fatalf("continued run row missing for %s", curIntent.RunID)
	}

	if !strings.HasPrefix(prompt, continuationBriefHeader) || !strings.Contains(prompt, "## 本轮续跑") {
		t.Fatalf("continuation prompt does not identify itself as a continued turn:\n%s", prompt)
	}
	if strings.Contains(prompt, "## 交接（新执行者）") {
		t.Fatalf("continuation still claims to be a new handoff:\n%s", prompt)
	}
	for _, want := range []string{
		"## 上一轮接班记录（历史，不是本轮交接）",
		"最近一次接班记录：交接 v1",
		"来源运行 " + src.ID,
		"同一意图的续跑，不是新的交接",
		fmt.Sprintf("本轮是第 %d 代", curRun.Generation),
		fact.ID,
		"交接时记录 v",
		"未决：凭据来源",
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("continuation lost its history/source attribution %q:\n%s", want, prompt)
		}
	}
	// The old wait is history, not the current condition: it may only appear
	// under the historical heading with an explicit disclaimer.
	if !strings.Contains(prompt, "### 接班时的等待条件（历史，不代表本轮仍在等待）") ||
		!strings.Contains(prompt, "接班时仍在等待："+waited.ID) ||
		!strings.Contains(prompt, "以上是接班时的条件；本轮是否仍在等待、等待什么，以本轮输入与账本的当前记录为准。") {
		t.Fatalf("continuation does not mark the handoff-time wait as history:\n%s", prompt)
	}
	if strings.Contains(prompt, "### 外部动作等待") {
		t.Fatalf("continuation presents the handoff-time wait as the current wait section:\n%s", prompt)
	}
}
