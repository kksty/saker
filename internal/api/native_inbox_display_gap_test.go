package api

import (
	"fmt"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/model"
)

func nativeNoticeFixture(id, text string) NativeMessage {
	return NativeMessage{
		IOAMessageID: id,
		EventID:      "e-" + id,
		From:         model.NoticeSenderID,
		Kind:         model.NoticeKindFact,
		Text:         text,
		Status:       "saved",
	}
}

func TestNativeInboxPartialNoticePrefixAnnouncesTheWaitingConversation(t *testing.T) {
	s, p := newBindingServer(t)
	participant := collab.ParticipantID("in_gap")
	msgs := make([]NativeMessage, 0, 10)
	for i := 1; i <= 9; i++ {
		msgs = append(msgs, nativeNoticeFixture(fmt.Sprintf("n%d", i), fmt.Sprintf("f_%d v1", i)))
	}
	msgs = append(msgs, NativeMessage{
		IOAMessageID: "m1", EventID: "e1", From: "pt_in_peer", FromTitle: "同伴意图",
		Text: "请回复这条对话", InReplyTo: "m0", Status: "saved",
	})
	s.NativeInbox = nativeInboxStub(map[string][]NativeMessage{participant: msgs})

	first := s.startupInbox(participant, "r_gap_1", "", "")
	for i := 1; i <= 8; i++ {
		if !strings.Contains(first, fmt.Sprintf("f_%d v1", i)) {
			t.Fatalf("first prompt lost notice %d:\n%s", i, first)
		}
	}
	if strings.Contains(first, "f_9 v1") || strings.Contains(first, "请回复这条对话") {
		t.Fatalf("first prompt crossed the notice cap:\n%s", first)
	}
	if !strings.Contains(first, "## 未读消息（IOA）") {
		t.Fatalf("first prompt hid the waiting conversation block:\n%s", first)
	}
	if !strings.Contains(first, "还有 1 条普通消息未展示") {
		t.Fatalf("first prompt does not say a conversation is still waiting:\n%s", first)
	}
	if !strings.Contains(first, "列 8/9 条") {
		t.Fatalf("notice count line missing:\n%s", first)
	}
	if cursor := p.Store.NativeInboxCursor(participant); cursor != "n8" {
		t.Fatalf("cursor = %q, want n8 (the last row that fit)", cursor)
	}

	second := s.startupInbox(participant, "r_gap_2", "", "")
	if !strings.Contains(second, "f_9 v1") || !strings.Contains(second, "请回复这条对话") {
		t.Fatalf("second prompt did not carry the waiting rows:\n%s", second)
	}
	if !strings.Contains(second, "## 未读消息（IOA）") {
		t.Fatalf("second prompt lost the conversation block:\n%s", second)
	}
	if cursor := p.Store.NativeInboxCursor(participant); cursor != "m1" {
		t.Fatalf("cursor = %q, want m1", cursor)
	}

	third := s.startupInbox(participant, "r_gap_3", "", "")
	if third != "" {
		t.Fatalf("third prompt repeated an already-read section: %q", third)
	}
	if cursor := p.Store.NativeInboxCursor(participant); cursor != "m1" {
		t.Fatalf("empty run moved the cursor to %q", cursor)
	}
}

func TestNativeInboxConversationCapStillBounded(t *testing.T) {
	s, p := newBindingServer(t)
	participant := collab.ParticipantID("in_gap_bulk")
	msgs := make([]NativeMessage, 0, 13)
	for i := 1; i <= 13; i++ {
		msgs = append(msgs, NativeMessage{
			IOAMessageID: fmt.Sprintf("m%d", i), EventID: fmt.Sprintf("e%d", i),
			From: "pt_in_peer", Text: fmt.Sprintf("第 %d 条", i), Status: "saved",
		})
	}
	s.NativeInbox = nativeInboxStub(map[string][]NativeMessage{participant: msgs})

	first := s.startupInbox(participant, "r_gap_b1", "", "")
	if !strings.Contains(first, "message_id=e10") || strings.Contains(first, "message_id=e11") {
		t.Fatalf("message cap not applied:\n%s", first)
	}
	if !strings.Contains(first, "列 10/13 条") {
		t.Fatalf("message count line missing:\n%s", first)
	}
	if cursor := p.Store.NativeInboxCursor(participant); cursor != "m10" {
		t.Fatalf("cursor = %q, want m10", cursor)
	}
	second := s.startupInbox(participant, "r_gap_b2", "", "")
	if !strings.Contains(second, "message_id=e11") || !strings.Contains(second, "message_id=e13") {
		t.Fatalf("leftover rows were not carried: %q", second)
	}
	if cursor := p.Store.NativeInboxCursor(participant); cursor != "m13" {
		t.Fatalf("cursor = %q, want m13", cursor)
	}
}
