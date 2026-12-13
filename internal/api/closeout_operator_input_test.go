package api

// The closeout read is the one place the commander learns "this round exists
// because a person spoke". docs/05 §3 records three separate failures this test
// pins:
//
//  1. hasOperatorInput returned false for a projection read error, so "could not
//     read" and "nothing queued" were the same answer;
//  2. any non-notice row made the round claim it had a message to act on, even
//     when the prompt's own bounds did not list it;
//  3. the cursor/NoteInjected write proves only that a section was constructed.
//     Archiving, session creation and the run request can still fail, so a
//     construction record must not be counted as "the model read it".
//
// The four read states are covered separately: queue empty, read failure, rows
// queued, and rows actually listed in this round. Sender attribution stays the
// record's: a row from an unfamiliar or mechanical sender is classified by its
// kind, not by who claims to have written it.

import (
	"fmt"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/model"
)

// A non-notice row queued for the commander.
func operatorQueueRow(id, from, text string) NativeMessage {
	return NativeMessage{
		IOAMessageID: id, EventID: "e-" + id, From: from,
		To: collab.CommanderID, Text: text, Status: "saved",
	}
}

func TestOperatorInputReadStates(t *testing.T) {
	t.Run("queue empty is known, not unknown", func(t *testing.T) {
		s, _ := newBindingServer(t)
		s.NativeInbox = nativeInboxStub(nil)
		state := s.operatorInputState()
		if state.Err != nil || state.Unreadable() {
			t.Fatalf("empty queue read error: %v", state.Err)
		}
		if state.Messages != 0 || state.Queued() {
			t.Fatalf("empty queue = %+v", state)
		}
		if got := closedRoundPrefix(true, state, inboxInjection{}); got != "" {
			t.Fatalf("empty queue produced a closed-round section: %q", got)
		}
	})

	t.Run("read failure is not an empty queue", func(t *testing.T) {
		s, _ := newBindingServer(t)
		s.NativeInbox = func(participant, after string) ([]NativeMessage, error) {
			return nil, fmt.Errorf("IOA 投影不可用")
		}
		state := s.operatorInputState()
		if state.Err == nil || !state.Unreadable() {
			t.Fatalf("projection error was swallowed: %+v", state)
		}
		if state.Queued() {
			t.Fatalf("an unread queue was reported as queued: %+v", state)
		}
		got := closedRoundPrefix(true, state, inboxInjection{})
		if got != closedRoundInputUnreadableSection {
			t.Fatalf("read failure section = %q", got)
		}
		if strings.Contains(got, "队列里有操作员/执行者消息") {
			t.Fatalf("a failed read claimed a message is queued: %q", got)
		}
	})

	t.Run("queued rows are counted from the record", func(t *testing.T) {
		s, _ := newBindingServer(t)
		s.NativeInbox = nativeInboxStub(map[string][]NativeMessage{
			collab.CommanderID: {
				// A mechanical notice is bookkeeping, whatever it says.
				{IOAMessageID: "n1", From: model.NoticeSenderID, Kind: model.NoticeKindFact, Text: "f_a v2", Status: "saved"},
				// A conversation row is classified by its kind/content type. The
				// sender field does not decide it: an unfamiliar sender still
				// speaks.
				operatorQueueRow("m1", "pt_in_unfamiliar", "换只读的方式再看一次"),
			},
		})
		state := s.operatorInputState()
		if state.Err != nil || state.Messages != 1 || state.Notices != 1 || !state.Queued() {
			t.Fatalf("queued state = %+v", state)
		}
		if got := closedRoundPrefix(true, state, inboxInjection{ConversationShown: true}); got != closedRoundSection {
			t.Fatalf("listed conversation section = %q", got)
		}
		// Queued but not listed this round (bounds, empty body, read race): the
		// prompt must not tell the commander it acted on a message that is not
		// in front of it.
		held := closedRoundPrefix(true, state, inboxInjection{})
		if held != closedRoundHeldSection {
			t.Fatalf("unlisted conversation section = %q", held)
		}
		if strings.Contains(held, "按这些消息和当前有效指令处理") {
			t.Fatalf("unlisted conversation claimed to be actionable: %q", held)
		}
	})

	t.Run("this round lists the queued conversation", func(t *testing.T) {
		s, p := newBindingServer(t)
		s.NativeInbox = nativeInboxStub(map[string][]NativeMessage{
			collab.CommanderID: {operatorQueueRow("m1", collab.OperatorID, "换只读的方式再看一次")},
		})
		openTestJournal(t, s, "r_listed")
		defer s.closeJournal("r_listed")
		state := s.operatorInputState()
		injection := s.startupInboxDetailed(collab.CommanderID, "r_listed")
		if !injection.ConversationShown || !strings.Contains(injection.Text, "换只读的方式再看一次") {
			t.Fatalf("listed injection = %+v", injection)
		}
		if injected := closedRoundPrefix(true, state, injection); injected != closedRoundSection {
			t.Fatalf("listed round section = %q", injected)
		}
		// The cursor advanced with the listing: the same row does not ride the
		// next round again.
		if s.operatorInputState().Queued() {
			t.Fatal("listed row stayed queued")
		}
		if cursor := p.Store.NativeInboxCursor(collab.CommanderID); cursor != "m1" {
			t.Fatalf("cursor = %q, want m1", cursor)
		}
	})

	t.Run("not closed never claims an operator message", func(t *testing.T) {
		s, _ := newBindingServer(t)
		s.NativeInbox = nativeInboxStub(map[string][]NativeMessage{
			collab.CommanderID: {operatorQueueRow("m1", collab.OperatorID, "补充一句")},
		})
		state := s.operatorInputState()
		if got := closedRoundPrefix(false, state, inboxInjection{ConversationShown: true}); got != "" {
			t.Fatalf("an open project got a closed-round section: %q", got)
		}
	})
}

// The construction record is a run journal event, not a second read state: it
// says the section was built, and the cursor advances at the same moment. The
// test also fixes that a second round does not replay the row.
func TestInboxConstructionIsJournaledAndNotCountedAsRead(t *testing.T) {
	s, p := newBindingServer(t)
	participant := collab.CommanderID
	s.NativeInbox = nativeInboxStub(map[string][]NativeMessage{
		participant: {operatorQueueRow("m1", collab.OperatorID, "换只读的方式再看一次")},
	})
	openTestJournal(t, s, "r_close")
	defer s.closeJournal("r_close")

	state := s.operatorInputState()
	if !state.Queued() {
		t.Fatalf("fixture is not queued: %+v", state)
	}
	injection := s.startupInboxDetailed(participant, "r_close")
	if !injection.ConversationShown || !strings.Contains(injection.Text, "换只读的方式再看一次") {
		t.Fatalf("injection = %+v", injection)
	}
	if prefix := closedRoundPrefix(true, state, injection); prefix != closedRoundSection {
		t.Fatalf("listed round section = %q", prefix)
	}
	// Construction is recorded exactly once. It records the section, not a
	// submitted model request: no kind=input event exists yet.
	lines := readJournalFileLines(t, s.DataDir, "r_close")
	if len(lines) != 1 || lines[0]["kind"] != "injected" || lines[0]["source"] != "message" {
		t.Fatalf("construction record = %v", lines)
	}
	// The cursor advanced with the construction; a second round has nothing to
	// list and must not replay the text.
	if again := s.startupInboxDetailed(participant, "r_close_2"); again.Text != "" || again.ConversationShown {
		t.Fatalf("second round replayed the row: %+v", again)
	}
	if state := s.operatorInputState(); state.Queued() {
		t.Fatalf("cursor did not move past the constructed row: %+v", state)
	}
	if cursor := p.Store.NativeInboxCursor(participant); cursor != "m1" {
		t.Fatalf("cursor = %q, want m1", cursor)
	}
}

// A read failure must not make an explicitly resumable closed project look
// finished: the resume guard and the console read the same unknown marker.
func TestUnreadableOperatorQueueKeepsResumeAvailable(t *testing.T) {
	s, _ := newBindingServer(t)
	seedStampedGoal(t, s.Store)
	s.AutoPause("目标已完成：测试自动暂停")
	s.NativeInbox = func(participant, after string) ([]NativeMessage, error) {
		return nil, fmt.Errorf("IOA 投影不可用")
	}
	facts := s.projectFactsLocked()
	if !facts.UnreadUnknown {
		t.Fatalf("read failure was reported as a known count: %+v", facts)
	}
	if !facts.continuable() {
		t.Fatal("a project with an unreadable message queue was treated as finished")
	}
	actions := s.projectActionsLocked()
	for _, action := range actions.Actions {
		if action.ID == actionResume && !action.Enabled {
			t.Fatalf("resume refused on an unreadable queue: %+v", action)
		}
	}

	// A readable, empty queue is still a closed project with nothing to do.
	empty, _ := newBindingServer(t)
	seedStampedGoal(t, empty.Store)
	empty.AutoPause("目标已完成：测试自动暂停")
	empty.NativeInbox = nativeInboxStub(nil)
	if empty.projectFactsLocked().UnreadUnknown {
		t.Fatal("an empty queue was reported as unknown")
	}
	if empty.projectFactsLocked().continuable() {
		t.Fatal("an empty queue was reported as resumable work")
	}
}
