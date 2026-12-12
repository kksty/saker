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

// ClearSlotWaitersSeen drops the requests that are still the ones the caller
// saw: same participant, same recorded refusal time. The notice just written
// answers those. A second refusal that landed while the notice was being sent
// replaced that participant's row with a later At; it is a new request, and
// clearing it here would leave a free slot with a request nobody answers.
func (s *Store) ClearSlotWaitersSeen(intentID string, seen []model.SlotWaiter) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.db.Intents {
		in := &s.db.Intents[i]
		if in.ID != intentID || len(in.SlotWaiters) == 0 {
			continue
		}
		kept := make([]model.SlotWaiter, 0, len(in.SlotWaiters))
		for _, w := range in.SlotWaiters {
			if !sameSlotRequest(seen, w) {
				kept = append(kept, w)
			}
		}
		if len(kept) == len(in.SlotWaiters) {
			return nil
		}
		in.SlotWaiters = kept
		return s.flush("intent")
	}
	return nil
}

// sameSlotRequest answers whether w is one of the requests the caller saw. The
// time is compared with Equal: a row reloaded from disk has no monotonic
// reading, so == would report a fresh table as unchanged and fail.
func sameSlotRequest(seen []model.SlotWaiter, w model.SlotWaiter) bool {
	for _, s := range seen {
		if s.ParticipantID == w.ParticipantID && s.At.Equal(w.At) {
			return true
		}
	}
	return false
}
