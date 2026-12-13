package main

// Projection of the hub's IOA observations onto this project's participants.
//
// IOA owns the transport record: message id, sender node, content and refs. The
// harness v1 envelope adds the session addresses (source/target) and the stable
// event id. This file turns those records into the project-facing view the
// console and (later) the prompt delivery path read: who spoke to whom, the
// text, the reply edge (refs.messages), and whether the target session was live
// when the record was created.
//
// It is read-only: no project state is written and no message is sent or acked.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/kksty/saker/internal/aopexec"
	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/ioa"
	"github.com/kksty/saker/internal/model"
)

// projectedParticipant is one addressable project participant. A session id is
// opaque on the wire, so every projection goes through this map: a session that
// is not in it must stay unlabelled rather than being guessed to be a person.
type projectedParticipant struct {
	ID         string `json:"id"`
	Kind       string `json:"kind"` // commander|intent
	IntentID   string `json:"intent_id,omitempty"`
	Title      string `json:"title"`
	Session    string `json:"session,omitempty"`
	RunID      string `json:"run_id,omitempty"`
	Generation int    `json:"generation,omitempty"`
}

// projectedMessage is one direct IOA message as this project reads it.
//
// Status is the delivery position the control plane can prove:
//   - saved: the record is in IOA but the target session was not live when it
//     was created, so the harness could not hand it to a session;
//   - delivered: the target session had a live run when the record was created,
//     which is when the harness IOA extension hands a targeted message to that
//     session's inbox;
//   - undelivered: the console layer only (projectIOAConversation). The target
//     address resolves in no project of this instance and the source belongs to
//     one, so the record provably reached nobody's inbox here.
//
// ToAddress carries the raw target session id of a row whose target never
// resolved to a participant. It is display data (the console used to show an
// unlabelled blank), not attribution: the address may be another project's.
//
// Kind is the message semantics the sender declared (question/result/notice/…).
// It is separate from content_type: that names a protocol body (for example a
// checkpoint), while kind describes how the record reads as a message.
//
// Replied is separate because a reply never changes the original record; the
// edge is the later message's refs.messages.
type projectedMessage struct {
	SenderNode   string   `json:"sender_node,omitempty"`
	IOAMessageID string   `json:"ioa_message_id"`
	EventID      string   `json:"event_id,omitempty"`
	From         string   `json:"from,omitempty"`
	FromTitle    string   `json:"from_title,omitempty"`
	To           string   `json:"to,omitempty"`
	ToTitle      string   `json:"to_title,omitempty"`
	ToAddress    string   `json:"to_address,omitempty"`
	Kind         string   `json:"kind,omitempty"`
	Text         string   `json:"text,omitempty"`
	ContentType  string   `json:"content_type,omitempty"`
	FactRefs     []string `json:"fact_refs,omitempty"`
	CreatedAt    string   `json:"created_at,omitempty"`
	RefsMessages []string `json:"refs_messages,omitempty"`
	InReplyTo    string   `json:"in_reply_to,omitempty"`
	QuotedID     string   `json:"quoted_id,omitempty"`
	Status       string   `json:"status"`
	Replied      bool     `json:"replied,omitempty"`

	// The console's message detail shows the address the sender actually wrote
	// next to the participant it resolved to, and the run situation around the
	// send. These are read-only display columns: delivery is still decided where
	// the record is written, and none of them changes IOA, the cursor or the
	// ledger.
	//
	// TargetAddress is the raw envelope target address before participant
	// resolution (a run session, a participant id, a project sentinel or a task
	// id carrier). TargetTaskID is the companion task id when one was set.
	TargetAddress string `json:"target_address,omitempty"`
	TargetTaskID  string `json:"target_task_id,omitempty"`
	// SendRunID is the run whose session was live when the record was created.
	// Empty means no run was live at send time, so the harness could not hand the
	// record to a session and it waited in IOA.
	SendRunID string `json:"send_run_id,omitempty"`
	// NextRunID is the first run of the resolved recipient that started after
	// the record was created. Empty means no run has started since.
	NextRunID string `json:"next_run_id,omitempty"`
	// InputCheck is the read-only cross-check of the recipient's run input
	// records. Nil when the console path did not compute it (the prompt inbox
	// path, which must stay cheap).
	InputCheck *projectedInputCheck `json:"input_check,omitempty"`
}

// projectParticipants maps every session this project owns to its participant.
// Current sessions come from the case's session marker (the same file the
// dispatcher writes), historical sessions from run rows so bootstrap/recovery
// records still attribute after a session rotation or a restart.
func projectParticipants(k *kit) map[string]projectedParticipant {
	if k == nil || k.srv == nil || k.srv.Store == nil {
		return nil
	}
	out := make(map[string]projectedParticipant)
	add := func(session string, p projectedParticipant) {
		session = strings.TrimSpace(session)
		if session == "" {
			return
		}
		if _, exists := out[session]; exists {
			return
		}
		p.Session = session
		out[session] = p
	}
	if sess, ok := aopexec.ReadSession(k.srv.CommanderDir()); ok {
		add(sess.Session, projectedParticipant{ID: collab.CommanderID, Kind: "commander", Title: "指挥官"})
	}
	intents := k.srv.Store.ListIntents()
	for _, in := range intents {
		if sess, ok := aopexec.ReadSession(filepath.Join(k.srv.CaseRoot, in.ID)); ok {
			add(sess.Session, projectedParticipant{
				ID: collab.ParticipantID(in.ID), Kind: "intent", IntentID: in.ID,
				Title: in.Title, RunID: in.RunID, Generation: in.Attempts,
			})
		}
	}
	titles := make(map[string]string, len(intents))
	for _, in := range intents {
		titles[in.ID] = in.Title
	}
	for _, run := range k.srv.Store.Runs() {
		if run.SessionID == "" {
			continue
		}
		switch {
		case run.Purpose == "commander":
			add(run.SessionID, projectedParticipant{ID: collab.CommanderID, Kind: "commander", Title: "指挥官"})
		case run.Purpose != "":
			// Report/verifier runs are operator-side support work: no participant.
			continue
		default:
			add(run.SessionID, projectedParticipant{
				ID: collab.ParticipantID(run.IntentID), Kind: "intent", IntentID: run.IntentID,
				Title: titles[run.IntentID], RunID: run.ID,
			})
		}
	}
	return out
}

// projectMessages renders the direct IOA messages of this project. It reads only
// what the observer recorded; envelope-less or rejected records stay out (they
// are visible in the raw observation list). Order is the observation order.
//
// The observation log is shared by every project, and a record carries no
// project id. Membership therefore has to come from an address only one project
// can own: a real session (or a historical run's session), a project-scoped
// sentinel, a task id, or an intent participant id (both are globally unique).
// commander, operator and ledger are the same participant ids in every project:
// they may label one side of a row but never prove that the record belongs here.
// A record with no project-owned address stays out of this project and remains
// visible in the instance-wide raw view.
func projectMessages(k *kit, records []ioa.Record) []projectedMessage {
	return projectMessagesScoped(k, records, nil)
}

// projectMessagesScoped is projectMessages with the instance-wide undeliverable
// set the console layer computes (hub.undeliveredNativeKeys). The per-project
// readers (native inbox, reply lookup) pass nil: for them a row whose target
// never resolved here stays "saved" with a blank recipient, because the address
// may be another project's session and only the console path can afford the
// cross-project judgment. The set is keyed by record key, and a flagged row
// keeps its raw address in ToAddress while its status says the record provably
// reached nobody here.
func projectMessagesScoped(k *kit, records []ioa.Record, undelivered map[string]bool) []projectedMessage {
	bySession := projectParticipants(k)
	byID := projectParticipantIDs(k, bySession)
	projectID := ""
	if k != nil && k.proj != nil {
		projectID = k.proj.ID
	}
	replied := make(map[string]bool)
	for _, rec := range records {
		if rec.Refs == nil {
			continue
		}
		for _, id := range rec.Refs.Messages {
			replied[id] = true
		}
	}
	out := make([]projectedMessage, 0)
	for _, rec := range records {
		if rec.Error != "" || rec.Envelope == nil {
			continue
		}
		// A v1 message and a task.result are both records a recipient reads. The
		// result event carries the delegation chain but has the same text body;
		// omitting it made an offline `kind=result` invisible to the next prompt.
		if rec.Envelope.Event != ioa.EventMessage && rec.Envelope.Event != ioa.EventTaskResult {
			continue
		}
		pm := projectedMessage{
			SenderNode:   rec.Sender,
			IOAMessageID: rec.IOAMessageID,
			EventID:      rec.Envelope.ID,
			CreatedAt:    rec.CreatedAt,
			Text:         messageText(rec.Content),
			Status:       "saved",
		}
		if pm.Text == "" {
			continue
		}
		if ct, ok := rec.Content["content_type"].(string); ok {
			pm.ContentType = strings.TrimSpace(ct)
		}
		if kind, ok := rec.Content["kind"].(string); ok {
			pm.Kind = strings.TrimSpace(kind)
		}
		if pm.Kind == "" && rec.Envelope.Event == ioa.EventTaskResult {
			pm.Kind = "result"
		}
		pm.FactRefs = contentStrings(rec.Content, "facts")
		if quoted, ok := rec.Content["in_reply_to"].(string); ok {
			pm.QuotedID = strings.TrimSpace(quoted)
		}
		// The raw address travels before resolution: the console must be able to
		// show "原始地址 → 解析出的参与者" side by side.
		pm.TargetAddress = strings.TrimSpace(rec.Envelope.Target.SessionID)
		pm.TargetTaskID = strings.TrimSpace(rec.Envelope.Target.TaskID)
		sendRun, live := sessionRunAt(k, rec.Envelope.Target.SessionID, rec.CreatedAt)
		if live {
			pm.SendRunID = sendRun.ID
		}
		from, fromOwned := projectSource(bySession, byID, projectID, rec)
		to, toResolved, toOwned := projectTarget(bySession, byID, projectID, rec.Envelope.Target)
		if !fromOwned && !toOwned {
			continue
		}
		if from.ID != "" {
			pm.From, pm.FromTitle = from.ID, from.Title
		}
		if toResolved {
			pm.To, pm.ToTitle = to.ID, to.Title
		} else {
			// The raw target address instead of an unlabelled blank. Whether the
			// record is a dead letter is the instance-wide judgment; this
			// project's view keeps the delivery status it can prove.
			pm.ToAddress = strings.TrimSpace(rec.Envelope.Target.SessionID)
			if undelivered[rec.Key()] {
				pm.Status = "undelivered"
			}
		}
		if rec.Refs != nil && len(rec.Refs.Messages) > 0 {
			pm.RefsMessages = append([]string(nil), rec.Refs.Messages...)
			pm.InReplyTo = rec.Refs.Messages[0]
		}
		pm.Replied = replied[rec.IOAMessageID]
		if pm.To != "" && sessionLiveAt(k, rec.Envelope.Target.SessionID, rec.CreatedAt) {
			pm.Status = "delivered"
		}
		out = append(out, pm)
	}
	return out
}

// projectSource resolves the envelope source and reports whether that address
// belongs to this project. A Saker-proxied record carries the sender
// participant's sentinel as the source, so a reply can target that participant
// instead of the IOA node; that attribution wins over the content's display
// field. A message sent through Saker without a live source session only has
// saker_from, which labels the row but scopes it only when the id is unique to
// one project.
func projectSource(bySession, byID map[string]projectedParticipant, projectID string, rec ioa.Record) (projectedParticipant, bool) {
	if from, ok := bySession[rec.Envelope.Source.SessionID]; ok {
		return from, true
	}
	if from, ok := sentinelParticipant(byID, projectID, rec.Envelope.Source.SessionID); ok {
		return from, true
	}
	if id := senderAttribution(rec.Content); id != "" {
		// Only a known participant is labelled; an unfamiliar id stays
		// unlabelled rather than guessed.
		if from, ok := byID[id]; ok {
			return from, projectUniqueParticipant(from)
		}
	}
	return projectedParticipant{}, false
}

// projectTarget resolves the envelope target and reports whether that address
// belongs to this project. A live or historical session wins, then the stable
// sentinel a Saker-proxied message uses when the target has no session (the
// project-scoped commander/operator sentinels, or saker:intent:<id>), then the
// task id an intent-addressed record names. The order matters: a session id is
// always authoritative, the sentinel and task id are fallbacks that cannot be
// confused with one. A bare participant id still resolves for display, but
// commander/operator/ledger are roles shared by every project, so they do not
// prove membership; only an intent's globally unique id does.
func projectTarget(bySession, byID map[string]projectedParticipant, projectID string, target ioa.Address) (projectedParticipant, bool, bool) {
	if p, ok := bySession[target.SessionID]; ok {
		return p, true, true
	}
	// A participant id is a stable address the collaboration surface exposes,
	// and native `ioa send` may address it directly instead of a run session.
	// It is not a live session, so the row stays "saved" and the native inbox
	// hands it to that participant's next run. Without this fallback such a
	// message projected as an unlabelled target and never reached the inbox.
	if p, ok := byID[strings.TrimSpace(target.SessionID)]; ok {
		return p, true, projectUniqueParticipant(p)
	}
	if p, ok := sentinelParticipant(byID, projectID, target.SessionID); ok {
		return p, true, true
	}
	if target.TaskID != "" {
		if p, ok := byID[collab.ParticipantID(target.TaskID)]; ok {
			return p, true, projectUniqueParticipant(p)
		}
	}
	return projectedParticipant{}, false, false
}

// projectUniqueParticipant reports whether a participant id names one project's
// participant. Intent ids are globally unique; the commander, operator and
// ledger ids are shared constants that exist in every project, so a record
// resolved only through one of them cannot be attributed to this project.
func projectUniqueParticipant(p projectedParticipant) bool {
	return p.Kind == "intent"
}

// sentinelParticipant resolves the session placeholders Saker uses when the
// target participant has no live session. They are not real sessions, so the
// harness cannot deliver to them; the record stays saved for the native inbox.
// The commander and operator sentinels carry the project id because both
// participants exist in every project: an unscoped placeholder would make one
// project's mail resolve in every other project.
func sentinelParticipant(byID map[string]projectedParticipant, projectID, session string) (projectedParticipant, bool) {
	session = strings.TrimSpace(session)
	switch {
	case session == "":
		return projectedParticipant{}, false
	case strings.HasPrefix(session, commanderSentinelPrefix):
		if strings.TrimPrefix(session, commanderSentinelPrefix) != projectID {
			return projectedParticipant{}, false
		}
		p, ok := byID[collab.CommanderID]
		return p, ok
	case strings.HasPrefix(session, operatorSentinelPrefix):
		if strings.TrimPrefix(session, operatorSentinelPrefix) != projectID {
			return projectedParticipant{}, false
		}
		p, ok := byID[collab.OperatorID]
		return p, ok
	case strings.HasPrefix(session, intentSentinelPrefix):
		intentID := strings.TrimPrefix(session, intentSentinelPrefix)
		p, ok := byID[collab.ParticipantID(intentID)]
		return p, ok
	}
	return projectedParticipant{}, false
}

// projectParticipantIDs is the reverse lookup participant id → participant. The
// operator owns no session, so it is added explicitly; the commander and
// intents come from the same session/run history the session map uses, so a
// rotated-away session still attributes through its participant.
//
// Every intent in the ledger is added even when it has never had a session. The
// offline address Saker writes for a participant is the intent sentinel
// saker:intent:<id>; resolving it through the session map alone meant a message
// to an intent that had never run was judged undeliverable (bounced) and the
// intent's first run built its prompt before any session marker existed, so the
// saved messages were not injected at all. Participant ids are addressable in
// any state (docs/01 §2), so the roster is the ledger, not only observed
// sessions.
func projectParticipantIDs(k *kit, bySession map[string]projectedParticipant) map[string]projectedParticipant {
	out := make(map[string]projectedParticipant, len(bySession)+8)
	for _, p := range bySession {
		if _, exists := out[p.ID]; !exists {
			out[p.ID] = p
		}
	}
	if k != nil && k.proj != nil && k.proj.Store != nil {
		for _, in := range k.proj.Store.Snapshot().Intents {
			id := collab.ParticipantID(in.ID)
			if _, exists := out[id]; exists {
				continue
			}
			out[id] = projectedParticipant{ID: id, Kind: "intent", Title: in.Title}
		}
	}
	if _, exists := out[collab.OperatorID]; !exists {
		out[collab.OperatorID] = projectedParticipant{ID: collab.OperatorID, Kind: "operator", Title: "操作员"}
	}
	// The commander is a project participant even before its first round exists:
	// a sentinel record addressed to it must still resolve, or a message sent
	// before any commander run would be dropped from the next prompt. The title
	// is the generic one; a live/historical session overrides the same id.
	if _, exists := out[collab.CommanderID]; !exists {
		out[collab.CommanderID] = projectedParticipant{ID: collab.CommanderID, Kind: "commander", Title: "指挥官"}
	}
	// The mechanical ledger is not a person, but a fact notice the console reads
	// must still name its author instead of looking like an anonymous session.
	if _, exists := out[model.NoticeSenderID]; !exists {
		out[model.NoticeSenderID] = projectedParticipant{ID: model.NoticeSenderID, Kind: "notice", Title: "账本机械通知"}
	}
	return out
}

// senderAttribution reads the non-protocol sender field a Saker-proxied record
// carries in content. The harness delivers only content.text, so the field never
// reaches a model; it exists for the projection (and for the console, which has
// no other way to tell operator, commander and executor apart once the ledger
// message write is retired).
func senderAttribution(content map[string]any) string {
	from, _ := content["saker_from"].(string)
	return strings.TrimSpace(from)
}

// contentStrings reads one string-list content field written by Saker. The
// values are message content, so a malformed entry is dropped rather than
// turned into a fake id.
func contentStrings(content map[string]any, key string) []string {
	raw, ok := content[key].([]any)
	if !ok {
		if direct, ok := content[key].([]string); ok {
			out := make([]string, 0, len(direct))
			for _, value := range direct {
				if value = strings.TrimSpace(value); value != "" {
					out = append(out, value)
				}
			}
			if len(out) == 0 {
				return nil
			}
			return out
		}
		return nil
	}
	out := make([]string, 0, len(raw))
	for _, value := range raw {
		text, ok := value.(string)
		if !ok {
			continue
		}
		if text = strings.TrimSpace(text); text != "" {
			out = append(out, text)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// messageText is the readable body IOA carries in content.text. A protocol
// message without text (for example a checkpoint) keeps its content as JSON so
// the console can show the record instead of an empty row.
func messageText(content map[string]any) string {
	if text, ok := content["text"].(string); ok && strings.TrimSpace(text) != "" {
		return text
	}
	if len(content) == 0 {
		return ""
	}
	raw, err := json.Marshal(content)
	if err != nil {
		return ""
	}
	return string(raw)
}

// sessionRunAt reports the dispatched run that owned the session when the record
// was created. A live session is the one condition under which the harness IOA
// extension can hand a targeted message to that session's inbox; outside it the
// message stays in IOA for the next run. The run itself is returned because the
// console's message detail shows which run the message was delivered into.
func sessionRunAt(k *kit, session, createdAt string) (model.Run, bool) {
	session = strings.TrimSpace(session)
	if k == nil || k.srv == nil || k.srv.Store == nil || session == "" {
		return model.Run{}, false
	}
	at, err := time.Parse(time.RFC3339Nano, createdAt)
	if err != nil {
		return model.Run{}, false
	}
	for _, run := range k.srv.Store.Runs() {
		if run.SessionID != session || run.StartedAt.IsZero() || at.Before(run.StartedAt) {
			continue
		}
		if run.EndedAt == nil || !at.After(*run.EndedAt) {
			return run, true
		}
	}
	return model.Run{}, false
}

// sessionLiveAt reports whether the session was inside a dispatched run when the
// record was created.
func sessionLiveAt(k *kit, session, createdAt string) bool {
	_, ok := sessionRunAt(k, session, createdAt)
	return ok
}

// The input-record check is the console's read-only answer to "did this message
// reach a run's input?". It is a display column, never a delivery decision: it
// reads files and rows Saker already owns and writes nothing.
//
// The evidence levels are deliberately named apart:
//   - entered_input: the recipient's later run submitted input text that names
//     this message's identity (run journal kind=input, which is the text Saker
//     submitted to the host). This is stronger than the prompt cursor, but it is
//     still not proof the model read it: the host's model request is not part of
//     this projection.
//   - addressed_not_shown: the message resolved to a participant but no later
//     run exists (or its cursor has not passed it), so it waits in IOA.
//   - input_missing: later runs exist and their input records are readable, but
//     none names this message.
//   - input_record_missing: later runs exist but their input records are not
//     readable (missing journal or no input event), so "not found" cannot be
//     concluded.
//   - attribution_unknown: the raw address does not resolve to a participant.
//   - insufficient: the record lacks a parsable created_at, the recipient has no
//     model runs (the operator), or the record was live-delivered into an inbox,
//     where the model request evidence is outside this projection.
const (
	inputCheckEntered       = "entered_input"
	inputCheckAddressed     = "addressed_not_shown"
	inputCheckMissing       = "input_missing"
	inputCheckRecordMissing = "input_record_missing"
	inputCheckAttribution   = "attribution_unknown"
	inputCheckInsufficient  = "insufficient"
)

// projectedInputCheck is the display half of one message's input cross-check.
type projectedInputCheck struct {
	Status string `json:"status"`
	Detail string `json:"detail,omitempty"`
	// RunID is the run whose input record named the message (entered_input) or
	// the first later run that was checked.
	RunID string `json:"run_id,omitempty"`
	// CheckedRuns lists how far the check got: the later runs whose input
	// records were actually looked at.
	CheckedRuns []string `json:"checked_runs,omitempty"`
	// Scanned is the number of later runs actually opened. CheckedRuns is
	// capped for the row; when the list is shorter than this, the progress line
	// must use Scanned instead of under-reporting the scan.
	Scanned int `json:"scanned,omitempty"`
	// Carried is how many later runs' input text names the message; a repeated
	// carry is listed here instead of being folded into one "seen" flag.
	Carried int `json:"carried,omitempty"`
}

// inputCheckCheckedLimit bounds the run ids carried into the console row. A
// message can be replayed by many runs; the row says how far it checked.
const inputCheckCheckedLimit = 10

// inputCheckScanLimit bounds how many later runs' journals one message check
// opens. A message from an old engagement can have hundreds of later runs; the
// check reports the un-scanned remainder as insufficient rather than reading
// every journal on every console snapshot.
const inputCheckScanLimit = 20

// annotateMessageInputs fills TargetAddress-adjacent delivery columns and the
// input cross-check on the console projection. allMessages is the full projected
// list (for cursor positions); visible is the page that will be returned.
func annotateMessageInputs(k *kit, visible, allMessages []projectedMessage) []projectedMessage {
	if k == nil || k.srv == nil || len(visible) == 0 {
		return visible
	}
	positions := make(map[string]int, len(allMessages))
	for i, m := range allMessages {
		positions[m.IOAMessageID] = i
	}
	cursors := cursorPositions(k, allMessages, positions)
	runs := make(map[string][]model.Run)
	// noModelRuns marks recipients that have no model runs at all (the operator
	// and the mechanical notice sender). "No later run yet" is a different
	// answer: the message waits for a run. An address with no model runs can
	// never be confirmed by input records, so it must read 记录不足 instead of
	// claiming it is waiting for a run that will never exist.
	noModelRuns := make(map[string]bool)
	for _, m := range visible {
		if _, ok := runs[m.To]; ok || strings.TrimSpace(m.To) == "" {
			continue
		}
		if owned, ok := recipientRuns(k, m.To); ok {
			runs[m.To] = owned
		} else {
			runs[m.To] = nil
			noModelRuns[m.To] = true
		}
	}
	inputCache := make(map[string]runInputRecord)
	out := make([]projectedMessage, len(visible))
	copy(out, visible)
	for i := range out {
		m := out[i]
		if m.SendRunID != "" {
			// The send run's inbox delivery is the delivery event. The input
			// records of later runs do not replay that run's session history, so
			// this projection cannot say whether the model request carried it.
			next := firstRunAfter(runs[m.To], mustParseTime(m.CreatedAt))
			check := &projectedInputCheck{
				Status: inputCheckInsufficient,
				Detail: "发送时目标会话在运行，harness 已交给该会话收件箱；之后是否进入模型请求不在本投影的输入记录里",
			}
			if next.ID != "" {
				check.Detail += "。此后有新运行 " + next.ID + "，但归档输入只记录该运行自己的提示，不重放会话历史"
			}
			out[i].InputCheck = check
			out[i].NextRunID = next.ID
			continue
		}
		if noModelRuns[m.To] {
			out[i].InputCheck = &projectedInputCheck{
				Status: inputCheckInsufficient,
				Detail: "收件人不是模型执行者（例如操作员或机械通知地址），没有模型运行可核对输入记录：记录不足，不能据此判断是否送达或被看到",
			}
			continue
		}
		out[i].InputCheck, out[i].NextRunID = messageInputCheck(k, m, runs[m.To], positions, cursors, inputCache)
	}
	return out
}

// cursorPositions maps one participant's native-inbox cursor to its position in
// the projected order. The cursor only advances over saved rows that were
// actually rendered, so "message position < cursor position" means the section
// was constructed past it.
func cursorPositions(k *kit, all []projectedMessage, positions map[string]int) map[string]int {
	out := make(map[string]int)
	if k == nil || k.srv == nil || k.srv.Store == nil {
		return out
	}
	for _, m := range all {
		if _, done := out[m.To]; done || m.To == "" {
			continue
		}
		cursor := strings.TrimSpace(k.srv.Store.NativeInboxCursor(m.To))
		if cursor == "" {
			continue
		}
		if pos, ok := positions[cursor]; ok {
			out[m.To] = pos
		}
	}
	return out
}

// recipientRuns returns the model runs owned by one participant, oldest first.
// ok=false means the participant has no model runs at all (the operator and the
// mechanical ledger), which is a different answer from "no run after the send".
func recipientRuns(k *kit, participant string) ([]model.Run, bool) {
	if k == nil || k.srv == nil || k.srv.Store == nil || participant == "" {
		return nil, false
	}
	var out []model.Run
	switch {
	case participant == collab.CommanderID:
		for _, run := range k.srv.Store.Runs() {
			if run.Purpose == "commander" {
				out = append(out, run)
			}
		}
	case participant != collab.OperatorID && participant != model.NoticeSenderID:
		intentID, ok := collab.IntentIDFromParticipant(participant)
		if !ok {
			return nil, false
		}
		for _, run := range k.srv.Store.Runs() {
			if run.Purpose == "" && run.IntentID == intentID {
				out = append(out, run)
			}
		}
	default:
		return nil, false
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].StartedAt.Before(out[j].StartedAt) })
	return out, true
}

// firstRunAfter returns the first run that started after at, if any.
func firstRunAfter(runs []model.Run, at time.Time) model.Run {
	if at.IsZero() {
		return model.Run{}
	}
	for _, run := range runs {
		if run.StartedAt.After(at) {
			return run
		}
	}
	return model.Run{}
}

// runInputRecord is one run's submitted input as a whole-token set. ok=false
// means the journal exists but carries no model-input record, which is "record
// missing", not "searched and not found". Parsing the tokens once per run (and
// caching the record for the whole projection) keeps the per-message check to a
// few map lookups: before this, every (message × run) pair re-split the same
// journal text into fields.
type runInputRecord struct {
	tokens map[string]struct{}
	ok     bool
}

// messageTokenTrimCutset is the punctuation stripped from one whitespace
// token before it is compared with a message id. The token set and the matcher
// must trim the same set, or a cached token would stop matching the inline form.
const messageTokenTrimCutset = " \t\r\n.,;:()[]<>\"'`，。；：、（）【】《》"

// loadRunInput reads the run's own journal and returns the whole-token set of
// the prompts Saker submitted for it. The journal is the record the control
// plane keeps; the harness session history is not read here (and is
// deliberately not guessed from message text).
func loadRunInput(k *kit, run model.Run, cache map[string]runInputRecord) runInputRecord {
	if cached, ok := cache[run.ID]; ok {
		return cached
	}
	record := runInputRecord{}
	path := strings.TrimSpace(run.LogPath)
	if path == "" {
		path = filepath.Join(k.srv.DataDir, "runs", run.ID+".jsonl")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		cache[run.ID] = record
		return record
	}
	tokens := map[string]struct{}{}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var event struct {
			Kind string `json:"kind"`
			Text string `json:"text"`
		}
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			continue
		}
		if event.Kind != "input" || strings.TrimSpace(event.Text) == "" {
			continue
		}
		record.ok = true
		for _, token := range strings.Fields(event.Text) {
			if token = strings.Trim(token, messageTokenTrimCutset); token != "" {
				tokens[token] = struct{}{}
			}
		}
	}
	record.tokens = tokens
	cache[run.ID] = record
	return record
}

// tokensNameMessage reports whether one run's submitted input quotes the
// message's identity. The prompt renders the application identity as
// message_id=<id> and a reply target as a bare id; a whole-token check keeps
// "m1" from matching "m12". The transport id is checked too because an older
// prompt may have shown it instead of the application id.
func tokensNameMessage(tokens map[string]struct{}, ids ...string) bool {
	if len(tokens) == 0 {
		return false
	}
	for _, id := range ids {
		if id == "" {
			continue
		}
		if _, ok := tokens[id]; ok {
			return true
		}
		if _, ok := tokens["message_id="+id]; ok {
			return true
		}
		if _, ok := tokens["event_id="+id]; ok {
			return true
		}
	}
	return false
}

func mustParseTime(value string) time.Time {
	at, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(value))
	if err != nil {
		return time.Time{}
	}
	return at
}

// messageInputCheck answers the input-record question for one saved message with
// a resolved participant. It reports what was checked, not a conclusion beyond
// the evidence.
func messageInputCheck(
	k *kit,
	m projectedMessage,
	runs []model.Run,
	positions map[string]int,
	cursors map[string]int,
	cache map[string]runInputRecord,
) (*projectedInputCheck, string) {
	if strings.TrimSpace(m.To) == "" {
		detail := "收件地址不是本项目可解析的参与者"
		if m.Status == "undelivered" {
			detail = "收件地址在本实例任何项目都解析不出参与者，没有进入任何收件箱；只保留原始地址"
		} else if m.ToAddress != "" {
			detail = "原始地址 " + m.ToAddress + " 未解析到本项目参与者，无法确定归属"
		}
		return &projectedInputCheck{Status: inputCheckAttribution, Detail: detail}, ""
	}
	at := mustParseTime(m.CreatedAt)
	if at.IsZero() {
		return &projectedInputCheck{Status: inputCheckInsufficient,
			Detail: "消息创建时间缺失或不可解析，无法对照发送前后的运行"}, ""
	}
	next := firstRunAfter(runs, at)
	if next.ID == "" {
		return &projectedInputCheck{
			Status: inputCheckAddressed,
			Detail: "已定址到 " + m.To + "；此后还没有新的运行，消息留在 IOA 等下一次运行注入",
		}, ""
	}
	var checked, missing []string
	carried := 0
	firstCarried := ""
	scanned := 0
	truncated := false
	for _, run := range runs {
		if !run.StartedAt.After(at) {
			continue
		}
		if scanned >= inputCheckScanLimit {
			truncated = true
			break
		}
		scanned++
		record := loadRunInput(k, run, cache)
		if len(checked) < inputCheckCheckedLimit {
			checked = append(checked, run.ID)
		}
		if !record.ok {
			missing = append(missing, run.ID)
			continue
		}
		if tokensNameMessage(record.tokens, m.EventID, m.IOAMessageID) {
			carried++
			if firstCarried == "" {
				firstCarried = run.ID
			}
		}
	}
	if firstCarried != "" {
		return &projectedInputCheck{
			Status:      inputCheckEntered,
			Detail:      "已进入运行输入：运行日志 kind=input 的提示文本引用了这条消息（Saker 提交给宿主的输入；宿主的模型请求记录不在本投影里，不能据此断言模型已读）",
			RunID:       firstCarried,
			CheckedRuns: checked,
			Scanned:     scanned,
			Carried:     carried,
		}, next.ID
	}
	if len(missing) > 0 {
		return &projectedInputCheck{
			Status:      inputCheckRecordMissing,
			Detail:      "有后续运行，但其输入记录缺失（运行日志缺失或没有 kind=input 记录）：" + strings.Join(missing, "、") + "；不能断定消息没有进入请求",
			CheckedRuns: checked,
			Scanned:     scanned,
		}, next.ID
	}
	if truncated {
		return &projectedInputCheck{
			Status: inputCheckInsufficient,
			Detail: fmt.Sprintf("后续运行较多，已查前 %d 个运行的输入记录仍未找到这条消息，其余运行未核对；不能据此断言它没有进入请求",
				scanned),
			CheckedRuns: checked,
			Scanned:     scanned,
		}, next.ID
	}
	// Every checked later run has a readable input record and none names the
	// message. The cursor tells us whether a construction ever covered the row,
	// which separates "addressed but not shown yet" from "the input record does
	// not contain it".
	if pos, ok := positions[m.IOAMessageID]; ok {
		if cursor, has := cursors[m.To]; has && pos >= cursor {
			return &projectedInputCheck{
				Status:      inputCheckAddressed,
				Detail:      "已定址但游标尚未越过这条消息（后续运行的输入记录没有带上它，可能受条数或字节上限限制）：尚未展示，等下一次运行",
				RunID:       next.ID,
				CheckedRuns: checked,
				Scanned:     scanned,
			}, next.ID
		}
	}
	detail := "有后续运行（已查看输入记录），没有找到这条消息的标识；只按标识核对，不用相同正文推断命中"
	if pos, ok := positions[m.IOAMessageID]; ok {
		if cursor, has := cursors[m.To]; has && pos < cursor {
			detail = "游标已越过这条消息，但在可读的输入记录里没有找到它的标识；可能是归档缺失或输入未包含它"
		}
	}
	return &projectedInputCheck{
		Status:      inputCheckMissing,
		Detail:      detail,
		RunID:       next.ID,
		CheckedRuns: checked,
		Scanned:     scanned,
	}, next.ID
}
