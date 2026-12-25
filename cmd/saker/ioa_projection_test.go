package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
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

func writeSessionMarker(t *testing.T, caseRoot, intentID, session string) {
	t.Helper()
	dir := filepath.Join(caseRoot, intentID, ".saker")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]string{"session": session})
	if err := os.WriteFile(filepath.Join(dir, "aop-session.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestProjectedMessagesMapSessionsToParticipants(t *testing.T) {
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

	a, err := p.Store.CreateIntent(model.Intent{Title: "扫 A"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := p.Store.CreateIntent(model.Intent{Title: "验证 B"})
	if err != nil {
		t.Fatal(err)
	}
	writeSessionMarker(t, p.CaseDir, a.ID, "sess-a")
	writeSessionMarker(t, p.CaseDir, b.ID, "sess-b")

	start := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	end := start.Add(time.Minute)
	live, err := p.Store.AddRun(model.Run{IntentID: b.ID, Node: "local", SessionID: "sess-b"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.UpdateRun(live.ID, func(r *model.Run) {
		r.SessionID = "sess-b"
		r.StartedAt = start
		r.EndedAt = &end
	}); err != nil {
		t.Fatal(err)
	}
	old, err := p.Store.AddRun(model.Run{IntentID: a.ID, Node: "local", SessionID: "sess-a-old"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.UpdateRun(old.ID, func(r *model.Run) {
		r.SessionID = "sess-a-old"
		r.StartedAt = start.Add(-time.Hour)
		r.EndedAt = &end
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.AddRun(model.Run{IntentID: a.ID, Node: "local", SessionID: "sess-a"}); err != nil {
		t.Fatal(err)
	}

	at := start.Add(10 * time.Second)
	records := []ioa.Record{
		{Seq: 1, IOAMessageID: "m1", Sender: "observed-node", CreatedAt: at.Format(time.RFC3339Nano),
			Envelope: &ioa.Envelope{Version: 1, Event: ioa.EventMessage, ID: "e1",
				Source: ioa.Address{NodeID: "claimed-node", SessionID: "sess-a"}, Target: ioa.Address{SessionID: "sess-b"}},
			Content: map[string]any{"text": "看这个"}},
		{Seq: 2, IOAMessageID: "m2", CreatedAt: at.Add(time.Minute).Format(time.RFC3339Nano),
			Envelope: &ioa.Envelope{Version: 1, Event: ioa.EventMessage, ID: "e2",
				Source: ioa.Address{SessionID: "sess-b"}, Target: ioa.Address{SessionID: "sess-a"}},
			Content: map[string]any{"text": "已核实"}, Refs: &ioa.Refs{Messages: []string{"m1"}}},
		{Seq: 3, IOAMessageID: "m3", CreatedAt: at.Format(time.RFC3339Nano),
			Envelope: &ioa.Envelope{Version: 1, Event: ioa.EventMessage, ID: "e3",
				Source: ioa.Address{SessionID: "sess-a-old"}, Target: ioa.Address{SessionID: "sess-b"}},
			Content: map[string]any{"text": "旧会话的发言"}},
		{Seq: 4, IOAMessageID: "m4", CreatedAt: at.Format(time.RFC3339Nano),
			Envelope: &ioa.Envelope{Version: 1, Event: ioa.EventMessage, ID: "e4",
				Source: ioa.Address{SessionID: "foreign-session"}},
			Content: map[string]any{"text": "别的项目的消息"}},
		{Seq: 5, IOAMessageID: "m5", CreatedAt: at.Format(time.RFC3339Nano),
			Envelope: &ioa.Envelope{Version: 1, Event: ioa.EventMessage, ID: "e5",
				Source: ioa.Address{SessionID: "sess-a"}, Target: ioa.Address{SessionID: "sess-b"}},
			Content: map[string]any{"content_type": "checkpoint", "step": float64(2)}},
		{Seq: 6, IOAMessageID: "m6", CreatedAt: at.Format(time.RFC3339Nano),
			Envelope: &ioa.Envelope{Version: 1, Event: ioa.EventMessage, ID: "e6",
				Source: ioa.Address{SessionID: "sess-b"}, Target: ioa.Address{SessionID: collab.ParticipantID(a.ID)}},
			Content: map[string]any{"text": "按参与者 id 发的告知"}},
	}
	msgs := projectMessages(&kit{proj: p, srv: srv}, records)
	if len(msgs) != 5 {
		t.Fatalf("projected %d messages, want 5: %+v", len(msgs), msgs)
	}
	byID := make(map[string]projectedMessage, len(msgs))
	for _, m := range msgs {
		byID[m.IOAMessageID] = m
	}
	if _, ok := byID["m4"]; ok {
		t.Fatalf("m4 foreign message entered the project projection: %+v", byID["m4"])
	}
	first := byID["m1"]
	if first.SenderNode != "observed-node" || byID["m2"].SenderNode != "" {
		t.Fatalf("sender nodes: m1=%q m2=%q", first.SenderNode, byID["m2"].SenderNode)
	}
	if first.From != collab.ParticipantID(a.ID) || first.FromTitle != "扫 A" ||
		first.To != collab.ParticipantID(b.ID) || first.ToTitle != "验证 B" {
		t.Fatalf("m1 participants = %+v", first)
	}
	if first.Status != "delivered" {
		t.Fatalf("m1 status = %q, want delivered (B was live at creation)", first.Status)
	}
	if !first.Replied || first.Text != "看这个" {
		t.Fatalf("m1 = %+v, want replied text", first)
	}
	reply := byID["m2"]
	if reply.From != collab.ParticipantID(b.ID) || reply.To != collab.ParticipantID(a.ID) {
		t.Fatalf("m2 participants = %+v", reply)
	}
	if reply.Status != "saved" {
		t.Fatalf("m2 status = %q, want saved (A had no live run)", reply.Status)
	}
	if len(reply.RefsMessages) != 1 || reply.RefsMessages[0] != "m1" || reply.InReplyTo != "e1" {
		t.Fatalf("m2 reply edge = %+v", reply)
	}
	if byID["m3"].From != collab.ParticipantID(a.ID) {
		t.Fatalf("m3 sender from a rotated session = %+v", byID["m3"])
	}
	checkpoint := byID["m5"]
	if checkpoint.ContentType != "checkpoint" || checkpoint.Text == "" {
		t.Fatalf("m5 checkpoint = %+v", checkpoint)
	}
	if got := byID["m6"]; got.To != collab.ParticipantID(a.ID) || got.ToTitle != "扫 A" || got.Status != "saved" {
		t.Fatalf("m6 participant-id target = %+v, want 扫 A saved", got)
	}
}

func TestProjectionScopesSharedIORecordsToTheirOwnProject(t *testing.T) {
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

	ownSrv := api.New(own.Store, nil, root, own.CaseDir)
	otherSrv := api.New(other.Store, nil, root, other.CaseDir)
	ownIntent, err := own.Store.CreateIntent(model.Intent{Title: "本项目意图"})
	if err != nil {
		t.Fatal(err)
	}
	otherIntent, err := other.Store.CreateIntent(model.Intent{Title: "别项目意图"})
	if err != nil {
		t.Fatal(err)
	}
	writeSessionMarker(t, own.CaseDir, ownIntent.ID, "own-intent-session")
	writeSessionMarker(t, other.CaseDir, otherIntent.ID, "other-intent-session")
	if _, err := own.Store.AddRun(model.Run{IntentID: ownIntent.ID, Node: "local", SessionID: "own-intent-session"}); err != nil {
		t.Fatal(err)
	}
	if _, err := other.Store.AddRun(model.Run{IntentID: otherIntent.ID, Node: "local", SessionID: "other-intent-session"}); err != nil {
		t.Fatal(err)
	}

	at := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC).Format(time.RFC3339Nano)
	records := []ioa.Record{
		{Seq: 1, IOAMessageID: "own-proxy", CreatedAt: at,
			Envelope: &ioa.Envelope{Version: 1, Event: ioa.EventMessage, ID: "e-own-proxy",
				Source: ioa.Address{SessionID: operatorSentinel(own.ID)},
				Target: ioa.Address{SessionID: commanderSentinel(own.ID)}},
			Content: map[string]any{"text": "本项目操作员发言", "saker_from": collab.OperatorID}},
		{Seq: 2, IOAMessageID: "other-proxy", CreatedAt: at,
			Envelope: &ioa.Envelope{Version: 1, Event: ioa.EventMessage, ID: "e-other-proxy",
				Source: ioa.Address{SessionID: operatorSentinel(other.ID)},
				Target: ioa.Address{SessionID: commanderSentinel(other.ID)}},
			Content: map[string]any{"text": "别项目操作员发言", "saker_from": collab.OperatorID}},
		{Seq: 3, IOAMessageID: "other-ledger", CreatedAt: at,
			Envelope: &ioa.Envelope{Version: 1, Event: ioa.EventMessage, ID: "e-other-ledger",
				Target: ioa.Address{SessionID: "other-intent-session", TaskID: otherIntent.ID}},
			Content: map[string]any{"text": "别项目的账本通知", "saker_from": model.NoticeSenderID}},
		{Seq: 4, IOAMessageID: "other-result", CreatedAt: at,
			Envelope: &ioa.Envelope{Version: 1, Event: ioa.EventTaskResult, ID: "e-other-result",
				Source: ioa.Address{SessionID: "other-intent-session"},
				Target: ioa.Address{SessionID: collab.CommanderID}},
			Content: map[string]any{"text": "别项目的执行者结果"}},
		{Seq: 5, IOAMessageID: "own-report", CreatedAt: at,
			Envelope: &ioa.Envelope{Version: 1, Event: ioa.EventTaskResult, ID: "e-own-report",
				Source: ioa.Address{SessionID: "own-intent-session"},
				Target: ioa.Address{SessionID: collab.OperatorID}},
			Content: map[string]any{"text": "本项目执行者报告"}},
	}
	index := func(msgs []projectedMessage) map[string]projectedMessage {
		t.Helper()
		out := make(map[string]projectedMessage, len(msgs))
		for _, m := range msgs {
			out[m.IOAMessageID] = m
		}
		return out
	}
	ownMsgs := index(projectMessages(&kit{proj: own, srv: ownSrv}, records))
	if len(ownMsgs) != 2 {
		t.Fatalf("own project projected %d messages (%v), want its 2", len(ownMsgs), ownMsgs)
	}
	for _, id := range []string{"own-proxy", "own-report"} {
		if _, ok := ownMsgs[id]; !ok {
			t.Fatalf("own project lost %q: %v", id, ownMsgs)
		}
	}
	for _, id := range []string{"other-proxy", "other-ledger", "other-result"} {
		if _, ok := ownMsgs[id]; ok {
			t.Fatalf("own project saw foreign %q: %+v", id, ownMsgs[id])
		}
	}
	if got := ownMsgs["own-proxy"]; got.From != collab.OperatorID || got.To != collab.CommanderID {
		t.Fatalf("own proxy attribution = %+v", got)
	}
	if got := ownMsgs["own-report"]; got.To != collab.OperatorID || got.ToTitle != "操作员" {
		t.Fatalf("own report to the bare operator = %+v", got)
	}

	otherMsgs := index(projectMessages(&kit{proj: other, srv: otherSrv}, records))
	if len(otherMsgs) != 3 {
		t.Fatalf("other project projected %d messages (%v), want its 3", len(otherMsgs), otherMsgs)
	}
	for _, id := range []string{"other-proxy", "other-ledger", "other-result"} {
		if _, ok := otherMsgs[id]; !ok {
			t.Fatalf("other project lost %q: %v", id, otherMsgs)
		}
	}
	for _, id := range []string{"own-proxy", "own-report"} {
		if _, ok := otherMsgs[id]; ok {
			t.Fatalf("other project saw foreign %q: %+v", id, otherMsgs[id])
		}
	}
	if got := otherMsgs["other-ledger"]; got.To != collab.ParticipantID(otherIntent.ID) || got.From != model.NoticeSenderID {
		t.Fatalf("other ledger notice = %+v", got)
	}
	if got := otherMsgs["other-result"]; got.To != collab.CommanderID || got.ToTitle != "指挥官" {
		t.Fatalf("other bare-commander result = %+v", got)
	}
}

func TestProjectionAttributesProxiedSendersAndFallbackTargets(t *testing.T) {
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
	a, err := p.Store.CreateIntent(model.Intent{Title: "扫 A"})
	if err != nil {
		t.Fatal(err)
	}
	writeSessionMarker(t, p.CaseDir, a.ID, "sess-a")
	writeSessionMarker(t, filepath.Dir(p.CaseDir), "commander", "sess-cmd")
	if _, err := p.Store.AddRun(model.Run{IntentID: a.ID, Node: "local", SessionID: "sess-a"}); err != nil {
		t.Fatal(err)
	}

	at := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC).Format(time.RFC3339Nano)
	records := []ioa.Record{
		{Seq: 1, IOAMessageID: "m1", CreatedAt: at,
			Envelope: &ioa.Envelope{Version: 1, Event: ioa.EventMessage, ID: "e1",
				Target: ioa.Address{SessionID: "saker:intent:" + a.ID, TaskID: a.ID}},
			Content: map[string]any{"text": "操作员指令", "kind": "say", "saker_from": collab.OperatorID}},
		{Seq: 2, IOAMessageID: "m2", CreatedAt: at,
			Envelope: &ioa.Envelope{Version: 1, Event: ioa.EventMessage, ID: "e2",
				Target: ioa.Address{SessionID: commanderSentinel(p.ID)}},
			Content: map[string]any{"text": "指挥官提问", "kind": "question", "saker_from": collab.CommanderID}},
		{Seq: 3, IOAMessageID: "m3", CreatedAt: at,
			Envelope: &ioa.Envelope{Version: 1, Event: ioa.EventMessage, ID: "e3",
				Target: ioa.Address{TaskID: a.ID}},
			Content: map[string]any{"text": "匿名来源", "saker_from": "pt_unknown"}},
		{Seq: 4, IOAMessageID: "m4", CreatedAt: at,
			Envelope: &ioa.Envelope{Version: 1, Event: ioa.EventMessage, ID: "e4",
				Target: ioa.Address{SessionID: operatorSentinel(p.ID)}},
			Content: map[string]any{"text": "给操作员", "saker_from": collab.CommanderID}},
		{Seq: 5, IOAMessageID: "m5", CreatedAt: at,
			Envelope: &ioa.Envelope{Version: 1, Event: ioa.EventMessage, ID: "e5",
				Target: ioa.Address{SessionID: "saker:intent:" + a.ID, TaskID: a.ID}},
			Content: map[string]any{"text": "f_a v2", "saker_from": model.NoticeSenderID, "kind": model.NoticeKindFact}},
		{Seq: 6, IOAMessageID: "m6", CreatedAt: at,
			Envelope: &ioa.Envelope{Version: 1, Event: ioa.EventMessage, ID: "e6",
				Source: ioa.Address{SessionID: commanderSentinel(p.ID)}},
			Content: map[string]any{"text": "指挥官发言", "saker_from": collab.OperatorID}},
		{Seq: 7, IOAMessageID: "m7", CreatedAt: at,
			Envelope: &ioa.Envelope{Version: 1, Event: ioa.EventMessage, ID: "e7",
				Source: ioa.Address{SessionID: "sess-a"}, Target: ioa.Address{SessionID: commanderSentinel(p.ID)}},
			Content: map[string]any{"text": "回复指挥官"}},
	}
	msgs := projectMessages(&kit{proj: p, srv: srv}, records)
	byID := make(map[string]projectedMessage, len(msgs))
	for _, m := range msgs {
		byID[m.IOAMessageID] = m
	}

	operator := byID["m1"]
	if operator.From != collab.OperatorID || operator.FromTitle != "操作员" {
		t.Fatalf("m1 sender = %+v", operator)
	}
	if operator.To != collab.ParticipantID(a.ID) || operator.ToTitle != "扫 A" || operator.Kind != "say" {
		t.Fatalf("m1 target/kind = %+v", operator)
	}
	if operator.Status != "saved" {
		t.Fatalf("m1 status = %q, want saved (sentinel is not a live session)", operator.Status)
	}

	commanderMsg := byID["m2"]
	if commanderMsg.From != collab.CommanderID || commanderMsg.FromTitle != "指挥官" {
		t.Fatalf("m2 sender = %+v", commanderMsg)
	}
	if commanderMsg.To != collab.CommanderID || commanderMsg.ToTitle != "指挥官" || commanderMsg.Kind != "question" {
		t.Fatalf("m2 target/kind = %+v", commanderMsg)
	}

	anonymous := byID["m3"]
	if anonymous.From != "" || anonymous.FromTitle != "" {
		t.Fatalf("m3 unknown sender was labelled: %+v", anonymous)
	}
	if anonymous.To != collab.ParticipantID(a.ID) {
		t.Fatalf("m3 task-id target did not resolve: %+v", anonymous)
	}

	operatorTarget := byID["m4"]
	if operatorTarget.To != collab.OperatorID || operatorTarget.ToTitle != "操作员" {
		t.Fatalf("m4 operator sentinel = %+v", operatorTarget)
	}
	if operatorTarget.From != collab.CommanderID || operatorTarget.FromTitle != "指挥官" {
		t.Fatalf("m4 sender = %+v", operatorTarget)
	}

	notice := byID["m5"]
	if notice.From != model.NoticeSenderID || notice.FromTitle != "账本机械通知" || notice.Kind != model.NoticeKindFact {
		t.Fatalf("m5 notice attribution = %+v", notice)
	}
	if notice.To != collab.ParticipantID(a.ID) {
		t.Fatalf("m5 notice target = %+v", notice)
	}

	sourceWins := byID["m6"]
	if sourceWins.From != collab.CommanderID || sourceWins.FromTitle != "指挥官" {
		t.Fatalf("m6 envelope source did not win over saker_from: %+v", sourceWins)
	}
	reply := byID["m7"]
	if reply.To != collab.CommanderID || reply.ToTitle != "指挥官" || reply.Status != "saved" {
		t.Fatalf("m7 commander-sentinel reply = %+v", reply)
	}
}

func TestProjectIOAEndpointServesTheProjectedMessages(t *testing.T) {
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
	worker, err := p.Store.CreateIntent(model.Intent{Title: "worker"})
	if err != nil {
		t.Fatal(err)
	}
	writeSessionMarker(t, p.CaseDir, worker.ID, "sess-worker")
	if _, err := p.Store.AddRun(model.Run{IntentID: worker.ID, Node: "local", SessionID: "sess-worker"}); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	records := []ioa.Record{
		{Seq: 1, IOAMessageID: "m1", CreatedAt: at.Format(time.RFC3339Nano),
			Envelope: &ioa.Envelope{Version: 1, Event: ioa.EventMessage, ID: "e1",
				Source: ioa.Address{SessionID: "sess-peer"}, Target: ioa.Address{SessionID: "sess-worker"}},
			Content: map[string]any{"text": "来自同伴"}, Refs: &ioa.Refs{Messages: nil}},
		{Seq: 2, IOAMessageID: "m2", CreatedAt: at.Format(time.RFC3339Nano),
			Envelope: &ioa.Envelope{Version: 1, Event: ioa.EventMessage, ID: "e2",
				Source: ioa.Address{SessionID: "sess-worker"}, Target: ioa.Address{SessionID: "sess-peer"}},
			Content: map[string]any{"text": "回话"}, Refs: &ioa.Refs{Messages: []string{"m1"}}},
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
	w := httptest.NewRecorder()
	h.serveProjectIOA(w, httptest.NewRequest(http.MethodGet, "/api/ioa/events", nil), &kit{proj: p, srv: srv})
	if w.Code != http.StatusOK {
		t.Fatalf("endpoint = %d %s", w.Code, w.Body.String())
	}
	var got struct {
		Records      []ioa.Record                    `json:"records"`
		Participants map[string]projectedParticipant `json:"participants"`
		Messages     []projectedMessage              `json:"messages"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Records) != 2 || len(got.Messages) != 2 {
		t.Fatalf("records=%d messages=%d, want 2/2", len(got.Records), len(got.Messages))
	}
	if got.Messages[0].Text != "来自同伴" || got.Messages[1].InReplyTo != "e1" || !got.Messages[0].Replied {
		t.Fatalf("projected messages = %+v", got.Messages)
	}
	workerParticipant := got.Participants[collab.ParticipantID(worker.ID)]
	if workerParticipant.Kind != "intent" || workerParticipant.Title != "worker" {
		t.Fatalf("participants = %+v", got.Participants)
	}
}

func TestProjectionKeepsOfflineTaskResultsAndResolvesTheCommanderSentinel(t *testing.T) {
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
	in, err := p.Store.CreateIntent(model.Intent{Title: "A"})
	if err != nil {
		t.Fatal(err)
	}
	writeSessionMarker(t, p.CaseDir, in.ID, "sess-a")

	at := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	records := []ioa.Record{
		{Seq: 1, IOAMessageID: "m-result", CreatedAt: at.Format(time.RFC3339Nano),
			Envelope: &ioa.Envelope{Version: 1, Event: ioa.EventTaskResult, ID: "e-result",
				Source: ioa.Address{SessionID: "sess-a"}, Target: ioa.Address{SessionID: commanderSentinel(p.ID)}},
			Content: map[string]any{"text": "结果：验证完成", "saker_from": collab.ParticipantID(in.ID), "kind": "result"}},
		{Seq: 2, IOAMessageID: "m-msg", CreatedAt: at.Add(time.Second).Format(time.RFC3339Nano),
			Envelope: &ioa.Envelope{Version: 1, Event: ioa.EventMessage, ID: "e-msg",
				Source: ioa.Address{SessionID: "sess-a"}, Target: ioa.Address{SessionID: commanderSentinel(p.ID)}},
			Content: map[string]any{"text": "给指挥官", "saker_from": collab.ParticipantID(in.ID)}},
	}
	msgs := projectMessages(&kit{proj: p, srv: srv}, records)
	byID := make(map[string]projectedMessage, len(msgs))
	for _, m := range msgs {
		byID[m.IOAMessageID] = m
	}
	result, ok := byID["m-result"]
	if !ok {
		t.Fatalf("offline task.result was dropped: %+v", msgs)
	}
	if result.Kind != "result" || result.To != collab.CommanderID || result.Text == "" {
		t.Fatalf("task.result projection = %+v", result)
	}
	msg, ok := byID["m-msg"]
	if !ok || msg.To != collab.CommanderID {
		t.Fatalf("commander sentinel did not resolve before the first round: %+v", msgs)
	}
}
