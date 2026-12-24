package api

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/kksty/saker/internal/coverage"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

const (
	coverageDefaultLimit      = 50
	coverageMaxLimit          = 200
	coverageBlindPreviewLimit = 10
	coverageNote              = "这些 cell 由账本中已有的事实与证据派生，不是整站端点枚举；账本里没有记录的端点仍然未知，未测数量只覆盖已经发现的作用域。"
)

type coverageListResponse struct {
	Cells        []coverage.Cell                 `json:"cells"`
	BlindSpots   []coverage.Cell                 `json:"blind_spots"`
	Unattributed []coverage.UnattributedEvidence `json:"unattributed"`
	Tested       int                             `json:"tested"`
	Untested     int                             `json:"untested"`
	Hosts        []coverage.HostCoverage         `json:"hosts"`
	NextCursor   string                          `json:"next_cursor,omitempty"`
	HasMore      bool                            `json:"has_more"`
	Note         string                          `json:"note"`
}

func (s *Server) coverageList(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	layer := strings.TrimSpace(q.Get("layer"))
	if layer == "" {
		layer = "blind"
	}
	switch layer {
	case "blind", "tested", "all":
	default:
		writeErr(w, http.StatusBadRequest, "layer 只能是 blind、tested 或 all")
		return
	}

	limit := coverageDefaultLimit
	if q.Has("limit") {
		n, err := strconv.Atoi(q.Get("limit"))
		if err != nil || n < 1 || n > coverageMaxLimit {
			writeErr(w, http.StatusBadRequest, "limit 必须是 1 至 200 的整数")
			return
		}
		limit = n
	}
	offset := 0
	if cursor := strings.TrimSpace(q.Get("cursor")); cursor != "" {
		n, err := strconv.Atoi(cursor)
		if err != nil || n < 0 {
			writeErr(w, http.StatusBadRequest, "cursor 是上一次响应里的 next_cursor")
			return
		}
		offset = n
	}

	db := s.Store.Snapshot()
	if intent := strings.TrimSpace(q.Get("intent")); intent != "" {
		if _, ok := s.Store.GetIntent(intent); !ok {
			writeErr(w, http.StatusNotFound, "intent not found")
			return
		}
		db = coverageIntentDB(db, intent)
	}
	cov := coverage.Build(db)

	rows := coverageCellsForLayer(cov, layer)
	if offset > len(rows) {
		offset = len(rows)
	}
	end := offset + limit
	if end > len(rows) {
		end = len(rows)
	}
	page := append([]coverage.Cell{}, rows[offset:end]...)
	hasMore := end < len(rows)
	next := ""
	if hasMore {
		next = strconv.Itoa(end)
	}

	blind := cov.BlindSpots
	if len(blind) > coverageBlindPreviewLimit {
		blind = blind[:coverageBlindPreviewLimit]
	}
	if blind == nil {
		blind = []coverage.Cell{}
	}
	unattributed := cov.Unattributed
	if unattributed == nil {
		unattributed = []coverage.UnattributedEvidence{}
	}
	hosts := cov.Hosts
	if hosts == nil {
		hosts = []coverage.HostCoverage{}
	}

	writeJSON(w, http.StatusOK, coverageListResponse{
		Cells:        page,
		BlindSpots:   blind,
		Unattributed: unattributed,
		Tested:       cov.Tested,
		Untested:     cov.Untested,
		Hosts:        hosts,
		NextCursor:   next,
		HasMore:      hasMore,
		Note:         coverageNote,
	})
}

func coverageCellsForLayer(cov coverage.Coverage, layer string) []coverage.Cell {
	switch layer {
	case "blind":
		return cov.BlindSpots
	case "tested":
		tested := make([]coverage.Cell, 0, cov.Tested)
		for _, c := range cov.Cells {
			if c.Tested {
				tested = append(tested, c)
			}
		}
		return tested
	default:
		return cov.Cells
	}
}

func coverageIntentDB(db store.DB, intentID string) store.DB {
	cited := make(map[string]bool)
	facts := make([]model.Fact, 0, len(db.Facts))
	for _, f := range db.Facts {
		if f.IntentID != intentID {
			continue
		}
		facts = append(facts, f)
		for _, id := range f.EvidenceIDs {
			if id != "" {
				cited[id] = true
			}
		}
	}
	evidence := make([]model.Evidence, 0, len(cited))
	for _, e := range db.Evidence {
		if cited[e.ID] {
			evidence = append(evidence, e)
		}
	}
	return store.DB{Facts: facts, Evidence: evidence}
}
