package store

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/kksty/saker/internal/model"
)

func (s *Store) NoteCompaction(id string, at time.Time) (model.Run, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.db.Runs {
		r := &s.db.Runs[i]
		if r.ID != id {
			continue
		}
		if at.IsZero() {
			at = time.Now()
		}
		r.Compactions++
		r.LastCompactionAt = &at
		r.Compacted = true
		r.CompactionUnknown = false
		return detachRun(*r), s.flushNoRev("run")
	}
	return model.Run{}, fmt.Errorf("run %s not found", id)
}

func (s *Store) NoteCompactionUnknown(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.db.Runs {
		r := &s.db.Runs[i]
		if r.ID != id {
			continue
		}
		if r.CompactionUnknown {
			return nil
		}
		r.CompactionUnknown = true
		return s.flushNoRev("run")
	}
	return fmt.Errorf("run %s not found", id)
}

func (s *Store) NoteAcceptance(id string, at time.Time, pass bool) (model.Run, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.db.Runs {
		r := &s.db.Runs[i]
		if r.ID != id {
			continue
		}
		if at.IsZero() {
			at = time.Now()
		}
		r.LastAcceptanceAt = &at
		if pass {
			r.DryEvalRounds = 0
		} else {
			r.DryEvalRounds++
		}
		return detachRun(*r), s.flushNoRev("run")
	}
	return model.Run{}, fmt.Errorf("run %s not found", id)
}

func (s *Store) RecommendHandoff(id, reason string) (model.Run, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.db.Runs {
		r := &s.db.Runs[i]
		if r.ID != id {
			continue
		}
		reason = strings.TrimSpace(reason)
		changed := !r.HandoffRecommended
		r.HandoffRecommended = true
		if reason != "" && !slices.Contains(r.HandoffReasons, reason) {
			r.HandoffReasons = append(r.HandoffReasons, reason)
			changed = true
		}
		if !changed {
			return detachRun(*r), nil
		}
		return detachRun(*r), s.flushNoRev("run")
	}
	return model.Run{}, fmt.Errorf("run %s not found", id)
}
