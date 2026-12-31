package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/api"
	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/ioa"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/project"
)

func writeRunJournal(t *testing.T, root, runID string, lines []map[string]any) {
	t.Helper()
	dir := filepath.Join(root, "runs")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	var body []byte
	for _, line := range lines {
		raw, err := json.Marshal(line)
		if err != nil {
			t.Fatal(err)
		}
		body = append(append(body, raw...), '\n')
	}
	if err := os.WriteFile(filepath.Join(dir, runID+".jsonl"), body, 0o600); err != nil {
		t.Fatal(err)
	}
}

func writeIOARecords(t *testing.T, root string, records []ioa.Record) {
	t.Helper()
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
}

func messageRecord(seq int64, id, at, from, to, text string) ioa.Record {
	return ioa.Record{
		Seq: seq, IOAMessageID: id, CreatedAt: at,
		Envelope: &ioa.Envelope{Version: 1, Event: ioa.EventMessage, ID: "e-" + id,
			Source: ioa.Address{SessionID: from}, Target: ioa.Address{SessionID: to}},
		Content: map[string]any{"text": text},
	}
}

func TestOnlyReversePartyReferencesMarkAnOperatorQuestionReplied(t *testing.T) {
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
	k := &kit{proj: p, srv: api.New(p.Store, nil, root, p.CaseDir)}
	operator, commander := operatorSentinel(p.ID), commanderSentinel(p.ID)
	q := messageRecord(1, "q", "", operator, commander, "请说明进展")
	for _, tc := range []struct {
		name, from, to string
		want           bool
	}{
		{"forward", commander, "another-session", false},
		{"sender followup", operator, commander, false},
		{"unrelated reply", "unrelated", operator, false},
		{"other project", commanderSentinel("other"), operatorSentinel("other"), false},
		{"direct reply", commander, operator, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ref := messageRecord(2, "r", "", tc.from, tc.to, "说明")
			ref.Refs = &ioa.Refs{Messages: []string{"unrelated", "q"}}
			got := projectMessages(k, []ioa.Record{q, ref})
			if len(got) == 0 || got[0].Replied != tc.want {
				t.Fatalf("replied should be %t: %+v", tc.want, got)
			}
		})
	}
}

func TestReplyByDisplayedEventIDMarksTheOriginalReplied(t *testing.T) {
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
	k := &kit{proj: p, srv: api.New(p.Store, nil, root, p.CaseDir)}
	operator, commander := operatorSentinel(p.ID), commanderSentinel(p.ID)
	question := messageRecord(1, "q-ioa", "", operator, commander, "请回答")
	answer := messageRecord(2, "a-ioa", "", commander, operator, "答复")
	// Native ioa send --ref-messages receives the message_id shown in prompts,
	// which is the application event ID, not the IOA transport ID.
	answer.Refs = &ioa.Refs{Messages: []string{question.Envelope.ID}}
	got := projectMessages(k, []ioa.Record{question, answer})
	if len(got) != 2 || got[0].IOAMessageID != "q-ioa" || !got[0].Replied {
		t.Fatalf("reply by displayed message_id did not mark the original: %+v", got)
	}
	answerByIOA := messageRecord(2, "a2-ioa", "", commander, operator, "再答")
	answerByIOA.Refs = &ioa.Refs{Messages: []string{"q-ioa"}}
	got = projectMessages(k, []ioa.Record{question, answerByIOA})
	if len(got) != 2 || !got[0].Replied {
		t.Fatalf("reply by IOA id no longer marks the original: %+v", got)
	}
}

func TestProjectedMessageDetailLinesUpAddressRunsAndInputRecords(t *testing.T) {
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

	a, err := p.Store.CreateIntent(model.Intent{Title: "收件意图 A"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := p.Store.CreateIntent(model.Intent{Title: "收件意图 B"})
	if err != nil {
		t.Fatal(err)
	}
	writeSessionMarker(t, p.CaseDir, a.ID, "sess-a")
	writeSessionMarker(t, p.CaseDir, b.ID, "sess-b")

	mkRun := func(intentID, session string, start, end time.Time) string {
		t.Helper()
		run, err := p.Store.AddRun(model.Run{IntentID: intentID, Node: "local", SessionID: session})
		if err != nil {
			t.Fatal(err)
		}
		finished := end
		if _, err := p.Store.UpdateRun(run.ID, func(r *model.Run) {
			r.SessionID = session
			r.StartedAt = start
			r.EndedAt = &finished
		}); err != nil {
			t.Fatal(err)
		}
		return run.ID
	}
	day := time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)
	mkRun(a.ID, "sess-a", day.Add(9*time.Hour), day.Add(9*time.Hour+30*time.Minute))
	runLive := mkRun(a.ID, "sess-live", day.Add(10*time.Hour), day.Add(10*time.Hour+5*time.Minute))
	runNext := mkRun(a.ID, "sess-next", day.Add(11*time.Hour), day.Add(11*time.Hour+30*time.Minute))
	runNoJournal := mkRun(a.ID, "sess-nojournal", day.Add(11*time.Hour+30*time.Minute), day.Add(11*time.Hour+40*time.Minute))
	mkRun(b.ID, "sess-b-old", day.Add(9*time.Hour), day.Add(9*time.Hour+30*time.Minute))
	runBClean := mkRun(b.ID, "sess-b-clean", day.Add(11*time.Hour), day.Add(11*time.Hour+30*time.Minute))

	writeRunJournal(t, root, runNext, []map[string]any{
		{"kind": "injected", "source": "message", "prompt_section": "native_inbox", "bytes": 120},
		{"kind": "input", "at": "2026-12-03T11:00:02Z", "text": "## 未读消息（IOA）\n- [IOA 消息] from=pt_in_b message_id=e-m-entered\n  请复核这条"},
		{"kind": "tool_call", "tool": "bash", "text": "ls"},
	})
	writeRunJournal(t, root, runNoJournal, []map[string]any{{"kind": "tool_call", "tool": "bash", "text": "ls"}})
	writeRunJournal(t, root, runBClean, []map[string]any{{"kind": "input", "text": "只带本轮任务书，没有引用任何消息"}})

	at := func(h, m int) string {
		return day.Add(time.Duration(h)*time.Hour + time.Duration(m)*time.Minute).Format(time.RFC3339Nano)
	}
	records := []ioa.Record{
		messageRecord(1, "m-live", at(10, 2), "sess-a", "sess-live", "同一句话"),
		messageRecord(2, "m-entered", at(10, 3), "sess-b", collab.ParticipantID(a.ID), "同一句话"),
		messageRecord(3, "m-clean", at(10, 40), "sess-a", collab.ParticipantID(b.ID), "这条没有进入输入"),
		messageRecord(4, "m-record-missing", at(10, 33), "sess-b", collab.ParticipantID(a.ID), "日志里没有输入记录"),
		messageRecord(5, "m-waiting", at(12, 40), "sess-b", collab.ParticipantID(a.ID), "留给下一次运行"),
		messageRecord(6, "m-unknown", at(10, 20), "sess-a", "sess-foreign", "地址解析不出来"),
		messageRecord(7, "m-operator", at(10, 15), "sess-a", collab.OperatorID, "发给操作员"),
	}
	records[1].ObservedAt = day.Add(10*time.Hour + 3*time.Minute + time.Second)
	writeIOARecords(t, root, records)
	obs, err := ioa.NewObserver(ioa.New("http://127.0.0.1:1", "", "local"), filepath.Join(root, "ioa"))
	if err != nil {
		t.Fatal(err)
	}
	h := &hub{cfg: hubConfig{IOA: obs}}
	k := &kit{proj: p, srv: srv}

	conv := h.projectIOAConversation(k, records)
	byID := make(map[string]projectedMessage, len(conv.Messages))
	for _, m := range conv.Messages {
		byID[m.IOAMessageID] = m
	}
	if len(byID) != len(records) {
		t.Fatalf("projected %d messages, want %d: %+v", len(byID), len(records), conv.Messages)
	}

	live := byID["m-live"]
	if live.Status != "delivered" || live.TargetAddress != "sess-live" || live.To != collab.ParticipantID(a.ID) {
		t.Fatalf("m-live addressing = %+v", live)
	}
	if live.SendRunID != runLive || live.NextRunID != runNext {
		t.Fatalf("m-live runs = send %q next %q, want %q/%q", live.SendRunID, live.NextRunID, runLive, runNext)
	}
	if live.InputCheck == nil || live.InputCheck.Status != inputCheckInsufficient ||
		!strings.Contains(live.InputCheck.Detail, "收件箱") {
		t.Fatalf("m-live input check = %+v", live.InputCheck)
	}

	entered := byID["m-entered"]
	if entered.Status != "saved" || entered.TargetAddress != collab.ParticipantID(a.ID) || entered.To != collab.ParticipantID(a.ID) {
		t.Fatalf("m-entered addressing = %+v", entered)
	}
	if entered.SendRunID != "" || entered.NextRunID != runNext {
		t.Fatalf("m-entered runs = send %q next %q", entered.SendRunID, entered.NextRunID)
	}
	if len(entered.RecipientRunIDs) != 1 || entered.RecipientRunIDs[0] != runLive {
		t.Fatalf("participant had an active run but its address did not target that run: %+v", entered)
	}
	if entered.InputCheck == nil || entered.InputCheck.Status != inputCheckEntered {
		t.Fatalf("m-entered input check = %+v", entered.InputCheck)
	}
	if entered.InputCheck.RunID != runNext || entered.InputCheck.Carried != 1 {
		t.Fatalf("m-entered input evidence = %+v", entered.InputCheck)
	}
	if entered.ObservedAt != "2026-12-03T10:03:01Z" || entered.InputCheck.RecordedAt != "2026-12-03T11:00:02Z" ||
		live.ObservedAt != "" || live.InputCheck.RecordedAt != "" {
		t.Fatalf("observation and input times must come from their own records: %+v %+v", entered, live)
	}
	if len(entered.InputCheck.CheckedRuns) == 0 || entered.InputCheck.CheckedRuns[0] != runNext {
		t.Fatalf("m-entered checked runs = %v", entered.InputCheck.CheckedRuns)
	}
	if live.Text != entered.Text {
		t.Fatalf("fixture texts differ: %q vs %q", live.Text, entered.Text)
	}
	if live.InputCheck.Status == entered.InputCheck.Status {
		t.Fatalf("two address kinds produced the same input evidence: %+v", live.InputCheck)
	}

	clean := byID["m-clean"]
	if clean.InputCheck == nil || clean.InputCheck.Status != inputCheckMissing || clean.InputCheck.RunID != runBClean {
		t.Fatalf("m-clean input check = %+v", clean.InputCheck)
	}
	if !strings.Contains(clean.InputCheck.Detail, "没有找到") {
		t.Fatalf("m-clean detail does not state the search result: %q", clean.InputCheck.Detail)
	}

	missing := byID["m-record-missing"]
	if missing.InputCheck == nil || missing.InputCheck.Status != inputCheckRecordMissing {
		t.Fatalf("m-record-missing input check = %+v", missing.InputCheck)
	}
	if !strings.Contains(missing.InputCheck.Detail, runNoJournal) {
		t.Fatalf("m-record-missing does not name the unchecked run: %q", missing.InputCheck.Detail)
	}

	waiting := byID["m-waiting"]
	if waiting.NextRunID != "" || waiting.InputCheck == nil || waiting.InputCheck.Status != inputCheckAddressed {
		t.Fatalf("m-waiting = %+v / %+v", waiting, waiting.InputCheck)
	}

	unknown := byID["m-unknown"]
	if unknown.To != "" || unknown.ToAddress != "sess-foreign" || unknown.TargetAddress != "sess-foreign" ||
		unknown.InputCheck == nil || unknown.InputCheck.Status != inputCheckAttribution {
		t.Fatalf("m-unknown = %+v / %+v", unknown, unknown.InputCheck)
	}

	operator := byID["m-operator"]
	if operator.To != collab.OperatorID {
		t.Fatalf("m-operator resolved to %q, want the operator", operator.To)
	}
	if operator.InputCheck == nil || operator.InputCheck.Status != inputCheckInsufficient {
		t.Fatalf("m-operator input check = %+v, want insufficient (no model runs to check)", operator.InputCheck)
	}
	if !strings.Contains(operator.InputCheck.Detail, "记录不足") ||
		strings.Contains(operator.InputCheck.Detail, "下一次运行注入") {
		t.Fatalf("m-operator detail = %q, want a 记录不足 answer, not waiting for a run", operator.InputCheck.Detail)
	}

	got, err := h.nativeInbox(k, collab.ParticipantID(a.ID), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("native inbox = %d rows, want 3 saved for A: %+v", len(got), got)
	}
	for _, row := range got {
		console, ok := byID[row.IOAMessageID]
		if !ok {
			t.Fatalf("prompt row %q missing from the console projection", row.IOAMessageID)
		}
		if console.From != row.From || console.To != row.To || console.Status != row.Status ||
			console.Text != row.Text || console.InReplyTo != row.InReplyTo {
			t.Fatalf("prompt/console disagree on %q: %+v vs %+v", row.IOAMessageID, row, console)
		}
	}

	observed := make([]ioa.Record, len(records))
	copy(observed, records)
	for i := range observed {
		observed[i].ObservedAt = day.Add(48 * time.Hour)
	}
	again := h.projectIOAConversation(k, observed)
	if len(again.Messages) != len(conv.Messages) {
		t.Fatalf("observed-at change altered the message count: %d vs %d", len(again.Messages), len(conv.Messages))
	}
	for _, m := range again.Messages {
		first := byID[m.IOAMessageID]
		if !reflect.DeepEqual(m.InputCheck, first.InputCheck) || m.SendRunID != first.SendRunID || m.NextRunID != first.NextRunID {
			t.Fatalf("observation time changed the evidence for %q: %+v vs %+v", m.IOAMessageID, m.InputCheck, first.InputCheck)
		}
	}
}

func TestUnknownInputTimeDoesNotDiscardAnExactMessageIDOrBorrowAnotherTime(t *testing.T) {
	root := t.TempDir()
	writeRunJournal(t, root, "r1", []map[string]any{
		{"kind": "input", "text": "message_id=m1", "at": 17},
		{"kind": "input", "text": "message_id=m2", "at": "unknown"},
		{"kind": "input", "text": "message_id=m3"},
		{"kind": "input", "text": "message_id=m4", "at": "2026-12-03T11:00:01Z"},
	})
	run := model.Run{ID: "r1", LogPath: filepath.Join(root, "runs", "r1.jsonl")}
	record := loadRunInput(nil, run, make(map[string]runInputRecord))
	for _, id := range []string{"m1", "m2", "m3"} {
		if at, found := inputMessageTime(record.tokens, id); !found || at != "" {
			t.Errorf("%s: found=%t, time=%q, want matched without a time", id, found, at)
		}
	}
}

func TestCursorNamesTheLastDisplayedMessageNotTheFirstPendingOne(t *testing.T) {
	run := model.Run{ID: "r1", StartedAt: time.Date(2026, 12, 3, 10, 1, 0, 0, time.UTC)}
	cache := map[string]runInputRecord{run.ID: {ok: true}}
	for _, tc := range []struct {
		pos  int
		want string
	}{{0, inputCheckMissing}, {1, inputCheckMissing}, {2, inputCheckAddressed}} {
		msg := projectedMessage{IOAMessageID: "m", To: "pt_in_a", CreatedAt: "2026-12-03T10:00:00Z"}
		check, _ := messageInputCheck(nil, msg, []model.Run{run}, map[string]int{"m": tc.pos}, map[string]int{msg.To: 1}, cache)
		if check.Status != tc.want {
			t.Errorf("position %d relative to cursor 1: %+v, want %s", tc.pos, check, tc.want)
		}
	}
}

func TestSettlingAndReopeningChangeCurrentRecipientStatusWithoutRewritingDelivery(t *testing.T) {
	root := t.TempDir()
	mgr, err := project.Open(filepath.Join(root, "projects"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := mgr.Create("status", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Store.Close() })
	in, err := p.Store.CreateIntent(model.Intent{Title: "收件人"})
	if err != nil {
		t.Fatal(err)
	}
	k := &kit{proj: p, srv: api.New(p.Store, nil, root, p.CaseDir)}
	h := &hub{}
	rec := messageRecord(1, "m", "2026-12-03T10:00:00Z", commanderSentinel(p.ID), collab.ParticipantID(in.ID), "交接说明")
	for _, status := range []string{model.StatusParked, model.StatusPending, model.StatusWaiting, model.StatusDone} {
		if _, err := p.Store.UpdateIntent(in.ID, func(i *model.Intent) { i.Status = status }); err != nil {
			t.Fatal(err)
		}
		m := h.projectIOAConversation(k, []ioa.Record{rec}).Messages[0]
		if m.RecipientStatus != status || m.Status != "saved" || m.InputCheck.Status != inputCheckAddressed ||
			m.NextRunID != "" || strings.Contains(m.InputCheck.Detail, "等下一次运行") {
			t.Fatalf("recipient now %s, unexpected delivery evidence: %+v, %+v", status, m, m.InputCheck)
		}
	}
}

func TestProjectedMessageInputCheckWithoutCreatedAtIsInsufficient(t *testing.T) {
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
	in, err := p.Store.CreateIntent(model.Intent{Title: "收件意图"})
	if err != nil {
		t.Fatal(err)
	}
	writeSessionMarker(t, p.CaseDir, in.ID, "sess-a")
	at := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	run, err := p.Store.AddRun(model.Run{IntentID: in.ID, Node: "local", SessionID: "sess-a"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.UpdateRun(run.ID, func(r *model.Run) { r.StartedAt = at.Add(time.Hour) }); err != nil {
		t.Fatal(err)
	}
	records := []ioa.Record{messageRecord(1, "m-no-time", "", "sess-a", collab.ParticipantID(in.ID), "没有创建时间")}
	h := &hub{}
	conv := h.projectIOAConversation(&kit{proj: p, srv: srv}, records)
	if len(conv.Messages) != 1 {
		t.Fatalf("messages = %+v", conv.Messages)
	}
	if check := conv.Messages[0].InputCheck; check == nil || check.Status != inputCheckInsufficient {
		t.Fatalf("input check = %+v, want insufficient", check)
	}
}

func TestHostMessageEventIsPerMessageReceiptNotReadEvidence(t *testing.T) {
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
	in, err := p.Store.CreateIntent(model.Intent{Title: "收件意图"})
	if err != nil {
		t.Fatal(err)
	}
	writeSessionMarker(t, p.CaseDir, in.ID, "sess-a")
	day := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	run, err := p.Store.AddRun(model.Run{IntentID: in.ID, Node: "local", SessionID: "sess-a"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.UpdateRun(run.ID, func(r *model.Run) {
		r.SessionID = "sess-a"
		r.StartedAt = day
	}); err != nil {
		t.Fatal(err)
	}
	at := day.Add(2 * time.Minute).Format(time.RFC3339Nano)
	writeRunJournal(t, root, run.ID, []map[string]any{
		{"kind": "message", "role": "assistant", "message_id": "m-other", "text": "assistant reply"},
		{"kind": "message", "role": "user", "message_id": "m-seen", "at": at, "text": "收到同伴消息"},
	})
	k := &kit{proj: p, srv: api.New(p.Store, nil, root, p.CaseDir)}
	h := &hub{}
	records := []ioa.Record{
		messageRecord(1, "m-seen", day.Add(time.Minute).Format(time.RFC3339Nano), "sess-b", "sess-a", "请核对"),
		messageRecord(2, "m-unseen", day.Add(time.Minute).Format(time.RFC3339Nano), "sess-b", "sess-a", "还在排队"),
	}
	conv := h.projectIOAConversation(k, records)
	byID := map[string]projectedMessage{}
	for _, m := range conv.Messages {
		byID[m.IOAMessageID] = m
	}
	seen := byID["m-seen"]
	if seen.SendRunID != run.ID || seen.HostReceipt == nil || seen.HostReceipt.Status != hostReceiptReceived ||
		seen.HostReceipt.RunID != run.ID || seen.HostReceipt.At != at {
		t.Fatalf("m-seen host receipt = %+v / send run %q", seen.HostReceipt, seen.SendRunID)
	}
	if !strings.Contains(seen.HostReceipt.Detail, "不证明模型已读") {
		t.Fatalf("host receipt must not claim the model read it: %q", seen.HostReceipt.Detail)
	}
	unseen := byID["m-unseen"]
	if unseen.HostReceipt == nil || unseen.HostReceipt.Status != hostReceiptNotFound || unseen.HostReceipt.At != "" {
		t.Fatalf("m-unseen host receipt = %+v", unseen.HostReceipt)
	}
	if byID["m-seen"].InputCheck == nil || byID["m-seen"].InputCheck.Status != inputCheckInsufficient {
		t.Fatalf("a session-addressed message still cannot claim entered_input: %+v", byID["m-seen"].InputCheck)
	}
	// The assistant echo and the unrelated ID must not count as receipt.
	writeRunJournal(t, root, run.ID, []map[string]any{
		{"kind": "message", "role": "assistant", "message_id": "m-unseen", "text": "assistant echo"},
		{"kind": "message", "role": "user", "message_id": "m-other", "text": "other user message"},
	})
	again := h.projectIOAConversation(k, records)
	for _, m := range again.Messages {
		if m.HostReceipt != nil && m.HostReceipt.Status == hostReceiptReceived {
			t.Fatalf("assistant echo or another id was counted as receipt: %+v", m.HostReceipt)
		}
	}
}

func TestMessageToAnIntentThatNeverRanStaysDeliverableAndIsInjected(t *testing.T) {
	root := t.TempDir()
	mgr, err := project.Open(filepath.Join(root, "projects"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := mgr.Create("idle-target", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Store.Close() })
	srv := api.New(p.Store, nil, root, p.CaseDir)
	sender, err := p.Store.CreateIntent(model.Intent{Title: "发送意图"})
	if err != nil {
		t.Fatal(err)
	}
	target, err := p.Store.CreateIntent(model.Intent{Title: "从未运行的收件意图"})
	if err != nil {
		t.Fatal(err)
	}
	writeSessionMarker(t, p.CaseDir, sender.ID, "sess-sender")
	rec := messageRecord(1, "m-idle-target", "2026-12-03T10:00:00Z", "sess-sender",
		intentSentinelPrefix+target.ID, "发给从未运行过的意图")
	writeIOARecords(t, root, []ioa.Record{rec})
	obs, err := ioa.NewObserver(ioa.New("http://127.0.0.1:1", "", "local"), filepath.Join(root, "ioa"))
	if err != nil {
		t.Fatal(err)
	}
	h := &hub{cfg: hubConfig{IOA: obs}}
	k := &kit{proj: p, srv: srv}
	conv := h.projectIOAConversation(k, []ioa.Record{rec})
	if len(conv.Messages) != 1 {
		t.Fatalf("projected %d messages, want 1: %+v", len(conv.Messages), conv.Messages)
	}
	m := conv.Messages[0]
	if m.Status == "undelivered" || m.To != collab.ParticipantID(target.ID) {
		t.Fatalf("idle-target message resolved to %q / status %q, want %q saved",
			m.To, m.Status, collab.ParticipantID(target.ID))
	}
	if _, _, dead := h.undeliveredNativeSender(rec); dead {
		t.Fatal("a message to a registered-but-never-run intent was judged undelivered")
	}
	got, err := h.nativeInbox(k, collab.ParticipantID(target.ID), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].IOAMessageID != "m-idle-target" {
		t.Fatalf("native inbox for the never-run intent = %+v, want the saved message", got)
	}
}
