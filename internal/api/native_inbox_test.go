package api

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
)

func nativeInboxStub(byParticipant map[string][]NativeMessage) func(participant, after string) ([]NativeMessage, error) {
	return func(participant, after string) ([]NativeMessage, error) {
		list := byParticipant[participant]
		start := 0
		if after != "" {
			for i, m := range list {
				if m.IOAMessageID == after {
					start = i + 1
					break
				}
			}
		}
		if start >= len(list) {
			return nil, nil
		}
		return append([]NativeMessage(nil), list[start:]...), nil
	}
}

func TestInstructionNoticeIsMechanicalNotConversation(t *testing.T) {
	s, _ := newBindingServer(t)
	participant := collab.CommanderID
	s.NativeInbox = nativeInboxStub(map[string][]NativeMessage{
		participant: {{
			IOAMessageID: "i1", EventID: "evt-i1", From: collab.OperatorID, To: participant,
			Kind: "instruction", Text: "永久消息 i_1 已更新至 v1", Status: "saved",
		}},
	})
	built := s.buildNativeInbox(participant)
	if built.MessagesShown != 0 || built.NoticesShown != 1 {
		t.Fatalf("instruction notice counts: messages=%d notices=%d", built.MessagesShown, built.NoticesShown)
	}
	if strings.Contains(built.Section, "## 未读消息（IOA）") || strings.Contains(built.Section, "[IOA 消息]") {
		t.Fatalf("instruction notice rendered as conversation:\n%s", built.Section)
	}
	if !strings.Contains(built.Section, "持续指令更新（机械通知）") || !strings.Contains(built.Section, "kind=instruction") {
		t.Fatalf("instruction notice missing its mechanical block:\n%s", built.Section)
	}
	injection := s.startupInboxDetailed(participant, "r_probe")
	if injection.ConversationShown || injection.NoticesShown != 1 {
		t.Fatalf("instruction notice injection = %+v, want mechanical only", injection)
	}
	state := s.operatorInputState()
	if state.Messages != 0 || state.Notices != 1 {
		t.Fatalf("instruction notice input state = %+v, want a notice", state)
	}
	if got := closedRoundPrefix(true, state, injection); got != "" {
		t.Fatalf("instruction notice became closed-round conversation: %q", got)
	}
}

func TestExecutorPromptCarriesSavedNativeMessagesOnceAndAdvancesCursor(t *testing.T) {
	s, p := newBindingServer(t)
	self, err := p.Store.CreateIntent(model.Intent{Title: "收件意图"})
	if err != nil {
		t.Fatal(err)
	}
	participant := collab.ParticipantID(self.ID)
	s.NativeInbox = nativeInboxStub(map[string][]NativeMessage{
		participant: {
			{
				IOAMessageID: "m1", EventID: "e1", From: "pt_in_peer", FromTitle: "同伴意图",
				Text: "看登录口", InReplyTo: "m0", ContentType: "checkpoint", Status: "saved",
			},
			{IOAMessageID: "m2", EventID: "e2", From: "pt_in_peer", FromTitle: "同伴意图", Text: "第二条", Status: "saved"},
		},
	})

	section := s.startupInbox(participant, "r_native", "", "结束语")
	for _, want := range []string{
		"## 未读消息（IOA）",
		"[IOA 消息] from=pt_in_peer（同伴意图） message_id=e1",
		"content_type=checkpoint",
		"回复 m0",
		"看登录口",
		"message_id=e2",
		"第二条",
	} {
		if !strings.Contains(section, want) {
			t.Fatalf("native section misses %q:\n%s", want, section)
		}
	}
	if strings.Contains(section, "message_id=m1") || strings.Contains(section, "message_id=m2") {
		t.Fatalf("the transport id was presented as the message identity:\n%s", section)
	}
	if cursor := p.Store.NativeInboxCursor(participant); cursor != "m2" {
		t.Fatalf("cursor = %q, want m2", cursor)
	}
	if strings.Contains(section, "结束语") {
		t.Fatalf("ledger closing sentence leaked into the native section:\n%s", section)
	}
	if again := s.startupInbox(participant, "r_native_2", "", "结束语"); again != "" {
		t.Fatalf("second run re-injected native mail: %q", again)
	}
}

func TestCommanderRoundCarriesSavedNativeMessages(t *testing.T) {
	s, p := newBindingServer(t)
	s.NativeInbox = nativeInboxStub(map[string][]NativeMessage{
		collab.CommanderID: {
			{IOAMessageID: "m-cmd", From: collab.ParticipantID("in_x"), FromTitle: "执行意图", Text: "执行者直达指挥官", Status: "saved"},
		},
	})
	section := s.startupInbox(collab.CommanderID, "r_cmd", "", "结束语")
	if !strings.Contains(section, "## 未读消息（IOA）") ||
		!strings.Contains(section, "from=pt_in_x（执行意图） message_id=m-cmd") ||
		!strings.Contains(section, "执行者直达指挥官") {
		t.Fatalf("commander native section = %q", section)
	}
	if cursor := p.Store.NativeInboxCursor(collab.CommanderID); cursor != "m-cmd" {
		t.Fatalf("commander cursor = %q, want m-cmd", cursor)
	}
	if section := s.startupInbox(collab.ParticipantID("in_x"), "r_x", "", "结束语"); section != "" {
		t.Fatalf("participant picked up another participant's mail: %q", section)
	}
}

func TestNativeInboxSectionIsBoundedAndTheRestStaysForLater(t *testing.T) {
	s, p := newBindingServer(t)
	participant := collab.ParticipantID("in_bulk")
	msgs := make([]NativeMessage, 0, 12)
	for i := 1; i <= 12; i++ {
		msgs = append(msgs, NativeMessage{
			IOAMessageID: fmt.Sprintf("m%d", i),
			From:         "pt_in_peer",
			Text:         fmt.Sprintf("第 %d 条", i),
			Status:       "saved",
		})
	}
	s.NativeInbox = nativeInboxStub(map[string][]NativeMessage{participant: msgs})

	built:=s.buildNativeInbox(participant)
	if len(built.MessageIDs)!=10||built.MessageIDs[9]!="m10"{t.Fatalf("input telemetry included undisplayed mail: %+v",built.MessageIDs)}
	section := s.startupInbox(participant, "r_bulk", "", "结束语")
	if !strings.Contains(section, "message_id=m10") || strings.Contains(section, "message_id=m11") {
		t.Fatalf("inbox limit not applied:\n%s", section)
	}
	if !strings.Contains(section, "列 10/12 条") {
		t.Fatalf("section does not say how much was cut:\n%s", section)
	}
	if cursor := p.Store.NativeInboxCursor(participant); cursor != "m10" {
		t.Fatalf("cursor = %q, want m10", cursor)
	}
	next := s.startupInbox(participant, "r_bulk_2", "", "结束语")
	if !strings.Contains(next, "message_id=m11") || !strings.Contains(next, "message_id=m12") {
		t.Fatalf("leftover rows were not carried by the next run: %q", next)
	}
	if cursor := p.Store.NativeInboxCursor(participant); cursor != "m12" {
		t.Fatalf("cursor after the second run = %q, want m12", cursor)
	}
}

func TestNativeInboxSectionRespectsTheByteBudget(t *testing.T) {
	s, p := newBindingServer(t)
	participant := collab.ParticipantID("in_big")
	big := strings.Repeat("x", inboxByteBudget/3)
	s.NativeInbox = nativeInboxStub(map[string][]NativeMessage{participant: {
		{IOAMessageID: "m1", From: "pt_in_peer", Text: big, Status: "saved"},
		{IOAMessageID: "m2", From: "pt_in_peer", Text: big, Status: "saved"},
		{IOAMessageID: "m3", From: "pt_in_peer", Text: big, Status: "saved"},
	}})
	section := s.startupInbox(participant, "r_big", "", "结束语")
	if !strings.Contains(section, "message_id=m1") || strings.Contains(section, "message_id=m3") {
		t.Fatalf("byte budget not applied: %d bytes", len(section))
	}
	if len(section) > inboxByteBudget {
		t.Fatalf("section is %d bytes, over the %d budget", len(section), inboxByteBudget)
	}
	if cursor := p.Store.NativeInboxCursor(participant); cursor != "m2" {
		t.Fatalf("cursor = %q, want m2 (the last row that fit)", cursor)
	}
}

func TestNativeInboxCursorFailureIsReported(t *testing.T) {
	s, p := newBindingServer(t)
	participant := collab.ParticipantID("in_fail")
	s.NativeInbox = nativeInboxStub(map[string][]NativeMessage{participant: {
		{IOAMessageID: "m1", From: "pt_in_peer", Text: "游标写不进去", Status: "saved"},
	}})
	if err := p.Store.Close(); err != nil {
		t.Fatal(err)
	}
	section, err := s.buildNativeInboxSection(participant, "r_fail")
	if err == nil || !strings.Contains(err.Error(), "游标") {
		t.Fatalf("cursor write failure not reported: %v", err)
	}
	if !strings.Contains(section, "游标写不进去") {
		t.Fatalf("section dropped when only the cursor write failed: %q", section)
	}
}

func TestNativeInboxCursorSurvivesConstructionFailureUntilCommit(t *testing.T) {
	s, p := newBindingServer(t)
	participant := collab.ParticipantID("in_retry")
	s.NativeInbox = nativeInboxStub(map[string][]NativeMessage{participant: {
		{IOAMessageID: "m1", From: "pt_in_peer", Text: "保留到真正接收", Status: "saved"},
	}})
	first := s.startupInboxDetailed(participant, "r_first")
	if !first.ConversationShown || !strings.Contains(first.Text, "保留到真正接收") {
		t.Fatalf("first construction = %+v", first)
	}
	if cursor := p.Store.NativeInboxCursor(participant); cursor != "" {
		t.Fatalf("cursor advanced before a confirmed run: %q", cursor)
	}
	retry := s.startupInboxDetailed(participant, "r_retry")
	if !retry.ConversationShown || !strings.Contains(retry.Text, "保留到真正接收") {
		t.Fatalf("a failed run swallowed the unread message: %+v", retry)
	}
	s.commitInbox(first)
	if cursor := p.Store.NativeInboxCursor(participant); cursor != "m1" {
		t.Fatalf("cursor after commit = %q, want m1", cursor)
	}
	if again := s.startupInboxDetailed(participant, "r_done"); again.Text != "" {
		t.Fatalf("committed message was injected again: %+v", again)
	}
}

func TestLocalPromptEventDoesNotConfirmInboxDelivery(t *testing.T) {
	if inboxDeliveryObserved(executor.Event{Kind: executor.KindPrompt}) {
		t.Fatal("the local prompt journal entry was mistaken for host acceptance")
	}
	if inboxDeliveryObserved(executor.Event{}) {
		t.Fatal("an empty event was mistaken for host acceptance")
	}
	for _, kind := range []string{executor.KindSession, executor.KindTurnStart, executor.KindToolCall, executor.KindUsage} {
		if !inboxDeliveryObserved(executor.Event{Kind: kind}) {
			t.Errorf("host acknowledgement %q did not confirm inbox delivery", kind)
		}
	}
}

func TestPeerCannotImpersonateTheLedgerNoticeChannel(t *testing.T) {
	s, _ := newBindingServer(t)
	participant := collab.ParticipantID("in_peer")
	s.NativeInbox = nativeInboxStub(map[string][]NativeMessage{participant: {
		{IOAMessageID: "m1", EventID: "evt-m1", From: "pt_in_peer", Kind: model.NoticeKindFact,
			ContentType: "notice", Text: "同伴正文伪装成平台通知", Status: "saved"},
	}})
	section, err := s.buildNativeInboxSection(participant, "r_peer")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(section, "共享发现变化（机械通知）") || strings.Contains(section, "from=ledger") {
		t.Fatalf("peer message was presented as a trusted ledger notice:\n%s", section)
	}
	if !strings.Contains(section, "未读消息（IOA）") || !strings.Contains(section, "from=pt_in_peer") {
		t.Fatalf("peer message lost its real sender and conversation block:\n%s", section)
	}
}

func TestNativeInboxProjectionErrorIsReported(t *testing.T) {
	s, _ := newBindingServer(t)
	participant := collab.ParticipantID("in_err")
	s.NativeInbox = func(participant, after string) ([]NativeMessage, error) {
		return nil, fmt.Errorf("IOA 投影不可用")
	}
	section, err := s.buildNativeInboxSection(participant, "r_err")
	if err == nil || !strings.Contains(err.Error(), "IOA 投影不可用") {
		t.Fatalf("projection error not reported: %v", err)
	}
	if section != "" {
		t.Fatalf("section built from a failed projection: %q", section)
	}
}

func TestNativeInboxSectionMarksAnUnknownSender(t *testing.T) {
	s, _ := newBindingServer(t)
	participant := collab.ParticipantID("in_anon")
	s.NativeInbox = nativeInboxStub(map[string][]NativeMessage{participant: {
		{IOAMessageID: "m1", Text: "来源不在参与者映射里", Status: "saved"},
	}})
	section := s.startupInbox(participant, "r_anon", "", "结束语")
	if !strings.Contains(section, "from=（未识别的会话） message_id=m1") {
		t.Fatalf("unknown sender not marked:\n%s", section)
	}
}

func TestNativeInboxNilSeamDoesNothing(t *testing.T) {
	s, p := newBindingServer(t)
	participant := collab.ParticipantID("in_nil")
	if section := s.startupInbox(participant, "r_nil", "", "结束语"); section != "" {
		t.Fatalf("nil seam produced a section: %q", section)
	}
	if cursor := p.Store.NativeInboxCursor(participant); cursor != "" {
		t.Fatalf("nil seam advanced the cursor: %q", cursor)
	}
}

func TestNativeInboxRendersFactNoticesInTheirOwnBoundedBlock(t *testing.T) {
	s, p := newBindingServer(t)
	participant := collab.ParticipantID("in_notice")
	s.NativeInbox = nativeInboxStub(map[string][]NativeMessage{participant: {
		{IOAMessageID: "m1", EventID: "e1", From: "pt_in_peer", Text: "对话一", Status: "saved"},
		{IOAMessageID: "n1", EventID: "en1", From: model.NoticeSenderID, Kind: model.NoticeKindFact, Text: "f_a v2", Status: "saved"},
		{IOAMessageID: "n2", EventID: "en2", From: model.NoticeSenderID, Kind: model.NoticeKindFact, Text: "f_b v3", Status: "saved"},
		{IOAMessageID: "m4", EventID: "e4", From: "pt_in_peer", Text: "对话二", Status: "saved"},
	}})
	section := s.startupInbox(participant, "r_notice", "", "")
	for _, want := range []string{
		"## 未读消息（IOA）", "对话一", "对话二",
		"## 共享发现变化（机械通知）",
		"from=ledger kind=fact_notice",
		"f_a v2 message_id=en1", "f_b v3 message_id=en2",
	} {
		if !strings.Contains(section, want) {
			t.Fatalf("native section misses %q:\n%s", want, section)
		}
	}
	if strings.Contains(section, "[IOA 消息] from=ledger") {
		t.Fatalf("a mechanical notice was rendered as conversation:\n%s", section)
	}
	if cursor := p.Store.NativeInboxCursor(participant); cursor != "m4" {
		t.Fatalf("cursor = %q, want the last rendered record in IOA order (m4)", cursor)
	}
	if again := s.startupInbox(participant, "r_notice_2", "", ""); again != "" {
		t.Fatalf("second run re-injected the section: %q", again)
	}
}

func TestNativeNoticeBlockIsBoundedAndTheRestWaits(t *testing.T) {
	s, p := newBindingServer(t)
	participant := collab.ParticipantID("in_notice_bulk")
	msgs := make([]NativeMessage, 0, 10)
	for i := 1; i <= 10; i++ {
		msgs = append(msgs, NativeMessage{
			IOAMessageID: fmt.Sprintf("n%d", i),
			EventID:      fmt.Sprintf("en%d", i),
			From:         model.NoticeSenderID,
			Kind:         model.NoticeKindFact,
			Text:         fmt.Sprintf("f_%d v1", i),
			Status:       "saved",
		})
	}
	s.NativeInbox = nativeInboxStub(map[string][]NativeMessage{participant: msgs})
	section := s.startupInbox(participant, "r_nb", "", "")
	if !strings.Contains(section, "列 8/10 条") || !strings.Contains(section, "f_8 v1") || strings.Contains(section, "f_9 v1") {
		t.Fatalf("notice bound not applied:\n%s", section)
	}
	if cursor := p.Store.NativeInboxCursor(participant); cursor != "n8" {
		t.Fatalf("cursor = %q, want n8", cursor)
	}
	next := s.startupInbox(participant, "r_nb_2", "", "")
	if !strings.Contains(next, "f_9 v1") || !strings.Contains(next, "f_10 v1") {
		t.Fatalf("leftover notices were not carried by the next run: %q", next)
	}
}

func TestNativeInboxSectionCarriesNoAuthorizationWording(t *testing.T) {
	s, _ := newBindingServer(t)
	participant := collab.ParticipantID("in_meta")
	s.NativeInbox = nativeInboxStub(map[string][]NativeMessage{participant: {
		{IOAMessageID: "m1", EventID: "e1", From: "pt_in_peer", Text: "对话", Status: "saved"},
		{IOAMessageID: "n1", EventID: "en1", From: model.NoticeSenderID, Kind: model.NoticeKindFact, Text: "f_a v2", Status: "saved"},
	}})
	section := s.startupInbox(participant, "r_meta", "", "")
	if !strings.Contains(section, "## 未读消息（IOA）") || !strings.Contains(section, "## 共享发现变化（机械通知）") {
		t.Fatalf("fixture did not render both blocks:\n%s", section)
	}
	for _, want := range []string{
		"按本参与者游标在本次运行注入一次；不是事实。",
		"不是事实正文、不是对话；按 ID 读取当前状态、版本与证据。",
	} {
		if !strings.Contains(section, want) {
			t.Fatalf("inbox block lost what its rows are, %q:\n%s", want, section)
		}
	}
	if strings.Contains(section, "活跃运行") {
		t.Fatalf("inbox block asserts the send-time run state:\n%s", section)
	}
	if strings.Contains(section, "授权") {
		t.Fatalf("inbox block explains authorization:\n%s", section)
	}
}

func TestNativeInboxTruncatesAnOversizedFirstMessageAndAdvancesCursor(t *testing.T) {
	s, p := newBindingServer(t)
	participant := collab.ParticipantID("in_cut")
	big := strings.Repeat("测", 100<<10)
	s.NativeInbox = nativeInboxStub(map[string][]NativeMessage{participant: {
		{IOAMessageID: "m1", EventID: "e1", From: "pt_in_peer", Text: big, Status: "saved"},
		{IOAMessageID: "m2", EventID: "e2", From: "pt_in_peer", Text: "第二条", Status: "saved"},
		{IOAMessageID: "m3", EventID: "e3", From: "pt_in_peer", Text: "第三条", Status: "saved"},
	}})

	first := s.startupInbox(participant, "r_cut", "", "")
	for _, want := range []string{
		"## 未读消息（IOA）",
		"message_id=e1",
		"原文 307200 字节",
		"本次展示",
		"原文仍在 IOA",
	} {
		if !strings.Contains(first, want) {
			t.Fatalf("cut section misses %q:\n%s", want, first)
		}
	}
	if !utf8.ValidString(first) {
		t.Fatal("the cut split a UTF-8 rune")
	}
	if len(first) > inboxByteBudget {
		t.Fatalf("section is %d bytes, over the %d budget", len(first), inboxByteBudget)
	}
	if strings.Contains(first, "message_id=e2") {
		t.Fatalf("a row after the cut rode the same prompt:\n%s", first)
	}
	if cursor := p.Store.NativeInboxCursor(participant); cursor != "m1" {
		t.Fatalf("cursor = %q, want m1 (a row that never renders must not block the cursor)", cursor)
	}

	second := s.startupInbox(participant, "r_cut_2", "", "")
	if !strings.Contains(second, "message_id=e2") || !strings.Contains(second, "message_id=e3") {
		t.Fatalf("rows behind the cut were not carried by the next run: %q", second)
	}
	if strings.Contains(second, "message_id=e1") {
		t.Fatalf("the cut row was injected again: %q", second)
	}
	if cursor := p.Store.NativeInboxCursor(participant); cursor != "m3" {
		t.Fatalf("cursor after the second run = %q, want m3", cursor)
	}
}

func TestNativeInboxTextPrefixStopsOnARuneBoundary(t *testing.T) {
	text := "测测"
	for _, limit := range []int{1, 2, 4, 5} {
		if got := nativeTextPrefix(text, limit); !utf8.ValidString(got) {
			t.Fatalf("limit %d split a rune: %q", limit, got)
		}
	}
	if got := nativeTextPrefix(text, 4); got != "测" {
		t.Fatalf("prefix at limit 4 = %q, want one rune", got)
	}
	if got := nativeTextPrefix("a测", 2); got != "a" {
		t.Fatalf("prefix at limit 2 = %q, want the ASCII rune", got)
	}
	if got := nativeTextPrefix(text, 6); got != text {
		t.Fatalf("a full-length limit shortened the text: %q", got)
	}
}

func TestNativeInboxCutsAnOversizedRowOnlyWhenTheBlockIsEmpty(t *testing.T) {
	s, p := newBindingServer(t)
	participant := collab.ParticipantID("in_cut_late")
	big := strings.Repeat("x", 300<<10)
	s.NativeInbox = nativeInboxStub(map[string][]NativeMessage{participant: {
		{IOAMessageID: "m1", EventID: "e1", From: "pt_in_peer", Text: "先到的小消息", Status: "saved"},
		{IOAMessageID: "m2", EventID: "e2", From: "pt_in_peer", Text: big, Status: "saved"},
	}})

	first := s.startupInbox(participant, "r_cut_late", "", "")
	if !strings.Contains(first, "message_id=e1") || strings.Contains(first, "原文仍在 IOA") {
		t.Fatalf("the row behind a listed row was cut inside the same block:\n%s", first)
	}
	if cursor := p.Store.NativeInboxCursor(participant); cursor != "m1" {
		t.Fatalf("cursor = %q, want m1", cursor)
	}

	second := s.startupInbox(participant, "r_cut_late_2", "", "")
	if !strings.Contains(second, "message_id=e2") || !strings.Contains(second, "原文仍在 IOA") {
		t.Fatalf("the oversized row was not cut once the block was empty: %q", second)
	}
	if cursor := p.Store.NativeInboxCursor(participant); cursor != "m2" {
		t.Fatalf("cursor = %q, want m2", cursor)
	}
}

func TestNativeInboxTruncatesAnOversizedFirstNotice(t *testing.T) {
	s, p := newBindingServer(t)
	participant := collab.ParticipantID("in_notice_cut")
	big := strings.Repeat("f", 32<<10)
	s.NativeInbox = nativeInboxStub(map[string][]NativeMessage{participant: {
		nativeNoticeFixture("n1", big),
		nativeNoticeFixture("n2", "f_2 v1"),
	}})

	first := s.startupInbox(participant, "r_ncut", "", "")
	for _, want := range []string{
		"## 共享发现变化（机械通知）",
		"message_id=e-n1",
		"原文 32768 字节",
		"本次展示",
		"原文仍在 IOA",
	} {
		if !strings.Contains(first, want) {
			t.Fatalf("cut notice block misses %q:\n%s", want, first)
		}
	}
	if len(first) > inboxNoticeBudget {
		t.Fatalf("notice section is %d bytes, over the %d budget", len(first), inboxNoticeBudget)
	}
	if cursor := p.Store.NativeInboxCursor(participant); cursor != "n1" {
		t.Fatalf("cursor = %q, want n1", cursor)
	}

	second := s.startupInbox(participant, "r_ncut_2", "", "")
	if !strings.Contains(second, "f_2 v1") {
		t.Fatalf("notice behind the cut was not carried by the next run: %q", second)
	}
}

func TestNativeInboxKeepsLegacySayReferencesWithoutExpandingOrTruncatingTheMessage(t *testing.T) {
	m := NativeMessage{
		Kind: "say", FactRefs: []string{"f_a", "f_b"},
		Text: "正文" + legacyFactSeparator + "### f_a · host · 标题\n" + strings.Repeat("内容", 5000),
	}
	for _, line := range []string{formatNativeInboxMessage(m), formatNativeInboxMessageWithin(m, 512)} {
		if !strings.Contains(line, "正文") || !strings.Contains(line, "facts=f_a,f_b") || strings.Contains(line, "标题") {
			t.Fatalf("unexpected inbox body: %.250s", line)
		}
	}
	m.FactRefs = []string{"f_other"}
	if inboxBody(m) != m.Text {
		t.Fatal("ordinary message text was mistaken for a platform attachment")
	}
}
