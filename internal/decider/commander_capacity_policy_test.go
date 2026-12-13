package decider

// The round states the platform's live concurrency reading and the capacity
// contract; it does not convert that reading into a quota. Two sentences were
// removed for that reason: the correction line ended with「可以起的就立即 run，
// 不停到下一轮」(an automatic next step the model never judged), and the
// capacity line ended with「不得自行设更低上限」(read as "use the whole
// allowance"). What stays is the source of the change, the open questions, and
// the real numbers — free, at the cap, or uncapped.

import (
	"strings"
	"testing"

	"github.com/kksty/saker/internal/board"
)

// Three real readings: idle capacity, the cap reached, and no cap. All three
// describe the platform, none asks for a dispatch count and none closes the
// round with a disposition.
func TestCommanderRoundWithAnyCapacityLeavesDispatchToTheModel(t *testing.T) {
	for _, tc := range []struct {
		name     string
		capacity *Capacity
		want     string
	}{
		{"idle", &Capacity{Running: 1, Limit: 3}, "并发：上限 3，在跑 1，空闲 2。"},
		{"at-the-cap", &Capacity{Running: 3, Limit: 3}, "并发：上限 3，在跑 3，空闲 0。"},
		{"uncapped", &Capacity{Running: 2, Limit: 0}, "并发：上限不限，在跑 2。"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := CommanderRoundPrompt(board.View{}, "笔记", "", ContextStatus{}, RoundContext{Capacity: tc.capacity})
			if !strings.Contains(p, tc.want) {
				t.Fatalf("prompt lacks the live reading %q:\n%s", tc.want, p)
			}
			// A reading is not an instruction: the free count must not be turned
			// into "fill it", and a full project must not be turned into a
			// disposition the model has to justify.
			for _, banned := range []string{
				"不得自行设更低上限",
				"立即 run",
				"立即派",
				"立即派发",
				"不停到下一轮",
				"用满",
				"凑数",
				"派满",
				"填满空闲",
			} {
				if strings.Contains(p, banned) {
					t.Fatalf("capacity reading (%s) carries a quota instruction %q:\n%s", tc.name, banned, p)
				}
			}
			if !strings.Contains(p, "没有需要做的决定时，本轮可以不做动作") {
				t.Fatalf("prompt lost the no-action outcome:\n%s", p)
			}
		})
	}
}

// The three data situations the review named — a withdrawn premise, a
// title-only change, and a turn that is still waiting — must reach the round as
// material and open questions. Nothing in the round may close them with a
// disposition the model did not judge.
func TestCommanderRoundDoesNotPreWriteADisposition(t *testing.T) {
	rounds := []struct {
		name string
		note string
		ctx  ContextStatus
		rc   RoundContext
	}{
		{
			name: "withdrawn premise",
			note: "## 已撤回前提\nF 的 v2 已被撤回；本轮不能把 F 当已完成依据。",
			rc:   RoundContext{Resume: true},
		},
		{
			name: "title-only change",
			note: "## 记录变化\nF 只改了标题，断言版本未变。",
			rc:   RoundContext{Resume: true, NoteChanged: true},
		},
		{
			name: "still waiting",
			note: "## 等待\n外部动作结果尚未回来，仍在等待。",
			rc:   RoundContext{Resume: true},
		},
	}
	for _, tc := range rounds {
		t.Run(tc.name, func(t *testing.T) {
			p := CommanderRoundPrompt(board.View{}, tc.note, "", tc.ctx, tc.rc)
			if !strings.Contains(p, "哪些仍待核") || !strings.Contains(p, "对照当前断言与登记版本") {
				t.Fatalf("round lost the change source / open-question wording:\n%s", p)
			}
			for _, banned := range []string{
				"立即 run",
				"不停到下一轮",
				"不得自行设更低上限",
				"必须重派",
				"必须继续",
				"直接停放",
			} {
				if strings.Contains(p, banned) {
					t.Fatalf("round pre-writes a disposition (%q):\n%s", banned, p)
				}
			}
		})
	}
}

// A corrected premise must be visible as a change and a pending question, not as
// an ordered next step. The check is on the identity text because that is what
// every round carries, including after compaction and handoff.
func TestCommanderIdentityKeepsTheChangeAndTheOpenQuestion(t *testing.T) {
	id := commanderIdentityBase
	for _, want := range []string{
		"挂载的事实被更正后，重读相关的 pending 意图",
		"对照当前断言与登记版本",
		"哪些仍待核",
	} {
		if !strings.Contains(id, want) {
			t.Fatalf("commander identity lost %q", want)
		}
	}
	for _, banned := range []string{
		"立即 run",
		"不停到下一轮",
		"不得自行设更低上限",
	} {
		if strings.Contains(id, banned) {
			t.Fatalf("commander identity still orders the next step / the quota (%q)", banned)
		}
	}
	// The correction rule is about reading the ledger, not about writing a
	// disposition: no conclusion is pre-written for the model.
	for _, banned := range []string{"必须重派", "必须继续", "直接停放"} {
		if strings.Contains(id, banned) {
			t.Fatalf("commander identity pre-writes a disposition (%q)", banned)
		}
	}
}
