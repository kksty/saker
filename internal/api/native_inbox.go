package api

// IOA-native mail that was not handed to a session's inbox when it was created
// remains in IOA: its address was not a live run session, so there was no inbox
// to hand it to. The hub projects those records back to the participant; this
// file renders a bounded prompt section on the participant's next run and
// advances a per-participant cursor so one record is never injected twice.
//
// The ledger keeps no copy of the body: IOA is the message store. This path
// writes only the cursor and the injection journal event, and it never changes
// an intent's status or dispatches a run — an ended or parked intent is not
// revived by a message; the next run that the control plane already decided to
// start simply carries the text.

import (
	"fmt"
	"strings"

	"github.com/kksty/saker/internal/model"
)

// NativeMessage is one IOA-native message addressed to a participant, as the
// hub's projection supplies it. Status is "saved" for every row this path
// accepts (the record's address was not a live run session, so it stayed in IOA
// and waits for the participant's next run); the field is carried because the
// projection owns the classification and the section text states the delivery
// position instead of implying a live handoff.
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

// nativeInboxBuild is one construction of the startup section. The rendered
// string alone is not enough for the caller: it also has to know whether a
// conversation row was actually listed, because a queued non-notice message and
// one the prompt could read are different facts. Both counts of rows left
// unrendered are kept for the section text ("还有 N 条普通消息未展示") and are
// the same counts the cursor must not run past.
type nativeInboxBuild struct {
	Section           string
	MessagesShown     int
	NoticesShown      int
	RemainingMessages int
	RemainingNotices  int
	ReadErr           error
	CursorErr         error
}

// buildNativeInbox is the testable body of the startup section. The two blocks
// are rendered from one contiguous IOA prefix: conversation first in the prompt,
// then mechanical fact notices in their own bounded block, so a burst of record
// changes cannot crowd a peer question out of the prompt. The IOA order of the
// prefix decides the cursor, not the prompt order.
//
// A row that does not fit its block's budget normally stops the scan instead of
// being skipped: the cursor may only advance over rows that were actually
// rendered, or a later run would lose the skipped one. The exception is a row
// that would stop an empty block: it is rendered cut to the block budget so the
// cursor can pass it, because a row that never renders never lets anything
// behind it render either. When the prefix is cut, the section says what kind of
// rows are still waiting — a conversation that is not shown yet must not look
// like "no conversation".
func (s *Server) buildNativeInbox(participant string) nativeInboxBuild {
	var out nativeInboxBuild
	if s.NativeInbox == nil || participant == "" {
		return out
	}
	after := s.Store.NativeInboxCursor(participant)
	msgs, err := s.NativeInbox(participant, after)
	if err != nil {
		out.ReadErr = fmt.Errorf("读取参与者 %s 的 IOA 原生未读消息：%w", participant, err)
		return out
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
	var shown, noticeShown []NativeMessage
	usedBytes, noticeBytes := 0, 0
	// cutMessage/cutNotice mark a row rendered cut to its block's byte budget.
	// The cut row is always the first row of its block and the last row the scan
	// renders: it is the only row that could otherwise stop the scan with an
	// empty block, and the cursor must move past it or nothing behind it would
	// ever be shown. A row that overflows a block which already listed rows
	// still stops the scan; the next run starts at it with an empty block and
	// cuts it then.
	cutMessage, cutNotice := false, false
	// rendered is the length of the contiguous prefix that was put into the
	// prompt; valid[rendered:] is exactly what a later run will read.
	rendered := 0
	for _, m := range valid {
		if nativeMessageIsNotice(m) {
			if len(noticeShown) >= inboxNoticeLimit {
				break
			}
			line := formatNativeNoticeLine(m)
			if noticeBytes+len(line) > inboxNoticeBudget {
				if len(noticeShown) == 0 {
					cutNotice = true
					noticeShown = append(noticeShown, m)
					rendered++
				}
				break
			}
			noticeShown = append(noticeShown, m)
			noticeBytes += len(line)
			rendered++
			continue
		}
		if len(shown) >= inboxLimit {
			break
		}
		line := formatNativeInboxMessage(m)
		if usedBytes+len(line) > inboxByteBudget {
			if len(shown) == 0 {
				cutMessage = true
				shown = append(shown, m)
				rendered++
			}
			break
		}
		shown = append(shown, m)
		usedBytes += len(line)
		rendered++
	}
	remaining := valid[rendered:]
	for _, m := range remaining {
		if nativeMessageIsNotice(m) {
			out.RemainingNotices++
		} else {
			out.RemainingMessages++
		}
	}
	out.MessagesShown, out.NoticesShown = len(shown), len(noticeShown)
	if len(shown) == 0 && len(noticeShown) == 0 {
		return out
	}
	var b strings.Builder
	if len(shown) > 0 || out.RemainingMessages > 0 {
		// Each block is built on its own first: a cut row's remaining budget is
		// the block budget minus the bytes its header and earlier rows already
		// took, so the whole rendered block stays inside the bound.
		var block strings.Builder
		block.WriteString("\n## 未读消息（IOA）\n")
		// What the rows are, and that they are not facts, is all the block
		// says. It used to add「也不构成新的授权」here and「也不授权执行」to
		// the notice block: the same authorization classification AGENTS.md §2
		// keeps out of prompt text, left behind when the brief and the skills
		// were cleaned. Whether anything authorizes work is the documents' and
		// the operator's to say, not a sentence next to a list of message ids.
		//
		// The sentence states only what the projection can observe: these are
		// IOA-native records that were not handed to the session inbox and are
		// injected once by this participant's cursor. A record addressed to the
		// participant id waits for the next run even while that participant is
		// running, so "no run was live when it was created" is not a fact this
		// path can assert.
		block.WriteString("以下为 IOA 原生记录：没有投进会话收件箱，按本参与者游标在本次运行注入一次；不是事实。\n")
		switch {
		case len(shown) == 0:
			// The notice block's cap stopped the scan before the conversation.
			// Without this line the reader sees a wall of notices and cannot
			// tell whether a peer question is waiting behind them.
			fmt.Fprintf(&block, "（本次没有列出普通消息：按 IOA 顺序还有 %d 条普通消息未展示，等后续运行注入）\n", out.RemainingMessages)
		case out.RemainingMessages > 0:
			fmt.Fprintf(&block, "（按 IOA 顺序列 %d/%d 条，其后还有 %d 条普通消息未展示，其余留在 IOA）\n",
				len(shown), messagesTotal, out.RemainingMessages)
		}
		for i, m := range shown {
			if cutMessage && i == len(shown)-1 {
				block.WriteString(formatNativeInboxMessageWithin(m, inboxByteBudget-block.Len()))
				continue
			}
			block.WriteString(formatNativeInboxMessage(m))
		}
		b.WriteString(block.String())
	}
	if len(noticeShown) > 0 {
		var block strings.Builder
		block.WriteString("\n## 共享发现变化（机械通知）\n")
		block.WriteString("from=" + model.NoticeSenderID + " kind=" + model.NoticeKindFact + "：以下只是事实 ID 与记录版本的变化提示，不是事实正文、不是对话；按 ID 读取当前状态、版本与证据。\n")
		if noticesTotal > len(noticeShown) {
			fmt.Fprintf(&block, "（按 IOA 顺序列 %d/%d 条，其余留在 IOA）\n", len(noticeShown), noticesTotal)
		}
		for i, m := range noticeShown {
			if cutNotice && i == len(noticeShown)-1 {
				// The section wraps a notice row as "- " + line + "\n": reserve
				// that overhead so the cut block stays inside its own budget.
				block.WriteString("- " + formatNativeNoticeLineWithin(m, inboxNoticeBudget-block.Len()-nativeNoticeRowOverhead) + "\n")
				continue
			}
			block.WriteString("- " + formatNativeNoticeLine(m) + "\n")
		}
		b.WriteString(block.String())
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
	out.Section = b.String()
	if last == "" {
		return out
	}
	if err := s.Store.SetNativeInboxCursor(participant, last); err != nil {
		out.CursorErr = fmt.Errorf("推进参与者 %s 的 IOA 游标到 %s：%w", participant, last, err)
	}
	return out
}

// buildNativeInboxSection is the prompt-facing wrapper: it returns the rendered
// section and any read/cursor error together, because a section can be built
// while the cursor write fails.
func (s *Server) buildNativeInboxSection(participant, runID string) (string, error) {
	built := s.buildNativeInbox(participant)
	if built.ReadErr != nil {
		return "", built.ReadErr
	}
	if built.CursorErr != nil {
		return built.Section, built.CursorErr
	}
	return built.Section, nil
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

// formatNativeNoticeLineWithin renders one fact notice pointer no longer than
// limit bytes. The pointer text is cut on a rune boundary and the cut marker
// states the original size; the identity stays attached because a notice is
// quoted back by message_id.
func formatNativeNoticeLineWithin(m NativeMessage, limit int) string {
	text := strings.TrimSpace(m.Text)
	if text == "" {
		text = strings.TrimSpace(m.EventID)
	}
	tail := " message_id=" + nativeMessageIdentity(m)
	if full := text + tail; len(full) <= limit {
		return full
	}
	return fitNativeCutLine(text, limit, func(shown string) string {
		return shown + nativeTruncationNote(len(text), len(shown)) + tail
	})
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

// formatNativeMessageHeader renders the attribution lines of one message bullet
// without the body. A cut keeps these lines, so the model can still quote the
// identity a reply needs.
func formatNativeMessageHeader(m NativeMessage) string {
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
	return b.String()
}

// formatNativeInboxMessage renders one native message as a prompt bullet. The
// addressing travels in the text because IOA only carries a session target; the
// reply edge is stated on its own line because an id alone is unreadable in a
// compacted session. A sender outside this project's participant map is stated
// as unrecognised rather than dropped: the message is still readable, and the
// model can see the attribution is incomplete.
func formatNativeInboxMessage(m NativeMessage) string {
	return formatNativeMessageHeader(m) +
		"  " + strings.ReplaceAll(strings.TrimSpace(m.Text), "\n", "\n  ") + "\n"
}

// formatNativeInboxMessageWithin renders one message bullet no longer than
// limit bytes. The body is cut on a rune boundary and the header lines are kept
// whole; the cut marker states the original body size, the bytes shown this time
// and that the record is still in IOA.
func formatNativeInboxMessageWithin(m NativeMessage, limit int) string {
	text := strings.TrimSpace(m.Text)
	header := formatNativeMessageHeader(m)
	if full := header + "  " + strings.ReplaceAll(text, "\n", "\n  ") + "\n"; len(full) <= limit {
		return full
	}
	return fitNativeCutLine(text, limit, func(shown string) string {
		return header + "  " + strings.ReplaceAll(shown, "\n", "\n  ") +
			"\n  " + nativeTruncationNote(len(text), len(shown)) + "\n"
	})
}

// nativeNoticeRowOverhead is what the section writes around one notice pointer
// ("- " and the trailing newline). The notice budget bounds the whole rendered
// block, so a cut line has to leave these bytes room.
const nativeNoticeRowOverhead = len("- ") + len("\n")

// nativeTextPrefix returns the longest prefix of text no longer than limit bytes
// that ends on a rune boundary, so a cut never splits a UTF-8 sequence.
func nativeTextPrefix(text string, limit int) string {
	if limit <= 0 {
		return ""
	}
	if limit >= len(text) {
		return text
	}
	cut := 0
	for i := range text {
		if i > limit {
			break
		}
		cut = i
	}
	return text[:cut]
}

// nativeTruncationNote is the cut marker left where a body was shortened: the
// original size, how much of it this prompt shows, and the fact that the whole
// record is still in IOA for a later read.
func nativeTruncationNote(total, shown int) string {
	return fmt.Sprintf("（已截断：原文 %d 字节，本次展示 %d 字节，原文仍在 IOA）", total, shown)
}

// fitNativeCutLine calls render with the largest rune-safe text prefix whose
// finished line fits limit bytes. Indentation of newlines and the cut marker add
// bytes after the prefix is chosen, so the first attempt may overshoot and is
// shortened until it fits. The identity parts render keeps stay whole: with the
// block budgets in mailbox.go they fit, and dropping the identity a reply quotes
// would be worse than exceeding the bound.
func fitNativeCutLine(text string, limit int, render func(shown string) string) string {
	shown := nativeTextPrefix(text, limit)
	for {
		line := render(shown)
		if len(line) <= limit || shown == "" {
			return line
		}
		shown = nativeTextPrefix(text, len(shown)-(len(line)-limit))
	}
}
