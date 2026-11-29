package swarm

import (
	"strings"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/retrieval"
	"github.com/kksty/saker/internal/store"
)

// Feed pages through ledger publications, including records without recipients.
// Each page resolves its IDs again so a stale cursor cannot expose a withdrawn
// or superseded assertion.
type Feed struct {
	Records []FeedRecord `json:"records"`
	retrieval.PageInfo
}

type FeedRecord struct {
	Output
	IntentID string `json:"intent_id,omitempty"`
	Summary  string `json:"summary,omitempty"`
}

func BuildFeed(st *store.Store, reviewsDisabled bool, cursor string, limit int) (Feed, error) {
	page, err := retrieval.Facts(st, retrieval.FactQuery{Cursor: cursor, Limit: limit})
	if err != nil {
		return Feed{}, err
	}
	out := Feed{Records: make([]FeedRecord, 0, len(page.Facts)), PageInfo: page.PageInfo}
	for _, row := range page.Facts {
		fact, version, ok := st.FactVersion(row.ID)
		if !ok {
			out.Records = append(out.Records, FeedRecord{Output: Output{
				ID: row.ID, Kind: row.Kind, Status: "missing", ReviewLabel: "记录缺失",
				CreatedAt: formatTime(row.CreatedAt),
			}})
			continue
		}
		rec := FeedRecord{Output: Output{
			ID: fact.ID, Kind: fact.Kind, Title: visibleFactTitle(fact), Status: fact.Status,
			ReviewLabel: ReviewLabel(fact, reviewsDisabled), ClaimVersion: fact.ClaimVersion,
			RecordVersion: version, CreatedAt: formatTime(fact.CreatedAt),
		}, IntentID: fact.IntentID}
		if visibleFactText(fact) {
			rec.Summary = clipRunes(strings.TrimSpace(fact.Summary), excerptRunes)
		}
		out.Records = append(out.Records, rec)
	}
	return out, nil
}

func visibleFactText(fact model.Fact) bool {
	return !fact.Unusable() && (fact.Kind == "note" || fact.Status == "verified")
}

func visibleFactTitle(fact model.Fact) string {
	if visibleFactText(fact) {
		return fact.Title
	}
	return ""
}

type Queue struct {
	Intents []QueueIntent `json:"intents"`
	retrieval.PageInfo
}

type QueueIntent struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Status     string `json:"status"`
	ClaimedBy  string `json:"claimed_by,omitempty"`
	Acceptance string `json:"acceptance,omitempty"`
}

func BuildQueue(st *store.Store, queue, cursor string, limit int) (Queue, error) {
	page, err := retrieval.Intents(st, retrieval.IntentQuery{Queue: queue, Cursor: cursor, Limit: limit})
	if err != nil {
		return Queue{}, err
	}
	out := Queue{Intents: make([]QueueIntent, 0, len(page.Intents)), PageInfo: page.PageInfo}
	for _, in := range page.Intents {
		out.Intents = append(out.Intents, QueueIntent{
			ID: in.ID, Title: in.Title, Status: in.Status, ClaimedBy: in.ClaimedBy, Acceptance: in.Eval,
		})
	}
	return out, nil
}
