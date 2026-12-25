package api

import (
	"context"
	"sync"
)

type postRecorder struct {
	mu    sync.Mutex
	posts []PostMessageRequest
	byID  map[string]NativeMessage
	err   error
}

func (r *postRecorder) fn(_ context.Context, req PostMessageRequest) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		return "", r.err
	}
	r.posts = append(r.posts, req)
	if r.byID == nil {
		r.byID = make(map[string]NativeMessage, len(r.posts))
	}
	ioaID := "ioa-" + req.EventID
	r.byID[req.EventID] = NativeMessage{
		IOAMessageID: ioaID, EventID: req.EventID,
		From: req.From, To: req.ToParticipantID, Kind: req.Kind, Text: req.Text,
		FactRefs: req.FactRefs, InReplyTo: req.InReplyTo,
		ReplyTo: req.ReplyTo, Interrupt: req.Interrupt, Chain: append([]string(nil), req.Chain...),
	}
	return ioaID, nil
}

func (r *postRecorder) lookup(id string) (NativeMessage, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	msg, ok := r.byID[id]
	return msg, ok
}

func (r *postRecorder) all() []PostMessageRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]PostMessageRequest(nil), r.posts...)
}

func (r *postRecorder) last() PostMessageRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.posts) == 0 {
		return PostMessageRequest{}
	}
	return r.posts[len(r.posts)-1]
}

func installPostRecorder(s *Server) *postRecorder {
	r := &postRecorder{}
	s.PostMessage = r.fn
	if s.NativeMessageLookup == nil {
		s.NativeMessageLookup = r.lookup
	}
	return r
}
