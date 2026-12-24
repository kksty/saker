package retrieval

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

const (
	FactSelectionCurrent       = "current"
	FactSelectionClaimVersion  = "claim_version"
	FactSelectionRecordVersion = "record_version"
)

var (
	ErrFactNotFound        = errors.New("fact not found")
	ErrFactVersionNotFound = errors.New("fact version not found")
	ErrFactVersionInvalid  = errors.New("invalid fact version selection")
)

type FactVersionQuery struct {
	ID            string
	ClaimVersion  *uint64
	RecordVersion *uint64
}

type FactVersionRead struct {
	Fact                   model.Fact
	Selection              string
	Historical             bool
	RequestedClaimVersion  *uint64
	RequestedRecordVersion *uint64
	CurrentClaimVersion    uint64
	CurrentRecordVersion   uint64
	ClaimVersion           uint64
	RecordVersion          uint64
	ClaimHash              string
}

func ReadFactVersion(s *store.Store, q FactVersionQuery) (FactVersionRead, error) {
	if s == nil {
		return FactVersionRead{}, fmt.Errorf("%w：store is nil", ErrFactVersionInvalid)
	}
	id := strings.TrimSpace(q.ID)
	if id == "" {
		return FactVersionRead{}, fmt.Errorf("%w：fact id is required", ErrFactVersionInvalid)
	}
	if q.ClaimVersion != nil && q.RecordVersion != nil {
		return FactVersionRead{}, fmt.Errorf("%w：claim_version 与 record_version 只能给一个", ErrFactVersionInvalid)
	}
	if q.ClaimVersion != nil && *q.ClaimVersion == 0 {
		return FactVersionRead{}, fmt.Errorf("%w：claim_version 必须从 1 开始", ErrFactVersionInvalid)
	}
	if q.RecordVersion != nil && *q.RecordVersion == 0 {
		return FactVersionRead{}, fmt.Errorf("%w：record_version 必须从 1 开始", ErrFactVersionInvalid)
	}
	snap, ok := s.FactHistorySnapshot(id)
	if !ok {
		return FactVersionRead{}, ErrFactNotFound
	}
	current := snap.Fact
	currentClaim := current.ClaimVersion
	out := FactVersionRead{
		Fact:                 current,
		Selection:            FactSelectionCurrent,
		CurrentClaimVersion:  currentClaim,
		CurrentRecordVersion: snap.RecordVersion,
		ClaimVersion:         currentClaim,
		RecordVersion:        snap.RecordVersion,
		ClaimHash:            current.ClaimHash,
	}
	if q.ClaimVersion != nil {
		v := *q.ClaimVersion
		out.RequestedClaimVersion = &v
		out.Selection = FactSelectionClaimVersion
		if v == currentClaim {
			return out, nil
		}
		if v > currentClaim {
			return FactVersionRead{}, fmt.Errorf("%w：claim_version v%d 不存在（unknown；当前断言 v%d）；不会回退到当前版本", ErrFactVersionNotFound, v, currentClaim)
		}
		row, recordVersion, found := lastHistoryRowForClaim(snap.Changes, v, snap.RecordVersion)
		if !found {
			return FactVersionRead{}, fmt.Errorf("%w：claim_version v%d 不在历史中（unknown；当前断言 v%d）；不会回退到当前版本", ErrFactVersionNotFound, v, currentClaim)
		}
		out.Fact, out.Historical, out.RecordVersion, out.ClaimVersion, out.ClaimHash = row, true, recordVersion, row.ClaimVersion, row.ClaimHash
		return out, nil
	}
	if q.RecordVersion != nil {
		v := *q.RecordVersion
		out.RequestedRecordVersion = &v
		out.Selection = FactSelectionRecordVersion
		if v == snap.RecordVersion {
			return out, nil
		}
		if v > snap.RecordVersion {
			return FactVersionRead{}, fmt.Errorf("%w：record_version v%d 不存在（unknown；当前记录 v%d）；不会回退到当前版本", ErrFactVersionNotFound, v, snap.RecordVersion)
		}
		row, found := historyRowAtRecord(snap.Changes, v)
		if !found {
			return FactVersionRead{}, fmt.Errorf("%w：record_version v%d 不在历史中（unknown；当前记录 v%d）；不会回退到当前版本", ErrFactVersionNotFound, v, snap.RecordVersion)
		}
		out.Fact, out.Historical, out.RecordVersion, out.ClaimVersion, out.ClaimHash = row, true, v, row.ClaimVersion, row.ClaimHash
		return out, nil
	}
	return out, nil
}

func historyFact(c store.Change) (model.Fact, bool) {
	if c.Operation == "move" || c.Operation == "delete" || len(c.Value) == 0 {
		return model.Fact{}, false
	}
	var f model.Fact
	if err := json.Unmarshal(c.Value, &f); err != nil {
		return model.Fact{}, false
	}
	return f, true
}

func lastHistoryRowForClaim(changes []store.Change, claimVersion, currentRecord uint64) (model.Fact, uint64, bool) {
	var row model.Fact
	var record uint64
	found := false
	for _, c := range changes {
		if c.Version > currentRecord {
			continue
		}
		f, ok := historyFact(c)
		if !ok || f.ClaimVersion == 0 || f.ClaimVersion != claimVersion {
			continue
		}
		row, record, found = f, c.Version, true
	}
	return row, record, found
}

func historyRowAtRecord(changes []store.Change, recordVersion uint64) (model.Fact, bool) {
	var row model.Fact
	found := false
	for _, c := range changes {
		if c.Version != recordVersion {
			continue
		}
		f, ok := historyFact(c)
		if !ok {
			continue
		}
		row, found = f, true
	}
	return row, found
}
