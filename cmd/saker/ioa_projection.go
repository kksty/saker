package main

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

type projectedParticipant struct {
	ID         string `json:"id"`
	Kind       string `json:"kind"`
	IntentID   string `json:"intent_id,omitempty"`
	Title      string `json:"title"`
	Session    string `json:"session,omitempty"`
	RunID      string `json:"run_id,omitempty"`
	Generation int    `json:"generation,omitempty"`
}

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
	Interrupt    bool     `json:"interrupt,omitempty"`
	Chain        []string `json:"chain,omitempty"`
	Status       string   `json:"status"`
	Replied      bool     `json:"replied,omitempty"`

	TargetAddress string               `json:"target_address,omitempty"`
	TargetTaskID  string               `json:"target_task_id,omitempty"`
	SendRunID     string               `json:"send_run_id,omitempty"`
	NextRunID     string               `json:"next_run_id,omitempty"`
	InputCheck    *projectedInputCheck `json:"input_check,omitempty"`
}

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
	intents := k.srv.Store.ListIntents()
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
			continue
		default:
			add(run.SessionID, projectedParticipant{
				ID: collab.ParticipantID(run.IntentID), Kind: "intent", IntentID: run.IntentID,
				Title: titles[run.IntentID], RunID: run.ID,
			})
		}
	}
	if run, live := liveCommanderRun(k); live {
		if sess, ok := aopexec.ReadSessionForRun(k.srv.CommanderDir(), run.ID); ok {
			add(sess.Session, projectedParticipant{ID: collab.CommanderID, Kind: "commander", Title: "指挥官"})
		}
	}
	for _, in := range intents {
		run, ok := k.srv.Store.GetRun(in.RunID)
		if !ok {
			continue
		}
		if sess, ok := aopexec.ReadSessionForRun(filepath.Join(k.srv.CaseRoot, in.ID), run.ID); ok {
			add(sess.Session, projectedParticipant{
				ID: collab.ParticipantID(in.ID), Kind: "intent", IntentID: in.ID,
				Title: in.Title, RunID: run.ID, Generation: run.Generation,
			})
		}
	}
	return out
}

func projectMessages(k *kit, records []ioa.Record) []projectedMessage {
	return projectMessagesScoped(k, records, nil)
}

func projectMessagesScoped(k *kit, records []ioa.Record, undelivered map[string]bool) []projectedMessage {
	bySession := projectParticipants(k)
	byID := projectParticipantIDs(k, bySession)
	projectID := ""
	if k != nil && k.proj != nil {
		projectID = k.proj.ID
	}
	replied := make(map[string]bool)
	ioaToEvent := make(map[string]string, len(records))
	for _, rec := range records {
		if rec.Envelope != nil && rec.Envelope.ID != "" {
			ioaToEvent[rec.IOAMessageID] = rec.Envelope.ID
		}
		if rec.Refs == nil {
			continue
		}
		for _, id := range rec.Refs.Messages {
			replied[id] = true
		}
	}
	appID := func(id string) string {
		id = strings.TrimSpace(id)
		if event := ioaToEvent[id]; event != "" {
			return event
		}
		return id
	}
	out := make([]projectedMessage, 0)
	for _, rec := range records {
		if rec.Error != "" || rec.Envelope == nil {
			continue
		}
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
		pm.Interrupt = rec.Envelope.Interrupt
		pm.Chain = append([]string(nil), rec.Envelope.Chain...)
		if quoted, ok := rec.Content["in_reply_to"].(string); ok {
			pm.QuotedID = appID(quoted)
		}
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
			pm.ToAddress = strings.TrimSpace(rec.Envelope.Target.SessionID)
			if undelivered[rec.Key()] {
				pm.Status = "undelivered"
			}
		}
		if rec.Refs != nil && len(rec.Refs.Messages) > 0 {
			pm.RefsMessages = append([]string(nil), rec.Refs.Messages...)
			if pm.QuotedID == "" {
				pm.InReplyTo = appID(rec.Refs.Messages[0])
			}
		}
		if pm.QuotedID != "" {
			pm.InReplyTo = pm.QuotedID
		}
		pm.Replied = replied[rec.IOAMessageID]
		if pm.To != "" && sessionLiveAt(k, rec.Envelope.Target.SessionID, rec.CreatedAt) {
			pm.Status = "delivered"
		}
		out = append(out, pm)
	}
	return out
}

func projectSource(bySession, byID map[string]projectedParticipant, projectID string, rec ioa.Record) (projectedParticipant, bool) {
	if from, ok := bySession[rec.Envelope.Source.SessionID]; ok {
		return from, true
	}
	if from, ok := sentinelParticipant(byID, projectID, rec.Envelope.Source.SessionID); ok {
		return from, true
	}
	if id := senderAttribution(rec.Content); id != "" {
		if from, ok := byID[id]; ok {
			return from, projectUniqueParticipant(from)
		}
	}
	return projectedParticipant{}, false
}

func projectTarget(bySession, byID map[string]projectedParticipant, projectID string, target ioa.Address) (projectedParticipant, bool, bool) {
	if p, ok := bySession[target.SessionID]; ok {
		return p, true, true
	}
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

func projectUniqueParticipant(p projectedParticipant) bool {
	return p.Kind == "intent"
}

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
	if _, exists := out[collab.CommanderID]; !exists {
		out[collab.CommanderID] = projectedParticipant{ID: collab.CommanderID, Kind: "commander", Title: "指挥官"}
	}
	if _, exists := out[model.NoticeSenderID]; !exists {
		out[model.NoticeSenderID] = projectedParticipant{ID: model.NoticeSenderID, Kind: "notice", Title: "账本机械通知"}
	}
	return out
}

func senderAttribution(content map[string]any) string {
	from, _ := content["saker_from"].(string)
	return strings.TrimSpace(from)
}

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

func sessionLiveAt(k *kit, session, createdAt string) bool {
	_, ok := sessionRunAt(k, session, createdAt)
	return ok
}

const (
	inputCheckEntered       = "entered_input"
	inputCheckAddressed     = "addressed_not_shown"
	inputCheckMissing       = "input_missing"
	inputCheckRecordMissing = "input_record_missing"
	inputCheckAttribution   = "attribution_unknown"
	inputCheckInsufficient  = "insufficient"
)

type projectedInputCheck struct {
	Status      string   `json:"status"`
	Detail      string   `json:"detail,omitempty"`
	RunID       string   `json:"run_id,omitempty"`
	CheckedRuns []string `json:"checked_runs,omitempty"`
	Scanned     int      `json:"scanned,omitempty"`
	Carried     int      `json:"carried,omitempty"`
}

const inputCheckCheckedLimit = 10

const inputCheckScanLimit = 20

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

type runInputRecord struct {
	tokens map[string]struct{}
	ok     bool
}

const messageTokenTrimCutset = " \t\r\n.,;:()[]<>\"'`，。；：、（）【】《》"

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
