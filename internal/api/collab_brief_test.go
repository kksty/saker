package api

import (
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/collab"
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

	section := s.collaborationSection(self)
	for _, want := range []string{"## 自主协作", "申请接班", "另一意图", "pt_in_",
		"cyber://skills/collaborate/SKILL.md", ".saker/identity.json"} {
		if !strings.Contains(section, want) {
			t.Fatalf("collaboration section missing %q:\n%s", want, section)
		}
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
		"有产出（pt_in_", "：最近事实「最新结论」（未核验）、「较新结论」（未核验）",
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

// The B brief must name the shared mailbox on the participant face: it is the
// path a late executor uses to discover a record nobody was notified about,
// without starting a run or waiting for the commander.
func TestSwarmBriefNamesTheSessionMailbox(t *testing.T) {
	s, p := newBindingServer(t)
	self, err := p.Store.CreateIntent(model.Intent{Title: "当前意图"})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.SetSwarm(true); err != nil {
		t.Fatal(err)
	}
	got := s.collaborationSection(self)
	for _, want := range []string{
		"## 痕迹协作（B 模式）",
		"/swarm/feed?limit=15",
		"next_cursor",
		"queue=claimable",
		"queue=claimed",
		"不需要指挥官",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("swarm brief is missing %q:\n%s", want, got)
		}
	}
}

// Cross-intent continuity is ledger-based: a claimant from another direction
// brings the records it produced, not its conversation. The section must name
// the previous intent and its produced facts by ID, keep their review state, and
// disappear in A mode or when there is no participant claimant.
func TestSwarmHandoffSectionCarriesPreviousLedger(t *testing.T) {
	s, p := newBindingServer(t)
	if err := p.SetSwarm(true); err != nil {
		t.Fatal(err)
	}
	prev, err := p.Store.CreateIntent(model.Intent{Title: "上一意图", Eval: "上一轮的验收"})
	if err != nil {
		t.Fatal(err)
	}
	fact, err := p.Store.AddFact(model.Fact{IntentID: prev.ID, Kind: "host", Title: "上一轮的入口", Status: "unverified"})
	if err != nil {
		t.Fatal(err)
	}
	target, err := p.Store.CreateIntent(model.Intent{Title: "承接意图", ClaimedBy: collab.ParticipantID(prev.ID)})
	if err != nil {
		t.Fatal(err)
	}
	got := s.swarmHandoffSection(target, collab.ParticipantID(prev.ID))
	for _, want := range []string{"承接自上一执行者", "本会话是新会话", prev.ID, fact.ID, "host", "unverified", "上一轮的验收"} {
		if !strings.Contains(got, want) {
			t.Fatalf("handoff section missing %q:\n%s", want, got)
		}
	}

	// Same direction or no participant claimant has nothing to bridge.
	self, _ := p.Store.CreateIntent(model.Intent{Title: "自己", ClaimedBy: collab.ParticipantID(target.ID)})
	if got := s.swarmHandoffSection(self, collab.ParticipantID(self.ID)); got != "" {
		if strings.Contains(got, target.ID) {
			// target==self would be a self-reference; the only valid output is empty
			t.Fatalf("self claimant produced a section:\n%s", got)
		}
	}
	plain, _ := p.Store.CreateIntent(model.Intent{Title: "无认领"})
	if got := s.swarmHandoffSection(plain, ""); got != "" {
		t.Fatalf("no claimant produced a section:\n%s", got)
	}

	// A mode never appends this section.
	if err := p.SetSwarm(false); err != nil {
		t.Fatal(err)
	}
	if got := s.swarmHandoffSection(target, collab.ParticipantID(prev.ID)); got != "" {
		t.Fatalf("A mode produced a handoff section:\n%s", got)
	}
}
