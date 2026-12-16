package main

// The console's message detail must line up four things a reader needs to judge
// whether a message was acted on (docs/03 §9.5 / docs/05 §3):
//
//   - the raw address the sender wrote, next to the participant it resolved to;
//   - the run that was live at the send (the only condition under which the
//     harness could hand the record to an inbox);
//   - the first run of the recipient that started afterwards;
//   - the input-record cross-check, with the step it got to: the message entered
//     a submitted input, it waits for a later run, later runs exist but their
//     input records are missing, they are readable and do not name it, or the
//     address/record is not enough to tell.
//
// The same synthetic sentence is sent once to a run session address and once to
// the participant address: the session address is only live for that run, while
// the participant address waits for the next run. Both must be readable from the
// same detail row without guessing from the text.
//
// The check is read-only, uses the run journal (Saker's submitted input text) and
// never changes delivery, the ledger or the IOA record.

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

// messageRecord is one synthetic v1 message.
func messageRecord(seq int64, id, at, from, to, text string) ioa.Record {
	return ioa.Record{
		Seq: seq, IOAMessageID: id, CreatedAt: at,
		Envelope: &ioa.Envelope{Version: 1, Event: ioa.EventMessage, ID: "e-" + id,
			Source: ioa.Address{SessionID: from}, Target: ioa.Address{SessionID: to}},
		Content: map[string]any{"text": text},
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

	// The next run of A names m-entered by its application identity, which is what
	// the prompt renders. The injected event and a tool event ride along so the
	// scan is exercised on a real-shaped journal.
	writeRunJournal(t, root, runNext, []map[string]any{
		{"kind": "injected", "source": "message", "prompt_section": "native_inbox", "bytes": 120},
		{"kind": "input", "text": "## 未读消息（IOA）\n- [IOA 消息] from=pt_in_b message_id=e-m-entered\n  请复核这条"},
		{"kind": "tool_call", "tool": "bash", "text": "ls"},
	})
	// A readable journal with no model-input record at all.
	writeRunJournal(t, root, runNoJournal, []map[string]any{{"kind": "tool_call", "tool": "bash", "text": "ls"}})
	writeRunJournal(t, root, runBClean, []map[string]any{{"kind": "input", "text": "只带本轮任务书，没有引用任何消息"}})

	at := func(h, m int) string {
		return day.Add(time.Duration(h)*time.Hour + time.Duration(m)*time.Minute).Format(time.RFC3339Nano)
	}
	records := []ioa.Record{
		// Same sentence to a live run session: delivered into that run's inbox.
		messageRecord(1, "m-live", at(10, 2), "sess-a", "sess-live", "同一句话"),
		// Same sentence to the stable participant address: no live session, the
		// next run read it.
		messageRecord(2, "m-entered", at(10, 30), "sess-b", collab.ParticipantID(a.ID), "同一句话"),
		// A later run exists with a readable input record that does not name it.
		messageRecord(3, "m-clean", at(10, 40), "sess-a", collab.ParticipantID(b.ID), "这条没有进入输入"),
		// A later run exists but its journal has no model-input record.
		messageRecord(4, "m-record-missing", at(10, 33), "sess-b", collab.ParticipantID(a.ID), "日志里没有输入记录"),
		// Created after every run started: it waits for a run that does not exist.
		messageRecord(5, "m-waiting", at(12, 40), "sess-b", collab.ParticipantID(a.ID), "留给下一次运行"),
		// An address that resolves to no participant here.
		messageRecord(6, "m-unknown", at(10, 20), "sess-a", "sess-foreign", "地址解析不出来"),
		// The operator is a participant, but it has no model runs: no
		// input-record check can ever confirm this message. It must read
		// 记录不足, not "waiting for the next run".
		messageRecord(7, "m-operator", at(10, 15), "sess-a", collab.OperatorID, "发给操作员"),
	}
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
	if entered.InputCheck == nil || entered.InputCheck.Status != inputCheckEntered {
		t.Fatalf("m-entered input check = %+v", entered.InputCheck)
	}
	if entered.InputCheck.RunID != runNext || entered.InputCheck.Carried != 1 {
		t.Fatalf("m-entered input evidence = %+v", entered.InputCheck)
	}
	if len(entered.InputCheck.CheckedRuns) == 0 || entered.InputCheck.CheckedRuns[0] != runNext {
		t.Fatalf("m-entered checked runs = %v", entered.InputCheck.CheckedRuns)
	}
	// The two sends of the same sentence must be distinguishable without reading
	// the body: the session address was delivered live, the participant address
	// waited and the next run read it.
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

	// The prompt inbox and the console read the same projection: every saved row
	// the prompt path would inject has the same attribution and status here.
	// (The console only adds the instance-wide dead-letter judgment.)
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

	// Observation time is when the hub saw the record, not when it was sent and
	// certainly not when anyone read it. Changing it must not move any delivery
	// or input-record answer.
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

// A record without a parsable creation time cannot be ordered against runs; the
// console must say the record is insufficient rather than inventing a run.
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

// A message to an intent that has never had a session is still addressable: the
// offline address Saker writes is the intent sentinel, and the participant id
// exists as soon as the intent is registered (docs/01 §2: any state). Resolving
// only observed sessions made the first such message bounce as undelivered and
// kept it out of the intent's first prompt, because the prompt is built before
// the run's session marker is written.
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
	// The sender has a session; the target deliberately has no marker and no run.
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
