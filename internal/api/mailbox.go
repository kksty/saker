package api

import (
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
)

const inboxLimit = 10
const inboxByteBudget = 32 << 10

func inboxDeliveryObserved(ev executor.Event) bool {
	return ev.Kind != "" && ev.Kind != executor.KindPrompt
}

const (
	inboxNoticeLimit  = 8
	inboxNoticeBudget = 16 << 10
)

func (s *Server) liveCommanderRun() (model.Run, bool) {
	for _, r := range s.Store.Runs() {
		if r.Purpose == "commander" && r.Status == model.RunRunning {
			return r, true
		}
	}
	return model.Run{}, false
}

type inboxInjection struct {
	Text              string
	ConversationShown bool
	NoticesShown      int
	ReadFailed        bool
	Participant       string
	Cursor            string
}

func (s *Server) startupInboxDetailed(participant, runID string) inboxInjection {
	built := s.buildNativeInbox(participant)
	if built.ReadErr != nil {
		log.Printf("run %s：IOA 原生未读消息注入失败（%s）：%v", runID, participant, built.ReadErr)
	}
	if built.Section != "" {
		s.NoteInjected(runID, "message", "", len(built.Section), "native_inbox")
		s.Metrics.MessageStage("prompt_built", runID, built.MessageIDs, time.Now())
	}
	return inboxInjection{
		Text:              built.Section,
		ConversationShown: built.MessagesShown > 0,
		NoticesShown:      built.NoticesShown,
		ReadFailed:        built.ReadErr != nil,
		Participant:       participant,
		Cursor:            built.Cursor,
	}
}

func (s *Server) commitInbox(inj inboxInjection) {
	if inj.Participant == "" || inj.Cursor == "" {
		return
	}
	if err := s.Store.SetNativeInboxCursor(inj.Participant, inj.Cursor); err != nil {
		log.Printf("推进参与者 %s 的 IOA 游标到 %s 失败：%v", inj.Participant, inj.Cursor, err)
	}
}

func (s *Server) startupInbox(participant, runID, prefix, _ string) string {
	inj := s.startupInboxDetailed(participant, runID)
	s.commitInbox(inj)
	return prefix + inj.Text
}

func actorOf(r *http.Request) string {
	if r != nil && strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Saker-Actor")), collab.CommanderID) {
		return collab.CommanderID
	}
	return collab.OperatorID
}

func dispatchActorOf(r *http.Request) string {
	if id, ok := identityOf(r); ok {
		return id.ParticipantID
	}
	return actorOf(r)
}

func senderOf(r *http.Request) string {
	if id, ok := identityOf(r); ok {
		return id.ParticipantID
	}
	return actorOf(r)
}

type quotedMessage struct {
	ID      string
	EventID string
	From    string
	To      string
	Kind    string
	Text    string
}

func (s *Server) resolveQuoted(id string) (quotedMessage, bool) {
	native, ok := s.nativeMessageByID(strings.TrimSpace(id))
	if !ok {
		return quotedMessage{}, false
	}
	return quotedMessage{ID: native.IOAMessageID, EventID: strings.TrimSpace(native.EventID),
		From: native.From, To: native.To, Kind: native.Kind, Text: native.Text}, true
}
