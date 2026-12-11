package api

// IOA-native mail that the harness could not deliver when it was created remains
// in IOA: the target session had no live run, so there was no inbox to hand it
// to. The hub projects those records back to the participant; this file renders
// a bounded prompt section on the participant's next run and advances a
// per-participant cursor so one record is never injected twice.
//
// The ledger keeps no copy of the body: IOA is the message store. This path
// writes only the cursor and the injection journal event, and it never changes
// an intent's status or dispatches a run — an ended or parked intent is not
// revived by a message; the next run that the control plane already decided to
// start simply carries the text.

import (
	"fmt"
	"log"
	"strings"

	"github.com/kksty/saker/internal/model"
)

// NativeMessage is one IOA-native message addressed to a participant, as the
// hub's projection supplies it. Status is "saved" for every row this path
// accepts (the record was created without a live target session); the field is
// carried because the projection owns the classification and the section text
// states the delivery position instead of implying a live handoff.
type NativeMessage struct {
	IOAMessageID string
	EventID      string
	From         string
	FromTitle    string
	To           string
	Kind         string
	Text         string
	CreatedAt    string
	InReplyTo    string
	ContentType  string
	FactRefs     []string
	Status       string
}

// nativeMessageByID asks the projection for one native record. It is the reply
// path's read: a message has no ledger row, so the id the prompt
// showed (an envelope event id) can only be resolved by the projection.
func (s *Server) nativeMessageByID(id string) (NativeMessage, bool) {
	id = strings.TrimSpace(id)
	if id == "" || s.NativeMessageLookup == nil {
		return NativeMessage{}, false
	}
	return s.NativeMessageLookup(id)
}

// nativeInboxSection appends the participant's saved IOA-native messages to the
// prompt that is starting now. It logs a cursor write failure instead of hiding
// it: the section was still injected (the message matters more than the
// bookkeeping), but a lost cursor replays the same mail on later runs.
func (s *Server) nativeInboxSection(participant, runID string) string {
	section, err := s.buildNativeInboxSection(participant, runID)
	if err != nil {
		log.Printf("run %s：IOA 原生未读消息注入失败（%s）：%v", runID, participant, err)
	}
	return section
}

// buildNativeInboxSection is the testable body of nativeInboxSection: it returns
// the rendered section and any read/cursor error together, because a section can
// be built while the cursor write fails.
//
// The section keeps the two-block structure: conversation first,
// then mechanical fact notices in their own bounded block, so a burst of record
// changes cannot crowd a peer question out of the prompt. Both kinds come from
// IOA now; the notice block only carries mechanical pointers.
func (s *Server) buildNativeInboxSection(participant, runID string) (string, error) {
	if s.NativeInbox == nil || participant == "" {
		return "", nil
	}
	after := s.Store.NativeInboxCursor(participant)
	msgs, err := s.NativeInbox(participant, after)
	if err != nil {
		return "", fmt.Errorf("读取参与者 %s 的 IOA 原生未读消息：%w", participant, err)
	}
	valid := make([]NativeMessage, 0, len(msgs))
	messagesTotal, noticesTotal := 0, 0
	for _, m := range msgs {
		if strings.TrimSpace(m.IOAMessageID) == "" || strings.TrimSpace(m.Text) == "" {
			continue
		}
		valid = append(valid, m)
		if nativeMessageIsNotice(m) {
			noticesTotal++
		} else {
			messagesTotal++
		}
	}
	// Render a contiguous prefix of the IOA order. A row that does not fit its
	// block's budget stops the prefix instead of being skipped: the cursor may
	// only advance over rows that were actually rendered, or a later run would
	// lose the skipped one.
	var shown, noticeShown []NativeMessage
	usedBytes, noticeBytes := 0, 0
	for _, m := range valid {
		if nativeMessageIsNotice(m) {
			if len(noticeShown) >= inboxNoticeLimit {
				break
			}
			line := formatNativeNoticeLine(m)
			if noticeBytes+len(line) > inboxNoticeBudget {
				break
			}
			noticeShown = append(noticeShown, m)
			noticeBytes += len(line)
			continue
		}
		if len(shown) >= inboxLimit {
			break
		}
		line := formatNativeInboxMessage(m)
		if usedBytes+len(line) > inboxByteBudget {
			break
		}
		shown = append(shown, m)
		usedBytes += len(line)
	}
	if len(shown) == 0 && len(noticeShown) == 0 {
		return "", nil
	}
	var b strings.Builder
	if len(shown) > 0 {
		b.WriteString("\n## 未读消息（IOA）\n")
		// What the rows are, and that they are not facts, is all the block
		// says. It used to add「也不构成新的授权」here and「也不授权执行」to
		// the notice block: the same authorization classification AGENTS.md §2
		// keeps out of prompt text, left behind when the brief and the skills
		// were cleaned. Whether anything authorizes work is the documents' and
		// the operator's to say, not a sentence next to a list of message ids.
		b.WriteString("以下为 IOA 原生消息：创建时目标会话没有活跃运行，harness 未投进收件箱，按本参与者游标在此注入一次；不是事实。\n")
		if messagesTotal > len(shown) {
			fmt.Fprintf(&b, "（按 IOA 顺序列 %d/%d 条，其余留在 IOA）\n", len(shown), messagesTotal)
		}
		for _, m := range shown {
			b.WriteString(formatNativeInboxMessage(m))
		}
	}
	if len(noticeShown) > 0 {
		b.WriteString("\n## 共享发现变化（机械通知）\n")
		b.WriteString("from=" + model.NoticeSenderID + " kind=" + model.NoticeKindFact + "：以下只是事实 ID 与记录版本的变化提示，不是事实正文、不是对话；按 ID 读取当前状态、版本与证据。\n")
		if noticesTotal > len(noticeShown) {
			fmt.Fprintf(&b, "（按 IOA 顺序列 %d/%d 条，其余留在 IOA）\n", len(noticeShown), noticesTotal)
		}
		for _, m := range noticeShown {
			b.WriteString("- " + formatNativeNoticeLine(m) + "\n")
		}
	}
	// Advance only after the section exists: the cursor and the rendered text
	// must describe the same set of rows, so a build that rendered nothing (or
	// failed to read the projection) leaves the cursor where it was. Carrying a
	// row is at-least-once: the cursor only advances over rendered rows.
	last := ""
	if len(shown) > 0 {
		last = shown[len(shown)-1].IOAMessageID
	}
	if len(noticeShown) > 0 {
		noticeLast := noticeShown[len(noticeShown)-1].IOAMessageID
		// The contiguous prefix guarantees the notice set ends at or after the
		// message set in IOA order only when both are prefixes of the same walk;
		// advance to the later of the two rendered endpoints.
		if last == "" || nativeRecordAfter(valid, noticeLast, last) {
			last = noticeLast
		}
	}
	if last == "" {
		return b.String(), nil
	}
	if err := s.Store.SetNativeInboxCursor(participant, last); err != nil {
		return b.String(), fmt.Errorf("推进参与者 %s 的 IOA 游标到 %s：%w", participant, last, err)
	}
	return b.String(), nil
}

// nativeRecordAfter reports whether id appears after prevID in IOA order.
func nativeRecordAfter(msgs []NativeMessage, id, prevID string) bool {
	seenPrev := false
	for _, m := range msgs {
		if m.IOAMessageID == prevID {
			seenPrev = true
			continue
		}
		if seenPrev && m.IOAMessageID == id {
			return true
		}
	}
	return false
}

// nativeMessageIsNotice reports whether one native record is a mechanical fact
// notice rather than conversation. The kind travels in content and the projection
// exposes it as Kind.
func nativeMessageIsNotice(m NativeMessage) bool {
	return strings.TrimSpace(m.Kind) == model.NoticeKindFact || strings.TrimSpace(m.ContentType) == "notice"
}

// formatNativeNoticeLine renders one fact notice as the pointer the receiving
// model reads: fact id, record version and coalescing count. The body is not the
// fact text and grants nothing.
func formatNativeNoticeLine(m NativeMessage) string {
	line := strings.TrimSpace(m.Text)
	if line == "" {
		line = strings.TrimSpace(m.EventID)
	}
	return line + " message_id=" + nativeMessageIdentity(m)
}

// nativeMessageIdentity is the id a receiving model should quote back: the
// application identity (the v1 envelope event id) when the sender set one, else
// the IOA transport id. A Saker-written record carries the application id it
// assigned as its event id, so a reply addressed to this id resolves through the
// projection; the transport id is an internal cursor/dedupe key, not a name.
func nativeMessageIdentity(m NativeMessage) string {
	if id := strings.TrimSpace(m.EventID); id != "" {
		return id
	}
	return m.IOAMessageID
}

// formatNativeInboxMessage renders one native message as a prompt bullet. The
// addressing travels in the text because IOA only carries a session target; the
// reply edge is stated on its own line because an id alone is unreadable in a
// compacted session. A sender outside this project's participant map is stated
// as unrecognised rather than dropped: the message is still readable, and the
// model can see the attribution is incomplete.
func formatNativeInboxMessage(m NativeMessage) string {
	from := strings.TrimSpace(m.From)
	if from == "" {
		from = "（未识别的会话）"
	}
	var b strings.Builder
	b.WriteString("- [IOA 消息] from=" + from)
	if title := strings.TrimSpace(m.FromTitle); title != "" {
		b.WriteString("（" + title + "）")
	}
	b.WriteString(" message_id=" + nativeMessageIdentity(m))
	if kind := strings.TrimSpace(m.Kind); kind != "" {
		b.WriteString(" kind=" + kind)
	}
	if ct := strings.TrimSpace(m.ContentType); ct != "" {
		b.WriteString(" content_type=" + ct)
	}
	if len(m.FactRefs) > 0 {
		b.WriteString(" facts=" + strings.Join(m.FactRefs, ","))
	}
	b.WriteString("\n")
	if m.InReplyTo != "" {
		b.WriteString("  回复 " + m.InReplyTo + "\n")
	}
	b.WriteString("  " + strings.ReplaceAll(strings.TrimSpace(m.Text), "\n", "\n  ") + "\n")
	return b.String()
}
