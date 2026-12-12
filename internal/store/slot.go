package store

import (
	"time"

	"github.com/kksty/saker/internal/model"
)

// AddSlotWaiter records that a participant tried to start a direction and a
// concurrency cap refused it. One row per participant per intent: a later
// attempt from a newer run replaces the address, because that is where the
// notification should arrive. The intent row is the durable place for this: a
// restart keeps the request, and the same transition that starts, parks or
// settles the direction clears it.
func (s *Store) AddSlotWaiter(intentID string, w model.SlotWaiter) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.db.Intents {
		in := &s.db.Intents[i]
		if in.ID != intentID {
			continue
		}
		if w.At.IsZero() {
			w.At = time.Now()
		}
		replaced := false
		for j := range in.SlotWaiters {
			if in.SlotWaiters[j].ParticipantID != w.ParticipantID {
				continue
			}
			in.SlotWaiters[j] = w
			replaced = true
			break
		}
		if !replaced {
			in.SlotWaiters = append(in.SlotWaiters, w)
		}
		return s.flush("intent")
	}
	return nil
}

// ClearSlotWaiters drops every slot request on one direction.
func (s *Store) ClearSlotWaiters(intentID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.db.Intents {
		in := &s.db.Intents[i]
		if in.ID != intentID || len(in.SlotWaiters) == 0 {
			continue
		}
		in.SlotWaiters = nil
		return s.flush("intent")
	}
	return nil
}
