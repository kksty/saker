package api

// The native IOA inbox is a projection-fed prompt section: the hub owns the
// records and the session→participant map, the API only renders them and moves
// the participant cursor. These tests stub the projection so the rendering,
// bounding, cursor and failure semantics are pinned without a live IOA server.

import (
	"fmt"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/model"
)

// nativeInboxStub filters the fixture list by participant and applies the
// cursor the same way the hub does: skip through the stored id, and start from
// the oldest retained row when the cursor is not found.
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
		// The prompt names the application identity (the v1 envelope event id),
		// which is what a reply quotes; the IOA transport id stays a cursor key.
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
	// The cursor lands on the last rendered row, not the first: a restarted run
	// must not replay m2.
	if cursor := p.Store.NativeInboxCursor(participant); cursor != "m2" {
		t.Fatalf("cursor = %q, want m2", cursor)
	}
	// The section is IOA-native mail, so it must not claim the closing sentence
	// belongs to the ledger inbox path.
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
	// An intent participant has no saved native mail of its own: the projection
	// filters by participant, and this run must not see the commander's mail.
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
	// The rows that did not fit ride the next run; the cursor makes them the
	// only ones supplied.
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
	big := strings.Repeat("x", 60<<10)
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

// A section that was built but whose cursor write failed must be injected (the
// text is the useful part) and the failure must be visible to the caller. A
// silent failure would replay the same mail on every later run.
func TestNativeInboxCursorFailureIsReported(t *testing.T) {
	s, p := newBindingServer(t)
	participant := collab.ParticipantID("in_fail")
	s.NativeInbox = nativeInboxStub(map[string][]NativeMessage{participant: {
		{IOAMessageID: "m1", From: "pt_in_peer", Text: "游标写不进去", Status: "saved"},
	}})
	// Close the ledger so the durable cursor write cannot commit.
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

// A projection read error must not fabricate a section; the error is returned so
// the caller logs it instead of silently pretending the inbox is empty.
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

// A sender whose session this project cannot attribute is stated as unknown, not
// silently rendered as an empty from= field: the message stays readable and the
// incomplete attribution is visible.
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

// nil NativeInbox is the bare-host/test configuration: no section, no cursor
// write, no ledger change.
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

// Fact notices keep their own block after the migration to IOA: they are
// pointers to record changes, not peer speech, and a burst must not crowd the
// conversation budget. The cursor covers both blocks in IOA order.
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

// The notice block has its own bound (8 rows); what does not fit stays in IOA
// and rides the next prompt through the cursor.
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

// The inbox block says what its rows are and that they are not facts — nothing
// about what authorizes work. Both blocks used to end with an authorization
// sentence (「也不构成新的授权」,「也不授权执行」): the classification AGENTS.md §2
// keeps out of prompt text, missed when the brief and the skills were cleaned,
// in a section the brief's zero-hit assertion never scans (operator, 2026-12-11).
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
		"按本参与者游标在此注入一次；不是事实。",
		"不是事实正文、不是对话；按 ID 读取当前状态、版本与证据。",
	} {
		if !strings.Contains(section, want) {
			t.Fatalf("inbox block lost what its rows are, %q:\n%s", want, section)
		}
	}
	// The brief holds a zero-hit assertion on「授权」; this section is appended
	// outside the brief, so it carries its own.
	if strings.Contains(section, "授权") {
		t.Fatalf("inbox block explains authorization:\n%s", section)
	}
}
