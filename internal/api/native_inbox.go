package api

import (
	"fmt"
	"strings"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/model"
)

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
	ReplyTo      string
	Interrupt    bool
	Chain        []string
	ContentType  string
	FactRefs     []string
	Status       string
}

func (s *Server) nativeMessageByID(id string) (NativeMessage, bool) {
	id = strings.TrimSpace(id)
	if id == "" || s.NativeMessageLookup == nil {
		return NativeMessage{}, false
	}
	return s.NativeMessageLookup(id)
}

type nativeInboxBuild struct {
	MessageIDs        []string
	Section           string
	Cursor            string
	MessagesShown     int
	NoticesShown      int
	RemainingMessages int
	RemainingNotices  int
	ReadErr           error
	CursorErr         error
}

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
	cutMessage, cutNotice := false, false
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
		var block strings.Builder
		block.WriteString("\n## 未读消息（IOA）\n")
		block.WriteString("以下为 IOA 原生记录：没有投进会话收件箱，按本参与者游标在本次运行注入一次；不是事实。\n")
		switch {
		case len(shown) == 0:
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
		hasInstruction, hasLedger := false, false
		for _, m := range noticeShown {
			if nativeMessageIsInstructionNotice(m) {
				hasInstruction = true
			} else {
				hasLedger = true
			}
		}
		switch {
		case hasInstruction && !hasLedger:
			block.WriteString("\n## 持续指令更新（机械通知）\n")
			block.WriteString("from=" + collab.OperatorID + " kind=instruction：以下是平台机械通知，不是参与者会话消息；持续指令正文以账本当前版本为准。\n")
		case hasInstruction:
			block.WriteString("\n## 机械通知\n")
			block.WriteString("以下为平台机械通知，不是参与者会话消息；按 message_id 与账本当前版本读取。\n")
		default:
			block.WriteString("\n## 共享发现变化（机械通知）\n")
			block.WriteString("from=" + model.NoticeSenderID + " kind=" + model.NoticeKindFact + "：以下只是事实 ID 与记录版本的变化提示，不是事实正文、不是对话；按 ID 读取当前状态、版本与证据。\n")
		}
		if noticesTotal > len(noticeShown) {
			fmt.Fprintf(&block, "（按 IOA 顺序列 %d/%d 条，其余留在 IOA）\n", len(noticeShown), noticesTotal)
		}
		for i, m := range noticeShown {
			if cutNotice && i == len(noticeShown)-1 {
				block.WriteString("- " + formatNativeNoticeLineWithin(m, inboxNoticeBudget-block.Len()-nativeNoticeRowOverhead) + "\n")
				continue
			}
			block.WriteString("- " + formatNativeNoticeLine(m) + "\n")
		}
		b.WriteString(block.String())
	}
	last := ""
	if len(shown) > 0 {
		last = shown[len(shown)-1].IOAMessageID
	}
	if len(noticeShown) > 0 {
		noticeLast := noticeShown[len(noticeShown)-1].IOAMessageID
		if last == "" || nativeRecordAfter(valid, noticeLast, last) {
			last = noticeLast
		}
	}
	out.Section = b.String()
	if last == "" {
		return out
	}
	for _, m := range valid[:rendered] {
		out.MessageIDs = append(out.MessageIDs, m.IOAMessageID)
	}
	out.Cursor = last
	return out
}

func (s *Server) buildNativeInboxSection(participant, runID string) (string, error) {
	built := s.buildNativeInbox(participant)
	if built.ReadErr != nil {
		return "", built.ReadErr
	}
	if built.CursorErr != nil {
		return built.Section, built.CursorErr
	}
	if built.Cursor != "" {
		if err := s.Store.SetNativeInboxCursor(participant, built.Cursor); err != nil {
			return built.Section, fmt.Errorf("推进参与者 %s 的 IOA 游标到 %s：%w", participant, built.Cursor, err)
		}
	}
	return built.Section, nil
}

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

func nativeMessageIsNotice(m NativeMessage) bool {
	if nativeMessageIsInstructionNotice(m) {
		return true
	}
	if strings.TrimSpace(m.From) != model.NoticeSenderID {
		return false
	}
	kind := strings.TrimSpace(m.Kind)
	return kind == model.NoticeKindFact || kind == "notice" || strings.TrimSpace(m.ContentType) == "notice"
}

func nativeMessageIsInstructionNotice(m NativeMessage) bool {
	return strings.TrimSpace(m.Kind) == "instruction"
}

func formatNativeNoticeLine(m NativeMessage) string {
	line := strings.TrimSpace(m.Text)
	if line == "" {
		line = strings.TrimSpace(m.EventID)
	}
	return line + " message_id=" + nativeMessageIdentity(m)
}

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

func nativeMessageIdentity(m NativeMessage) string {
	if id := strings.TrimSpace(m.EventID); id != "" {
		return id
	}
	return m.IOAMessageID
}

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

func inboxBody(m NativeMessage) string {
	text := strings.TrimSpace(m.Text)
	if m.Kind != "say" || len(m.FactRefs) == 0 {
		return text
	}
	at := strings.LastIndex(text, legacyFactSeparator)
	if at < 0 {
		return text
	}
	attachment := text[at+len(legacyFactSeparator):]
	first := m.FactRefs[0]
	if strings.HasPrefix(attachment, "### "+first+" · ") || strings.HasPrefix(attachment, "- "+first+"：") || attachment == "（其余引用按 fact id 查询）" {
		return text[:at]
	}
	return text
}

func formatNativeInboxMessage(m NativeMessage) string {
	return formatNativeMessageHeader(m) +
		"  " + strings.ReplaceAll(inboxBody(m), "\n", "\n  ") + "\n"
}

func formatNativeInboxMessageWithin(m NativeMessage, limit int) string {
	text := inboxBody(m)
	header := formatNativeMessageHeader(m)
	if full := header + "  " + strings.ReplaceAll(text, "\n", "\n  ") + "\n"; len(full) <= limit {
		return full
	}
	return fitNativeCutLine(text, limit, func(shown string) string {
		return header + "  " + strings.ReplaceAll(shown, "\n", "\n  ") +
			"\n  " + nativeTruncationNote(len(text), len(shown)) + "\n"
	})
}

const nativeNoticeRowOverhead = len("- ") + len("\n")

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

func nativeTruncationNote(total, shown int) string {
	return fmt.Sprintf("（已截断：原文 %d 字节，本次展示 %d 字节，原文仍在 IOA）", total, shown)
}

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
