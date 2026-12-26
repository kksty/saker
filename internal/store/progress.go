package store

import (
	"encoding/json"
	"slices"
	"time"

	"github.com/kksty/saker/internal/model"
)

type RoundProgress struct {
	Rounds        int
	Escalate      bool
	Activity      int
	Knowledge     int
	Acceptance    int
	NewFacts      int
	NewEvidence   int
	NewProofs     int
	NewReceipts   int
	NewIntents    int
	ClosedIntents int
	Opened        int
	Parked        int
	Stopped       int
}

func (s *Store) ObserveDecisionRound(limit int) (RoundProgress, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	mem := Memory{Epoch: s.readEpoch, Checkpoints: map[string]Checkpoint{}}
	if s.db.Memory != nil {
		mem = *s.db.Memory
	}
	out := RoundProgress{}
	firstProofs := make(map[string]struct{})
	facts := make(map[string]model.Fact, len(s.db.Facts))
	for _, f := range s.db.Facts {
		facts[f.ID] = f
	}
	proved := make(map[string]bool)
	for i := range s.db.Reviews {
		review := s.db.Reviews[i]
		if proved[review.FactID] {
			continue
		}
		if _, ok := model.CurrentProof(facts[review.FactID], s.db.Reviews[i:i+1]); ok {
			proved[review.FactID] = true
			firstProofs[review.ID] = struct{}{}
		}
	}
	for _, c := range mem.History {
		if c.Seq <= mem.StallThrough {
			continue
		}
		switch {
		case c.Kind == "fact" && c.Operation == "create":
			out.NewFacts++
		case c.Kind == "evidence" && c.Operation == "create":
			out.NewEvidence++
		case c.Kind == "intent" && c.Operation == "create":
			out.NewIntents++
		case c.Kind == "goal" && (c.Operation == "create" || c.Operation == "update"):
			var row model.Goal
			if json.Unmarshal(c.Value, &row) == nil && row.Met && (c.Operation == "create" || goalReceiptChanged(c.Fields)) {
				out.NewReceipts++
			}
		case c.Kind == "review" && c.Operation == "create":
			if _, ok := firstProofs[c.ID]; ok {
				out.NewProofs++
			}
		case c.Kind == "intent" && c.Operation == "update" && slices.Contains(c.Fields, "status"):
			var row model.Intent
			if json.Unmarshal(c.Value, &row) != nil {
				continue
			}
			switch row.Status {
			case model.StatusDone:
				out.ClosedIntents++
			case model.StatusParked:
				mem.StallParked++
			case model.StatusPending:
				if row.StoppedBy != "" || row.StoppedReason != "" {
					mem.StallStopped++
				}
			}
		}
	}
	totalEvents := 0
	for _, r := range s.db.Runs {
		totalEvents += r.Events
	}
	out.Activity = totalEvents - mem.StallActivityBase
	if out.Activity < 0 {
		out.Activity = 0
	}
	mem.StallActivityBase = totalEvents
	out.Knowledge = out.NewFacts + out.NewEvidence
	out.Acceptance = out.NewProofs + out.ClosedIntents + out.NewReceipts
	progressed := out.Acceptance > 0
	if progressed {
		mem.StallRounds = 0
		mem.StallDirections = 0
		mem.StallParked, mem.StallStopped = 0, 0
		mem.StallEscalated = false
	} else {
		mem.StallRounds++
		mem.StallDirections += out.NewIntents
	}
	out.Opened = mem.StallDirections
	out.Parked, out.Stopped = mem.StallParked, mem.StallStopped
	out.Rounds = mem.StallRounds
	if !progressed && limit > 0 && mem.StallRounds >= limit && !mem.StallEscalated {
		mem.StallEscalated = true
		out.Escalate = true
	}
	now := time.Now().UTC()
	mem.LastRoundActivity, mem.LastRoundKnowledge, mem.LastRoundAcceptance = out.Activity, out.Knowledge, out.Acceptance
	mem.LastRoundAt = &now
	mem.StallThrough = mem.Seq
	s.db.Memory = &mem
	return out, s.flushNoRev("memory")
}

func goalReceiptChanged(fields []string) bool {
	for _, field := range []string{"met", "completed_at", "met_by_run_id", "coverage_receipt", "evidence_id", "note", "from", "from_claim_versions"} {
		if slices.Contains(fields, field) {
			return true
		}
	}
	return false
}

func (s *Store) StallRounds() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db.Memory == nil {
		return 0
	}
	return s.db.Memory.StallRounds
}
