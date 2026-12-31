package api

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/kksty/saker/internal/model"
)

func TestDiffPeerStatesReportsOnlyRealChanges(t *testing.T) {
	known := map[string]peerStateEntry{
		"a": {ID: "a", Title: "甲", Status: model.StatusRunning, RunID: "r1"},
		"b": {ID: "b", Title: "乙", Status: model.StatusPending},
	}
	current := map[string]peerStateEntry{
		"a": {ID: "a", Title: "甲", Status: model.StatusParked, RunID: "r1"},
		"c": {ID: "c", Title: "丙", Status: model.StatusPending},
	}
	changes := diffPeerStates(known, current)
	if len(changes) != 3 {
		t.Fatalf("changes = %+v, want a status change, a removal boundary and a new intent", changes)
	}
	byID := map[string]peerStateChange{}
	for _, c := range changes {
		byID[c.ID] = c
	}
	if c := byID["a"]; c.Before != model.StatusRunning || c.After != model.StatusParked || c.Added {
		t.Fatalf("a change = %+v", c)
	}
	if c := byID["b"]; c.After != "已不存在" {
		t.Fatalf("b change = %+v", c)
	}
	if c := byID["c"]; !c.Added || c.After != model.StatusPending {
		t.Fatalf("c change = %+v", c)
	}
	if again := diffPeerStates(current, current); len(again) != 0 {
		t.Fatalf("identical snapshots differ: %+v", again)
	}
	if peerStateDigest(known) == peerStateDigest(current) {
		t.Fatal("different snapshots produced the same digest")
	}
}

func TestPeerStateChangeNotifiesRunningPeersOnceAndSkipsSelf(t *testing.T) {
	s, p := newBindingServer(t)
	self, err := p.Store.CreateIntent(model.Intent{Title: "自己"})
	if err != nil {
		t.Fatal(err)
	}
	peer, err := p.Store.CreateIntent(model.Intent{Title: "会停放的同伴"})
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var sent []PostMessageRequest
	s.PostMessage = func(_ context.Context, req PostMessageRequest) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		sent = append(sent, req)
		return "ioa-" + req.EventID, nil
	}
	// First observation establishes the baseline and must not send anything.
	s.notifyPeerStateChanges(context.Background())
	if _, err := p.Store.UpdateIntent(self.ID, func(i *model.Intent) {
		i.Status, i.RunID = model.StatusRunning, "r-self"
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.UpdateIntent(peer.ID, func(i *model.Intent) {
		i.Status, i.RunID = model.StatusRunning, "r-peer"
	}); err != nil {
		t.Fatal(err)
	}

	// Both became running. Each running peer learns about the other, not itself.
	s.notifyPeerStateChanges(context.Background())
	mu.Lock()
	if len(sent) != 2 {
		t.Fatalf("sent = %d, want one notice per running peer: %+v", len(sent), sent)
	}
	for _, req := range sent {
		if req.From != model.NoticeSenderID || req.Kind != "notice" {
			t.Fatalf("peer state notice envelope = %+v", req)
		}
		if req.ToParticipantID == "pt_"+self.ID && strings.Contains(req.Text, "「自己」") {
			t.Fatalf("self change leaked into own notice: %s", req.Text)
		}
		if !strings.Contains(req.Text, "生成时的快照") || !strings.Contains(req.Text, "不会重开") {
			t.Fatalf("notice must keep snapshot and no-reopen semantics: %s", req.Text)
		}
	}
	mu.Unlock()
	sent = nil

	// No further change: a second poll sends nothing.
	s.notifyPeerStateChanges(context.Background())
	mu.Lock()
	if len(sent) != 0 {
		t.Fatalf("unchanged snapshot sent again: %+v", sent)
	}
	mu.Unlock()

	// Parking the peer reaches the running self only.
	if _, err := p.Store.UpdateIntent(peer.ID, func(i *model.Intent) {
		i.Status, i.RunID = model.StatusParked, ""
	}); err != nil {
		t.Fatal(err)
	}
	s.notifyPeerStateChanges(context.Background())
	mu.Lock()
	if len(sent) != 1 || sent[0].ToParticipantID != "pt_"+self.ID {
		t.Fatalf("park notice = %+v", sent)
	}
	if !strings.Contains(sent[0].Text, "running → parked") || !strings.Contains(sent[0].Text, "会停放的同伴") {
		t.Fatalf("park notice text = %s", sent[0].Text)
	}
	mu.Unlock()
}

func TestPeerStateFailedSendIsRetriedWithTheSameEventID(t *testing.T) {
	s, p := newBindingServer(t)
	self, _ := p.Store.CreateIntent(model.Intent{Title: "自己"})
	peer, _ := p.Store.CreateIntent(model.Intent{Title: "同伴"})
	_, _ = p.Store.UpdateIntent(self.ID, func(i *model.Intent) { i.Status, i.RunID = model.StatusRunning, "r-self" })

	var mu sync.Mutex
	var sent []PostMessageRequest
	fail := true
	s.PostMessage = func(_ context.Context, req PostMessageRequest) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		sent = append(sent, req)
		if fail {
			return "", errors.New("IOA 暂不可用")
		}
		return "ioa-" + req.EventID, nil
	}
	s.notifyPeerStateChanges(context.Background())
	_, _ = p.Store.UpdateIntent(peer.ID, func(i *model.Intent) { i.Status = model.StatusParked })
	s.notifyPeerStateChanges(context.Background())
	s.notifyPeerStateChanges(context.Background())
	mu.Lock()
	if len(sent) != 2 {
		t.Fatalf("failed send was not retried: %+v", sent)
	}
	first := sent[0].EventID
	mu.Unlock()

	fail = false
	s.notifyPeerStateChanges(context.Background())
	mu.Lock()
	last := sent[len(sent)-1].EventID
	mu.Unlock()
	if first == "" || first != last {
		t.Fatalf("retry changed the idempotency event id: %q vs %q", first, last)
	}
	if !strings.Contains(sent[len(sent)-1].Text, "parked") {
		t.Fatalf("retry lost the change text: %s", sent[len(sent)-1].Text)
	}
}

func TestParticipantViewsCarryCurrentStateAndBothAddressMeanings(t *testing.T) {
	s, p := newBindingServer(t)
	waiting, err := p.Store.CreateIntent(model.Intent{Title: "等待外部动作"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.UpdateIntent(waiting.ID, func(i *model.Intent) { i.Status = model.StatusWaiting }); err != nil {
		t.Fatal(err)
	}
	parked, err := p.Store.CreateIntent(model.Intent{Title: "已停放"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.UpdateIntent(parked.ID, func(i *model.Intent) { i.Status = model.StatusParked }); err != nil {
		t.Fatal(err)
	}
	byID := map[string]participantView{}
	for _, v := range s.participantViews() {
		byID[v.ID] = v
	}
	commander := byID["commander"]
	if !commander.Contactable || !strings.Contains(commander.Delivery, "commander") ||
		!strings.Contains(commander.Note, "operator") {
		t.Fatalf("commander view = %+v", commander)
	}
	wait := byID["pt_"+waiting.ID]
	if !wait.Contactable || !strings.Contains(wait.Delivery, "等待外部动作") || !strings.Contains(wait.Delivery, "address") {
		t.Fatalf("waiting view = %+v", wait)
	}
	parkedView := byID["pt_"+parked.ID]
	if parkedView.Contactable || !strings.Contains(parkedView.Delivery, "已停放") ||
		!strings.Contains(parkedView.Note, "已停放") {
		t.Fatalf("parked view = %+v", parkedView)
	}
	addressing := participantAddressing()
	for _, key := range []string{"address", "session", "commander"} {
		if strings.TrimSpace(addressing[key]) == "" {
			t.Fatalf("participant addressing missing %q entry: %+v", key, addressing)
		}
	}
	if !strings.Contains(addressing["address"], "下一次运行") || !strings.Contains(addressing["session"], "当前会话") {
		t.Fatalf("address meanings are not distinguished: %+v", addressing)
	}
}

func TestPeerStateReturningToAnEarlierSnapshotStillNotifies(t *testing.T) {
	s, p := newBindingServer(t)
	self, err := p.Store.CreateIntent(model.Intent{Title: "自己"})
	if err != nil {
		t.Fatal(err)
	}
	peer, err := p.Store.CreateIntent(model.Intent{Title: "来回停放的同伴"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.UpdateIntent(self.ID, func(i *model.Intent) { i.Status, i.RunID = model.StatusRunning, "r-self" }); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var sent []PostMessageRequest
	s.PostMessage = func(_ context.Context, req PostMessageRequest) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		sent = append(sent, req)
		return "ioa-" + req.EventID, nil
	}
	s.notifyPeerStateChanges(context.Background())
	setStatus := func(status string) {
		if _, err := p.Store.UpdateIntent(peer.ID, func(i *model.Intent) { i.Status = status }); err != nil {
			t.Fatal(err)
		}
		s.notifyPeerStateChanges(context.Background())
	}
	setStatus(model.StatusParked)
	setStatus(model.StatusPending)
	setStatus(model.StatusParked)
	mu.Lock()
	defer mu.Unlock()
	if len(sent) != 3 {
		t.Fatalf("notices = %d, want one for every real change including returning to an earlier snapshot: %+v", len(sent), sent)
	}
	ids := map[string]bool{}
	for _, req := range sent {
		if ids[req.EventID] {
			t.Fatalf("state cycle reused an event id: %s", req.EventID)
		}
		ids[req.EventID] = true
	}
}
