package api

import (
	"context"
	"sync"
)

// postRecorder is the shared IOA write fake for API tests. Messages are IOA-only
// now, so the recorded PostMessageRequest is the proof of what a handler sent.
// It also keeps the writes by application id: the fake server has no IOA
// projection, so without that read sendOutgoing's replay/conflict path would
// never run in this package even though production wires it (cmd/saker/hub.go).
type postRecorder struct {
	mu      sync.Mutex
	posts   []PostMessageRequest
	byID    map[string]NativeMessage
	err     error
	failFor map[string]error
}

func (r *postRecorder) fn(_ context.Context, req PostMessageRequest) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		return "", r.err
	}
	if err := r.failFor[req.ToParticipantID]; err != nil {
		return "", err
	}
	r.posts = append(r.posts, req)
	if r.byID == nil {
		r.byID = make(map[string]NativeMessage, len(r.posts))
	}
	ioaID := "ioa-" + req.EventID
	// The same shape the hub's projection returns: the write's own From/To/Kind/
	// Text/FactRefs, keyed by the application (event) id the sender chose.
	r.byID[req.EventID] = NativeMessage{
		IOAMessageID: ioaID, EventID: req.EventID,
		From: req.From, To: req.ToParticipantID, Kind: req.Kind, Text: req.Text,
		FactRefs: req.FactRefs, InReplyTo: req.InReplyTo,
	}
	return ioaID, nil
}

// lookup is the projection read for the writes above: the record one event id
// produced, if this fake wrote it.
func (r *postRecorder) lookup(id string) (NativeMessage, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	msg, ok := r.byID[id]
	return msg, ok
}

// seed puts one already-delivered record in the projection without counting it
// as a write this test made: a retry that reuses its id must see it.
func (r *postRecorder) seed(msg NativeMessage) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.byID == nil {
		r.byID = make(map[string]NativeMessage)
	}
	r.byID[msg.EventID] = msg
}

func (r *postRecorder) all() []PostMessageRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]PostMessageRequest(nil), r.posts...)
}

// fail makes the next writes return err. A test clears it with fail(nil).
func (r *postRecorder) fail(err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.err = err
}

// failTo makes writes addressed to one participant fail while the rest proceed,
// so a test can keep the recipient half of a send and break only its notice.
func (r *postRecorder) failTo(participant string, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.failFor == nil {
		r.failFor = make(map[string]error)
	}
	r.failFor[participant] = err
}

func (r *postRecorder) last() PostMessageRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.posts) == 0 {
		return PostMessageRequest{}
	}
	return r.posts[len(r.posts)-1]
}

// installPostRecorder wires a recorder into one server and returns it. The
// projection read is installed only when the test has not provided its own:
// a test that models a stale or richer projection keeps that answer.
func installPostRecorder(s *Server) *postRecorder {
	r := &postRecorder{}
	s.PostMessage = r.fn
	if s.NativeMessageLookup == nil {
		s.NativeMessageLookup = r.lookup
	}
	return r
}
