package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/kksty/saker/internal/api"
	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/ioa"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/project"
)

func TestNativeInboxReturnsOnlySavedMailForTheParticipantAfterTheCursor(t *testing.T) {
	root := t.TempDir()
	mgr, err := project.Open(filepath.Join(root, "projects"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := mgr.Create("project", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Store.Close() })
	srv := api.New(p.Store, nil, root, p.CaseDir)

	a, err := p.Store.CreateIntent(model.Intent{Title: "收件意图"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := p.Store.CreateIntent(model.Intent{Title: "发送意图"})
	if err != nil {
		t.Fatal(err)
	}
	writeSessionMarker(t, p.CaseDir, a.ID, "sess-a")
	writeSessionMarker(t, p.CaseDir, b.ID, "sess-b")
	commanderDir := filepath.Join(srv.CommanderDir(), ".saker")
	if err := os.MkdirAll(commanderDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(commanderDir, "aop-session.json"), []byte(`{"session":"sess-cmd"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	start := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	end := start.Add(time.Minute)
	run, err := p.Store.AddRun(model.Run{IntentID: a.ID, Node: "local", SessionID: "sess-a"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.UpdateRun(run.ID, func(r *model.Run) {
		r.SessionID = "sess-a"
		r.StartedAt = start
		r.EndedAt = &end
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.AddRun(model.Run{IntentID: b.ID, Node: "local", SessionID: "sess-b"}); err != nil {
		t.Fatal(err)
	}
	cmdRun, err := p.Store.AddRun(model.Run{Purpose: "commander", Node: "local", SessionID: "sess-cmd"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.UpdateRun(cmdRun.ID, func(r *model.Run) { r.Status = model.RunRunning }); err != nil {
		t.Fatal(err)
	}

	record := func(id string, at time.Time, from, to, text string, refs []string) ioa.Record {
		return ioa.Record{
			IOAMessageID: id, CreatedAt: at.Format(time.RFC3339Nano),
			Envelope: &ioa.Envelope{Version: 1, Event: ioa.EventMessage, ID: "e-" + id,
				Source: ioa.Address{SessionID: from}, Target: ioa.Address{SessionID: to}},
			Content: map[string]any{"text": text},
			Refs:    &ioa.Refs{Messages: refs},
		}
	}
	records := []ioa.Record{
		record("m-delivered", start.Add(10*time.Second), "sess-b", "sess-a", "活着的会话已收到", nil),
		record("m-saved-1", start.Add(-time.Hour), "sess-b", "sess-a", "离线第一条", nil),
		record("m-saved-2", start.Add(-30*time.Minute), "sess-b", "sess-a", "离线第二条", []string{"m-saved-1"}),
		record("m-pt", start.Add(-15*time.Minute), "sess-b", collab.ParticipantID(a.ID), "按参与者 id 发的告知", nil),
		record("m-cmd", start.Add(-20*time.Minute), "sess-b", "sess-cmd", "给指挥官", nil),
		record("m-cmd-sentinel", start.Add(-18*time.Minute), "sess-b", commanderSentinel(p.ID), "回复指挥官", nil),
		record("m-foreign", start.Add(-10*time.Minute), "sess-a", "sess-b", "A 发给 B", nil),
	}
	dir := filepath.Join(root, "ioa")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	var lines []byte
	for _, rec := range records {
		raw, err := json.Marshal(rec)
		if err != nil {
			t.Fatal(err)
		}
		lines = append(append(lines, raw...), '\n')
	}
	if err := os.WriteFile(filepath.Join(dir, "events.jsonl"), lines, 0o600); err != nil {
		t.Fatal(err)
	}
	obs, err := ioa.NewObserver(ioa.New("http://127.0.0.1:1", "", "local"), dir)
	if err != nil {
		t.Fatal(err)
	}
	h := &hub{cfg: hubConfig{IOA: obs}}
	k := &kit{proj: p, srv: srv}
	participant := collab.ParticipantID(a.ID)

	got, err := h.nativeInbox(k, participant, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[0].IOAMessageID != "m-saved-1" || got[1].IOAMessageID != "m-saved-2" || got[2].IOAMessageID != "m-pt" {
		t.Fatalf("saved inbox = %+v, want m-saved-1, m-saved-2, m-pt", got)
	}
	if got[0].From != collab.ParticipantID(b.ID) || got[0].FromTitle != "发送意图" || got[0].Text != "离线第一条" {
		t.Fatalf("sender attribution = %+v", got[0])
	}
	if got[1].InReplyTo != "e-m-saved-1" || got[1].ReplyTo != "m-saved-1" || got[1].Status != "saved" {
		t.Fatalf("reply edge = %+v", got[1])
	}
	after, err := h.nativeInbox(k, participant, "m-saved-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != 2 || after[0].IOAMessageID != "m-saved-2" || after[1].IOAMessageID != "m-pt" {
		t.Fatalf("after cursor = %+v, want m-saved-2 and m-pt", after)
	}
	fresh, err := h.nativeInbox(k, participant, "cursor-from-a-lost-log")
	if err != nil {
		t.Fatal(err)
	}
	if len(fresh) != 3 || fresh[0].IOAMessageID != "m-saved-1" {
		t.Fatalf("unknown cursor = %+v, want the oldest rows", fresh)
	}
	if cmd, err := h.nativeInbox(k, collab.CommanderID, ""); err != nil || len(cmd) != 2 || cmd[0].IOAMessageID != "m-cmd" || cmd[1].IOAMessageID != "m-cmd-sentinel" {
		t.Fatalf("commander inbox = %+v/%v", cmd, err)
	} else if cmd[1].To != collab.CommanderID {
		t.Fatalf("commander-sentinel reply target = %+v", cmd[1])
	}
	if other, err := h.nativeInbox(k, collab.ParticipantID("in_none"), ""); err != nil || len(other) != 0 {
		t.Fatalf("unknown participant inbox = %+v/%v", other, err)
	}
}

func TestNativeInboxWithoutAnObserverIsEmpty(t *testing.T) {
	h := &hub{}
	got, err := h.nativeInbox(&kit{srv: &api.Server{}}, collab.CommanderID, "")
	if err != nil || len(got) != 0 {
		t.Fatalf("no-observer inbox = %+v/%v, want empty", got, err)
	}
}

func TestNativeInboxReadsASentinelAddressedProxiedNotice(t *testing.T) {
	root := t.TempDir()
	mgr, err := project.Open(filepath.Join(root, "projects"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := mgr.Create("project", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Store.Close() })
	srv := api.New(p.Store, nil, root, p.CaseDir)
	commanderDir := filepath.Join(srv.CommanderDir(), ".saker")
	if err := os.MkdirAll(commanderDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(commanderDir, "aop-session.json"), []byte(`{"session":"sess-cmd"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	at := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC).Format(time.RFC3339Nano)
	records := []ioa.Record{{
		Seq: 1, IOAMessageID: "m-notice", CreatedAt: at,
		Envelope: &ioa.Envelope{Version: 1, Event: ioa.EventMessage, ID: "evt-notice",
			Target: ioa.Address{SessionID: commanderSentinel(p.ID)}},
		Content: map[string]any{
			"text":       "操作员已处理授权请求",
			"saker_from": collab.OperatorID,
			"kind":       "operator_request_resolved",
		},
	}}
	dir := filepath.Join(root, "ioa")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(records[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "events.jsonl"), append(raw, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	obs, err := ioa.NewObserver(ioa.New("http://127.0.0.1:1", "", "local"), dir)
	if err != nil {
		t.Fatal(err)
	}
	h := &hub{cfg: hubConfig{IOA: obs}}
	got, err := h.nativeInbox(&kit{proj: p, srv: srv}, collab.CommanderID, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("commander inbox = %+v, want the sentinel-addressed notice", got)
	}
	if got[0].From != collab.OperatorID || got[0].FromTitle != "操作员" || got[0].Kind != "operator_request_resolved" {
		t.Fatalf("notice attribution = %+v", got[0])
	}
	if got[0].IOAMessageID != "m-notice" || got[0].EventID != "evt-notice" || got[0].Status != "saved" {
		t.Fatalf("notice identity = %+v", got[0])
	}
}

func TestLookupNativeMessageResolvesPromptIdentityAndTransportID(t *testing.T) {
	root := t.TempDir()
	mgr, err := project.Open(filepath.Join(root, "projects"))
	if err != nil {
		t.Fatal(err)
	}
	own, err := mgr.Create("own", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = own.Store.Close() })
	other, err := mgr.Create("other", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = other.Store.Close() })
	srv := api.New(own.Store, nil, root, own.CaseDir)
	in, err := own.Store.CreateIntent(model.Intent{Title: "收件意图"})
	if err != nil {
		t.Fatal(err)
	}
	writeSessionMarker(t, own.CaseDir, in.ID, "sess-own")

	at := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC).Format(time.RFC3339Nano)
	record := ioa.Record{
		Seq: 1, IOAMessageID: "ioa-native-1", CreatedAt: at,
		Envelope: &ioa.Envelope{Version: 1, Event: ioa.EventMessage, ID: "evt-native",
			Target: ioa.Address{SessionID: "saker:intent:" + in.ID, TaskID: in.ID}},
		Content: map[string]any{"text": "原生提问", "saker_from": collab.OperatorID, "kind": "question"},
	}
	dir := filepath.Join(root, "ioa")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "events.jsonl"), append(raw, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	obs, err := ioa.NewObserver(ioa.New("http://127.0.0.1:1", "", "local"), dir)
	if err != nil {
		t.Fatal(err)
	}
	h := &hub{cfg: hubConfig{IOA: obs}}
	ownKit := &kit{proj: own, srv: srv}
	otherKit := &kit{proj: other, srv: api.New(other.Store, nil, root, other.CaseDir)}

	for _, id := range []string{"evt-native", "ioa-native-1"} {
		got, ok := h.lookupNativeMessage(ownKit, id)
		if !ok {
			t.Fatalf("lookup %q failed", id)
		}
		if got.IOAMessageID != "ioa-native-1" || got.EventID != "evt-native" {
			t.Fatalf("lookup %q = %+v", id, got)
		}
		if got.From != collab.OperatorID || got.To != collab.ParticipantID(in.ID) || got.Kind != "question" {
			t.Fatalf("lookup %q attribution = %+v", id, got)
		}
	}
	if _, ok := h.lookupNativeMessage(ownKit, "evt-missing"); ok {
		t.Fatal("an unknown id resolved")
	}
	if _, ok := h.lookupNativeMessage(otherKit, "evt-native"); ok {
		t.Fatal("another project's record became quotable here")
	}
}
