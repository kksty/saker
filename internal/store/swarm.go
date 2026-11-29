package store

// Swarm (stigmergy) collaboration primitives. They are intentionally small: a
// claim is a reservation of an existing direction, not a run and not an
// execution permission. Dispatch still goes through StartIntentRun, which
// decides where and whether the direction actually runs.
//
// Registration itself reuses CreateIntent: the swarm API sets ClaimedBy on the
// row before the single create transaction, so "register + claim" and "register
// only" cannot race each other or leave a half-created direction.

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/model"
)

var (
	// ErrClaimUnavailable means the direction is not in a claimable state, is
	// held by an operator/commander decision, already has a claimant, or its
	// handoff has an owner. The API answers 409 and reports the current row;
	// silently taking it over would erase the other actor's decision.
	ErrClaimUnavailable = errors.New("意图当前不可认领")
	// ErrClaimNotHeld means the caller is not the recorded claimant. Releasing
	// someone else's claim would be a silent takeover.
	ErrClaimNotHeld = errors.New("没有被该参与者认领")
)

// ClaimableWork reports whether a direction may be reserved by an executor. It
// is the same predicate ClaimIntentForWork applies under the write lock, exported
// for the API's pre-check so a 409 can explain the current state without
// guessing.
func ClaimableWork(in model.Intent) bool {
	switch in.Status {
	case model.StatusPending, model.StatusFailed, model.StatusReviewFailed:
	default:
		return false
	}
	return !in.Hold && in.ClaimedBy == "" && in.HandoffOperation == ""
}

// HasParticipantClaim distinguishes a reserved intent from a claimed row
// owned by dispatch bookkeeping.
func HasParticipantClaim(in model.Intent) bool {
	_, participant := collab.IntentIDFromParticipant(in.ClaimedBy)
	return in.Status == model.StatusClaimed && participant
}

// ClaimIntentForWork reserves one pending/failed/review-failed direction for a
// participant. The predicate and the mutation run under the store write lock, so
// two concurrent claims cannot both win; a hold that lands between a read and
// this call makes the claim fail instead of clearing the stop.
func (s *Store) ClaimIntentForWork(id, by string) (model.Intent, bool, error) {
	by = strings.TrimSpace(by)
	if by == "" {
		return model.Intent{}, false, fmt.Errorf("%w：缺少认领者", ErrClaimUnavailable)
	}
	out, ok, err := s.UpdateIntentWhen(id, ClaimableWork, func(in *model.Intent) {
		in.Status = model.StatusClaimed
		in.ClaimedBy = by
		// A claim is one generation of the direction. Dispatch reuses this
		// number instead of incrementing it a second time, so the run and the
		// claim of a pre-claimed direction report the same generation.
		in.Attempts++
		in.Aborted = false
	})
	if err != nil {
		return model.Intent{}, false, err
	}
	return out, ok, nil
}

// ReleaseIntentClaim gives a claimed direction back to the pending queue. Only
// the recorded claimant may release it. Sources, notes, prior runs and produced
// facts stay on the row and in the ledger: a release changes who is expected to
// pick the direction up, not what it is built on.
func (s *Store) ReleaseIntentClaim(id, by string) (model.Intent, bool, error) {
	by = strings.TrimSpace(by)
	if by == "" {
		return model.Intent{}, false, fmt.Errorf("%w：缺少认领者", ErrClaimNotHeld)
	}
	out, ok, err := s.UpdateIntentWhen(id, func(in model.Intent) bool {
		return in.Status == model.StatusClaimed && in.ClaimedBy == by && in.HandoffOperation == ""
	}, func(in *model.Intent) {
		in.Status = model.StatusPending
		in.ClaimedBy = ""
		in.UpdatedAt = time.Now()
	})
	if err != nil {
		return model.Intent{}, false, err
	}
	return out, ok, nil
}

// SubscribeIntent appends explicit edges to one live direction. The subscription
// cursor is the journal head at this commit, so adding a subscription does not
// replay the target's earlier registration/claim history; only later changes
// travel through the explicit edge.
func (s *Store) SubscribeIntent(id string, intentIDs, factIDs, entities []string) (model.Intent, bool, error) {
	return s.UpdateIntentWhen(id, func(in model.Intent) bool {
		return !model.Settled(in.Status)
	}, func(in *model.Intent) {
		head := uint64(0)
		if s.db.Memory != nil {
			head = s.db.Memory.Seq
		}
		if len(intentIDs) > 0 && in.SubscriptionCursors == nil {
			in.SubscriptionCursors = map[string]uint64{}
		}
		for _, target := range intentIDs {
			if target == "" {
				continue
			}
			in.SubscribedIntentIDs = appendUniqueString(in.SubscribedIntentIDs, target)
			if _, ok := in.SubscriptionCursors[target]; !ok {
				in.SubscriptionCursors[target] = head
			}
		}
		for _, factID := range factIDs {
			in.ContextFactIDs = appendUniqueString(in.ContextFactIDs, factID)
		}
		for _, entity := range entities {
			in.InterestEntityRefs = appendUniqueString(in.InterestEntityRefs, entity)
		}
		in.ContextVersion++
	})
}

func appendUniqueString(list []string, value string) []string {
	if value == "" {
		return list
	}
	for _, existing := range list {
		if existing == value {
			return list
		}
	}
	return append(list, value)
}
