package api

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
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

	section := s.collaborationSection(self, runSkills{discoverable: []string{".saker/skills/collaborate/SKILL.md"}})
	if !strings.Contains(section, "## 自主协作") {
		t.Fatalf("collaboration section missing its heading:\n%s", section)
	}
	for _, want := range []string{"申请接班", "另一意图", "pt_in_",
		"harness skill `collaborate`", ".saker/skills/collaborate/SKILL.md", ".saker/identity.json"} {
		if !strings.Contains(section, want) {
			t.Fatalf("collaboration section missing %q:\n%s", want, section)
		}
	}
	// Collaboration is an affordance, not a workflow the model has to perform:
	// a solo run is told to just do its assignment. Related intents must split
	// the work between themselves before they act. A read message is not a debt
	// with one due form: whether and when to answer is the reader's judgement,
	// disagreement is allowed, and the reply cites the original message and the
	// evidence. The old brief demanded a prompt reply to every message with a
	// predicted completion time; that was removed (docs/05 §2).
	for _, want := range []string{
		"独跑、用不到同伴时按本轮指派直接做",
		"与其他意图相关联时",
		"分工与合作是必须的",
		"回不回、什么时候回由你判断",
		"不同意的直接说不同意和依据",
		"不按消息量或回复数考核",
		"鼓励多沟通",
	} {
		if !strings.Contains(section, want) {
			t.Fatalf("collaboration section missing %q:\n%s", want, section)
		}
	}
	// The blanket「协作是可选的」is gone: it could be read as permission to
	// ignore the peers sharing the machine and the messages they sent. The
	// per-message reply requirement and its time-estimate sample are gone too.
	for _, gone := range []string{"协作是可选的", "先回再继续手头的活", "消息尽快回", "收到，现在在做", "什么时候给结果"} {
		if strings.Contains(section, gone) {
			t.Fatalf("collaboration section still carries the retired wording %q:\n%s", gone, section)
		}
	}
	// The brief is a bounded glance. Its cap and the gap statement must both be
	// visible, or a missing row reads as "nobody else is working".
	if !strings.Contains(section, "未列出不代表没有人参与") {
		t.Fatalf("collaboration section lost the coverage gap:\n%s", section)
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
	got := s.collaborationSection(self, runSkills{})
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
	// A solo run is not told to read a contract that was not staged, and the
	// section does not claim a copy exists.
	if strings.Contains(got, "正文在本轮工作区可读") || strings.Contains(got, "已复制") {
		t.Fatalf("solo section claims an unstaged collaboration copy:\n%s", got)
	}
}

// The brief is a bounded glance: at most six peers with two fact titles each.
// The cap alone or the statement alone would be misleading — a reader who sees
// six rows must know the seventh exists somewhere else, so "not listed" never
// reads as "nobody else is working".
func TestCollaborationSectionPeerCapStatesTheGap(t *testing.T) {
	s, p := newBindingServer(t)
	self, err := p.Store.CreateIntent(model.Intent{Title: "自己"})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < collabBriefMaxPeers+1; i++ {
		if _, err := p.Store.CreateIntent(model.Intent{Title: fmt.Sprintf("同伴%d", i)}); err != nil {
			t.Fatal(err)
		}
	}
	got := s.collaborationSection(self, runSkills{})
	for _, want := range []string{
		fmt.Sprintf("最多列 %d 位", collabBriefMaxPeers),
		"还有 1 位未列出",
		"未列出不代表没有人参与",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("capped section missing %q:\n%s", want, got)
		}
	}
	if n := strings.Count(got, "（pt_in_"); n != collabBriefMaxPeers {
		t.Fatalf("section listed %d peers, want the cap %d:\n%s", n, collabBriefMaxPeers, got)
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

	got := s.collaborationSection(self, runSkills{})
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
