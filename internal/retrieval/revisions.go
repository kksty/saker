package retrieval

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

// FactRevisions is the operator-side revision view of one fact: every
// assertion version side by side, plus the records that name the fact (the
// commander notebook among them). It is read from one snapshot and the row
// journal; nothing is derived beyond what those records and clocks say.
//
// Versions are ordered oldest to newest by assertion version. The original
// journal order is what the history read pages; this view adds no new write.
type FactRevisions struct {
	FactID              string            `json:"fact_id"`
	CurrentClaimVersion uint64            `json:"current_claim_version"`
	Versions            []CompareSide     `json:"versions"`
	Direct              CompareDirect     `json:"direct_references"`
	ReadAt              time.Time         `json:"read_at"`
	Snapshot            store.ReadVersion `json:"snapshot_version"`
}

// Revisions reads one fact's assertion versions and the records that reference
// it. A note that names the fact without a recorded assertion version stays
// unknown in Direct; a version absent from the snapshot stays an explicit
// unknown side. The read never fills an effective time from observation or
// entry clocks, and never merges facts that happen to share a title.
func Revisions(s *store.Store, factID, caseRoot string, maxMentions int) (FactRevisions, error) {
	if s == nil {
		return FactRevisions{}, fmt.Errorf("revisions: nil store")
	}
	factID = strings.TrimSpace(factID)
	if factID == "" {
		return FactRevisions{}, fmt.Errorf("revisions: fact id is required")
	}
	db, version := s.ReadView()
	if n, ok := s.Notebook(); ok {
		db.Notebooks = []model.Notebook{n}
	}
	var current model.Fact
	found := false
	for _, f := range db.Facts {
		if f.ID == factID {
			current = f
			found = true
			break
		}
	}
	if !found {
		return FactRevisions{}, fmt.Errorf("%w：%s", ErrCompareFactNotFound, factID)
	}
	reviews := []model.Review{}
	for _, r := range db.Reviews {
		if r.FactID == factID {
			reviews = append(reviews, r)
		}
	}
	evidenceRows := make(map[string]model.Evidence, len(db.Evidence))
	for _, e := range db.Evidence {
		evidenceRows[e.ID] = e
	}
	journal := snapshotJournal(s, factID, version)
	seen := map[uint64]bool{}
	versions := []uint64{}
	for _, row := range journal {
		if !row.Decoded || row.Fact.ClaimVersion == 0 || seen[row.Fact.ClaimVersion] {
			continue
		}
		seen[row.Fact.ClaimVersion] = true
		versions = append(versions, row.Fact.ClaimVersion)
	}
	if !seen[current.ClaimVersion] {
		versions = append(versions, current.ClaimVersion)
	}
	sort.Slice(versions, func(i, j int) bool { return versions[i] < versions[j] })

	out := FactRevisions{
		FactID:              factID,
		CurrentClaimVersion: current.ClaimVersion,
		Versions:            make([]CompareSide, 0, len(versions)),
		ReadAt:              time.Now(),
		Snapshot:            version,
	}
	for _, v := range versions {
		out.Versions = append(out.Versions, compareOneSide(s, current, v, version, reviews, evidenceRows, caseRoot))
	}
	max := maxMentions
	if max <= 0 {
		max = compareDefaultMaxMentions
	}
	out.Direct = scanCompareDirect(db, factID, factID, max)
	return out, nil
}
