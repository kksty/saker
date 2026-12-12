package api

import (
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/board"
	"github.com/kksty/saker/internal/contract"
	"github.com/kksty/saker/internal/decider"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/skills"
)

func TestCollaborationSectionKeepsPeersAndHandoff(t *testing.T) {
	s, p := newBindingServer(t)
	self, err := p.Store.CreateIntent(model.Intent{Title: "父意图"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.CreateIntent(model.Intent{Title: "另一意图"}); err != nil {
		t.Fatal(err)
	}
	done, err := p.Store.CreateIntent(model.Intent{Title: "已完成意图"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.UpdateIntent(done.ID, func(i *model.Intent) { i.Status = model.StatusDone }); err != nil {
		t.Fatal(err)
	}

	section := s.collaborationSection(self)
	for _, want := range []string{"## 自主协作", "申请接班", "另一意图", "pt_in_",
		"harness skill `collaborate`", ".saker/skills/collaborate/SKILL.md", ".saker/identity.json"} {
		if !strings.Contains(section, want) {
			t.Fatalf("collaboration section missing %q:\n%s", want, section)
		}
	}
	// Collaboration is an affordance, not a workflow the model has to perform:
	// a solo run is told to just do its assignment. Two situations are not
	// optional (operator, 2026-12-11) — intents that are related split the
	// work between themselves before they act, and a message that is read
	// gets a prompt reply once the step in hand is done. Not "answer at once":
	// that wording had the executor drop an operation in flight to answer, so
	// the reply now waits for that step and is still not left to the end of the
	// run. What the reply says is the reader's own judgement.
	for _, want := range []string{
		"独跑、用不到同伴时按本轮指派直接做",
		"与其他意图相关联时",
		"分工与合作是必须的",
		"消息尽快回",
		"做完手头当下这一步就回，不为回话打断正在进行的操作，也不压到收工",
		"回什么由你判断",
		"鼓励多沟通",
		"同一个前提可以同时挂多条意图并行",
		"各自登记并同时起跑",
		"并发以 /run 的 409 和 board 的并发读数为准",
	} {
		if !strings.Contains(section, want) {
			t.Fatalf("collaboration section missing %q:\n%s", want, section)
		}
	}
	// The blanket「协作是可选的」is gone: it could be read as permission to
	// ignore the peers sharing the machine and the messages they sent.
	for _, gone := range []string{"协作是可选的", "先回再继续手头的活"} {
		if strings.Contains(section, gone) {
			t.Fatalf("collaboration section still carries the retired wording %q:\n%s", gone, section)
		}
	}
	// A project skill's Location is a host path; `cyber://skills/` only mounts
	// the runtime docs. Advertising that URI sent the model to an unopenable
	// virtual path.
	if strings.Contains(section, "cyber://") {
		t.Fatalf("collaboration section advertises an unmounted skill URI:\n%s", section)
	}
	// Collaboration is described by what a model may do, never by a role
	// ladder: the prompt must not resurrect 将军/士兵 or a fixed hierarchy.
	for _, forbidden := range []string{"将军", "士兵", "协调者"} {
		if strings.Contains(section, forbidden) {
			t.Fatalf("collaboration section reintroduced a role name %q:\n%s", forbidden, section)
		}
	}
	if strings.Contains(section, "已完成意图") {
		t.Fatalf("finished direction listed as a contactable peer:\n%s", section)
	}
	if strings.Contains(section, "broken") {
		t.Fatalf("unrunnable profile listed as available:\n%s", section)
	}
	for _, deny := range []string{"curl", "POST ", "/spawn", "/children"} {
		if strings.Contains(section, deny) {
			t.Fatalf("retired operation or command found in collaboration section (%q):\n%s", deny, section)
		}
	}
}

func TestCollaborationSectionSoloStillCarriesTheInventory(t *testing.T) {
	s, p := newBindingServer(t)
	self, err := p.Store.CreateIntent(model.Intent{Title: "独跑"})
	if err != nil {
		t.Fatal(err)
	}
	got := s.collaborationSection(self)
	for _, want := range []string{
		"## 自主协作（不必经过指挥官）",
		"- 可用动作：",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("solo section is missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "- 同伴：") {
		t.Fatalf("solo section lists a peer line with no peers:\n%s", got)
	}
}

// The peer line carries what that peer registered, newest first, keeps the
// review label, and drops retracted rows. Before this, deciding whether to ask a
// peer meant peeking at its run events (process) instead of reading the ledger
// (conclusions); a withdrawn title would also have outlived its retraction in
// every other direction's brief.
func TestCollaborationSectionCarriesPeerRecentFacts(t *testing.T) {
	s, p := newBindingServer(t)
	self, err := p.Store.CreateIntent(model.Intent{Title: "自己"})
	if err != nil {
		t.Fatal(err)
	}
	peer, err := p.Store.CreateIntent(model.Intent{Title: "有产出"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.CreateIntent(model.Intent{Title: "空手"}); err != nil {
		t.Fatal(err)
	}
	done, err := p.Store.CreateIntent(model.Intent{Title: "已完成"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.UpdateIntent(done.ID, func(i *model.Intent) { i.Status = model.StatusDone }); err != nil {
		t.Fatal(err)
	}

	base := time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	for i, title := range []string{"旧结论", "较新结论", "最新结论"} {
		f := model.Fact{IntentID: peer.ID, Kind: "host", Title: title, CreatedAt: base.Add(time.Duration(i) * time.Minute)}
		if _, err := p.Store.AddFact(f); err != nil {
			t.Fatal(err)
		}
	}
	retracted, err := p.Store.AddFact(model.Fact{IntentID: peer.ID, Kind: "host", Title: "已撤回结论", CreatedAt: base.Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.WithdrawFact(retracted.ID, "executor", "", "写入探针，撤回"); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.AddFact(model.Fact{IntentID: done.ID, Kind: "host", Title: "收工结论"}); err != nil {
		t.Fatal(err)
	}

	got := s.collaborationSection(self)
	for _, want := range []string{
		"有产出（pt_in_", "：最近事实「最新结论」、「较新结论」",
		"空手（pt_in_", "：还没有登记事实",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("section missing %q:\n%s", want, got)
		}
	}
	for _, unwanted := range []string{"旧结论", "已撤回结论", "收工结论"} {
		if strings.Contains(got, unwanted) {
			t.Fatalf("section leaked %q:\n%s", unwanted, got)
		}
	}
}

// The sentence that a shared premise is not a lock has to read the same
// wherever a model may meet it: the executor brief, the commander round and the
// two skills. It used to live only in the brief and the collaborate skill — the
// commander round lost it with the per-machine counting rules — and each copy
// was a literal of its own. All four places are held to one literal here, and
// the two prompts render one constant (contract.SharedPremiseParallel), so
// none of them can drift from the others again. A commander that met the
// mounting rule without it read `from_fact_ids` as the price of admission and
// stopped registering when nothing ahead could be mounted.
//
// Boundary: this pins the sentence, not its neighbours — each place still words
// its own surroundings, and the executor brief's copy is a bullet of the
// collaboration section while the others run it into a paragraph.
func TestSharedPremiseSentenceIsTheSameInBriefRoundAndSkills(t *testing.T) {
	const want = "同一个前提可以同时挂多条意图并行：一条事实挂了几条意图、同一台机器上有几个互不依赖的结果，都可以各自登记并同时起跑；已有意图在跑不妨碍再登记再起跑，并发以 /run 的 409 和 board 的并发读数为准。"
	s, p := newBindingServer(t)
	self, err := p.Store.CreateIntent(model.Intent{Title: "自己"})
	if err != nil {
		t.Fatal(err)
	}
	collaborate, err := skills.Body(skills.Collaborate)
	if err != nil {
		t.Fatal(err)
	}
	commander, err := skills.Body(skills.Commander)
	if err != nil {
		t.Fatal(err)
	}
	places := []struct{ name, text string }{
		{"executor brief", s.collaborationSection(self)},
		{"commander round", decider.CommanderRoundPrompt(board.View{}, "", "", decider.ContextStatus{}, decider.RoundContext{})},
		{"collaborate skill", collaborate},
		{"commander skill", commander},
	}
	for _, place := range places {
		if !strings.Contains(place.text, want) {
			t.Errorf("the %s does not carry the shared-premise sentence verbatim", place.name)
		}
	}
	if contract.SharedPremiseParallel != want {
		t.Fatalf("contract.SharedPremiseParallel = %q, want the sentence every place is held to", contract.SharedPremiseParallel)
	}
}
