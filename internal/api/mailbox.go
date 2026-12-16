package api

// The prompt inbox is the IOA-native mail the target could not receive live.
// Messages live in IOA; the ledger keeps only the per-participant injection
// cursor and the journal event that says which text rode which prompt. There is
// no ledger message queue left to merge, so this file is the one start-up
// section, shared by a commander round and an executor dispatch.

import (
	"log"
	"net/http"
	"strings"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/model"
)

// inboxLimit bounds how many native messages one run carries. The rest stay in
// IOA and ride later runs, so a backlog cannot turn a prompt into the whole
// conversation.
const inboxLimit = 10
const inboxByteBudget = 128 << 10

// Mechanical notices are references, not conversation. They get their own
// bounded block so a burst of fact changes cannot consume the ten message slots
// and starve an operator instruction or a peer question.
const (
	inboxNoticeLimit  = 8
	inboxNoticeBudget = 16 << 10
)

// liveCommanderRun is the commander round that is running right now, if any.
// It is the only condition under which IOA can reach the commander mid-turn.
func (s *Server) liveCommanderRun() (model.Run, bool) {
	for _, r := range s.Store.Runs() {
		if r.Purpose == "commander" && r.Status == model.RunRunning {
			return r, true
		}
	}
	return model.Run{}, false
}

// inboxInjection is one startup read: the rendered text plus what it actually
// listed. ConversationShown is deliberately separate from "a non-notice row is
// queued": only a listed row is in front of the model, and only the cursor
// advances for listed rows. A caller deciding how to scope a round reads this
// result, not a second projection read that could disagree with the text.
type inboxInjection struct {
	Text              string
	ConversationShown bool
	NoticesShown      int
	// ReadFailed records that the projection read failed. The section is then
	// empty, which is not the same as "nothing queued": a round must not claim
	// the queue was empty when it could not be read.
	ReadFailed bool
}

// startupInboxDetailed is the single explicit-start entry for a registered run:
// it renders the participant's saved IOA-native mail, advances the cursor and
// journals the construction once. The commander round and an executor dispatch
// differ only in the participant and the optional prefix; keeping the audit here
// is what makes the two call sites one flow instead of two concatenations that
// can drift.
//
// The journal event proves the section was built, not that a model request was
// made: archiving, session creation and the dispatch can still fail. Callers
// that need to say what the model could read must use the returned counts.
func (s *Server) startupInboxDetailed(participant, runID string) inboxInjection {
	built := s.buildNativeInbox(participant)
	if built.ReadErr != nil {
		log.Printf("run %s：IOA 原生未读消息注入失败（%s）：%v", runID, participant, built.ReadErr)
	}
	if built.Section != "" {
		s.NoteInjected(runID, "message", "", len(built.Section), "native_inbox")
	}
	if built.CursorErr != nil {
		log.Printf("run %s：推进参与者 %s 的 IOA 游标失败：%v", runID, participant, built.CursorErr)
	}
	return inboxInjection{
		Text:              built.Section,
		ConversationShown: built.MessagesShown > 0,
		NoticesShown:      built.NoticesShown,
		ReadFailed:        built.ReadErr != nil,
	}
}

// startupInbox is startupInboxDetailed with the caller's prefix prepended. The
// prefix is composed outside the journaled section on purpose: it explains why
// the round exists, while the injection record is about the mail that rode it.
func (s *Server) startupInbox(participant, runID, prefix, _ string) string {
	return prefix + s.startupInboxDetailed(participant, runID).Text
}

// actorOf resolves who is speaking on the console API. The gate stamps
// X-Saker-Actor from the agent token (cmd/saker auth.wrap), so a harness write is
// attributed to the commander even when the model forgets the header; a request
// on the operator credential stays the operator. The header remains a claim
// about the speaker, not a second security boundary.
func actorOf(r *http.Request) string {
	if r != nil && strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Saker-Actor")), collab.CommanderID) {
		return collab.CommanderID
	}
	return collab.OperatorID
}

// senderOf is the sender for a message action: an agent request carries a
// verified identity, a console request carries only the claim above.
func senderOf(r *http.Request) string {
	if id, ok := identityOf(r); ok {
		return id.ParticipantID
	}
	return actorOf(r)
}

// quotedMessage is what a reply may cite. ID is the IOA transport id the edge
// needs; the application id the prompt showed is what the caller passes in.
type quotedMessage struct {
	ID   string
	From string
	To   string
	Kind string
	Text string
}

// resolveQuoted resolves one quoted identity through the IOA projection. The
// prompt shows the application identity (envelope event id); a harness-native
// record may also be quoted by its transport id. An unknown id stays unknown: a
// reply must not be accepted against a message nobody can verify.
func (s *Server) resolveQuoted(id string) (quotedMessage, bool) {
	native, ok := s.nativeMessageByID(strings.TrimSpace(id))
	if !ok {
		return quotedMessage{}, false
	}
	return quotedMessage{ID: native.IOAMessageID, From: native.From, To: native.To, Kind: native.Kind, Text: native.Text}, true
}
