package retrieval

import (
	"encoding/json"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

type Context struct {
	DeliveryID  string             `json:"delivery_id"`
	Changes     DeliveryChangePage `json:"changes"`
	Survey      FactPage           `json:"survey"`
	Impacts     []Impact           `json:"impacts"`
	Acknowledge string             `json:"acknowledge"`
}

const (
	DeliveryContentVisible          = "visible"
	DeliveryContentWithdrawn        = "withdrawn"
	DeliveryContentMissing          = "missing"
	DeliveryContentAssertionChanged = "assertion_changed"
)

const (
	displayTitleRunes   = 160
	displaySummaryRunes = 240
)

func projectSessionDelivery(s *store.Store, out *Context) {
	s.ProjectSessionFacts(out.Survey.Facts)
	live := map[string]model.Fact{}
	for i := range out.Changes.Changes {
		c := &out.Changes.Changes[i]
		c.Value = nil
		if c.Kind == "fact" && c.Operation != "create" && c.ContentState == DeliveryContentVisible {
			if _, ok := live[c.ID]; !ok {
				if f, ok := s.FactByID(c.ID); ok {
					live[c.ID] = f
				}
			}
		}
		projectDeliveryChange(c, live)
	}
}

type DeliveryChange struct {
	Seq       uint64          `json:"seq"`
	Kind      string          `json:"kind"`
	ID        string          `json:"id"`
	Version   uint64          `json:"version"`
	Operation string          `json:"operation"`
	Fields    []string        `json:"fields,omitempty"`
	Value     json.RawMessage `json:"value,omitempty"`

	ContentState     string     `json:"content_state,omitempty"`
	Title            string     `json:"title,omitempty"`
	Summary          string     `json:"summary,omitempty"`
	SummaryTruncated bool       `json:"summary_truncated,omitempty"`
	ClaimVersion     uint64     `json:"claim_version,omitempty"`
	SourceRef        string     `json:"source_ref,omitempty"`
	EffectiveAt      *time.Time `json:"effective_at,omitempty"`
	ObservedAt       *time.Time `json:"observed_at,omitempty"`
	ClaimEnteredAt   *time.Time `json:"claim_entered_at,omitempty"`
}

type DeliveryChangePage struct {
	Changes       []DeliveryChange  `json:"changes"`
	NextCursor    string            `json:"next_cursor"`
	HasMore       bool              `json:"has_more"`
	HighWatermark store.ReadVersion `json:"high_watermark"`
	Pending       int               `json:"pending"`
}

func deliveryChanges(page ChangePage, live map[string]model.Fact) DeliveryChangePage {
	out := DeliveryChangePage{
		Changes:       make([]DeliveryChange, 0, len(page.Changes)),
		NextCursor:    page.NextCursor,
		HasMore:       page.HasMore,
		HighWatermark: page.HighWatermark,
		Pending:       page.Pending,
	}
	for _, c := range page.Changes {
		dc := DeliveryChange{Seq: c.Seq, Kind: c.Kind, ID: c.ID, Version: c.Version, Operation: c.Operation}
		if c.Operation != "create" {
			dc.Fields = c.Fields
			if c.Kind == "fact" {
				f, ok := live[c.ID]
				setDeliverySnapshot(&dc, f, ok)
			}
		}
		out.Changes = append(out.Changes, dc)
	}
	return out
}

func setDeliverySnapshot(dc *DeliveryChange, f model.Fact, ok bool) {
	clearDeliverySnapshot(dc)
	switch {
	case !ok:
		dc.ContentState = DeliveryContentMissing
	case f.Withdrawn():
		dc.ContentState = DeliveryContentWithdrawn
	default:
		dc.ContentState = DeliveryContentVisible
		dc.Title = clip(f.Title, displayTitleRunes)
		full := f.Summary
		dc.SummaryTruncated = len([]rune(full)) > displaySummaryRunes
		dc.Summary = clip(full, displaySummaryRunes)
		dc.ClaimVersion = f.ClaimVersion
		dc.SourceRef = f.SourceRef
		dc.EffectiveAt = copyTime(f.EffectiveAt)
		dc.ObservedAt = copyTime(f.ObservedAt)
		dc.ClaimEnteredAt = copyTime(f.ClaimEnteredAt)
	}
}

func clearDeliverySnapshot(dc *DeliveryChange) {
	dc.Title = ""
	dc.Summary = ""
	dc.SummaryTruncated = false
	dc.ClaimVersion = 0
	dc.SourceRef = ""
	dc.EffectiveAt = nil
	dc.ObservedAt = nil
	dc.ClaimEnteredAt = nil
}

func projectDeliveryChange(dc *DeliveryChange, live map[string]model.Fact) {
	if dc.Kind != "fact" || dc.Operation == "create" || dc.ContentState != DeliveryContentVisible {
		clearDeliverySnapshot(dc)
		return
	}
	f, ok := live[dc.ID]
	switch {
	case !ok:
		clearDeliverySnapshot(dc)
		dc.ContentState = DeliveryContentMissing
	case f.Withdrawn():
		clearDeliverySnapshot(dc)
		dc.ContentState = DeliveryContentWithdrawn
	case f.ClaimVersion != dc.ClaimVersion:
		clearDeliverySnapshot(dc)
		dc.ContentState = DeliveryContentAssertionChanged
	default:
		setDeliverySnapshot(dc, f, true)
	}
}

func copyTime(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	v := *t
	return &v
}

func clipSurveyFacts(page *FactPage) {
	page.DeclaredEvidence = nil
	var declared map[string]model.EvidenceReadout
	for i := range page.Facts {
		f := &page.Facts[i]
		if f.Withheld == nil {
			if readout := f.EvidenceReadout(); readout.EvidenceIncomplete {
				if len(readout.DeclaredEvidencePaths) > 5 {
					readout.DeclaredEvidencePaths = append([]string(nil), readout.DeclaredEvidencePaths[:5]...)
					readout.DeclaredEvidencePathsTruncated = true
				}
				if declared == nil {
					declared = map[string]model.EvidenceReadout{}
				}
				declared[f.ID] = readout
			}
		}
		f.PendingEvidence = nil
		f.Doc = ""
		f.Invocation = nil
		f.DeclarationRef = ""
		f.Title = clip(f.Title, displayTitleRunes)
		full := f.Summary
		f.SummaryTruncated = len([]rune(full)) > displaySummaryRunes
		f.Summary = clip(full, displaySummaryRunes)
	}
	page.DeclaredEvidence = declared
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

func projectAndClipSurvey(s *store.Store, out *Context) {
	projectSessionDelivery(s, out)
	clipSurveyFacts(&out.Survey)
}

func WorkingContext(s *store.Store, name string) (Context, error) {

	if pending, ok := s.PendingDelivery(name); ok {
		var out Context
		e := json.Unmarshal(pending.Payload, &out)
		if e == nil {
			projectAndClipSurvey(s, &out)
		}
		return out, e
	}
	checkpoint := s.ReadCheckpoint(name)
	surveyHash := s.ContentHash()
	changes, e := Changes(s, checkpoint.Changes, 20, 0)
	if e != nil {
		return Context{}, e
	}
	survey := FactPage{Facts: []model.Fact{}}
	if !checkpoint.ScanComplete || checkpoint.SurveyHash != surveyHash {
		survey, e = Facts(s, FactQuery{Ascending: true, Cursor: checkpoint.Scan, Limit: 10})
	}
	if e != nil {
		return Context{}, e
	}
	db, _ := s.ReadView()
	live := make(map[string]model.Fact, len(db.Facts))
	for _, f := range db.Facts {
		live[f.ID] = f
	}
	factIDs := []string{}
	seen := map[string]bool{}
	for _, c := range changes.Changes {
		if c.Kind == "fact" && !seen[c.ID] {
			factIDs = append(factIDs, c.ID)
			seen[c.ID] = true
		}
	}
	out := Context{DeliveryID: store.NewID("delivery"), Changes: deliveryChanges(changes, live), Survey: survey, Impacts: Impacts(db, factIDs), Acknowledge: "POST $SAKER_BATTLE/context/ack with delivery_id after processing or explicitly retaining the references in state"}
	projectAndClipSurvey(s, &out)
	for i := range out.Impacts {
		v := &out.Impacts[i]
		v.Query = "$SAKER_BATTLE/graph?root=fact:" + v.Fact + "&direction=descendants&depth=0"
		if len(v.Intents) > 5 {
			v.Intents = v.Intents[:5]
		}
		if len(v.Goals) > 5 {
			v.Goals = v.Goals[:5]
		}
	}
	raw, e := json.Marshal(out)
	if e != nil {
		return out, e
	}
	saved, e := s.SaveDelivery(name, store.Delivery{ID: out.DeliveryID, Expected: checkpoint, Next: store.Checkpoint{Changes: changes.NextCursor, ChangesPending: changes.HasMore, Scan: survey.NextCursor, ScanComplete: !survey.HasMore, SurveyHash: surveyHash}, Payload: raw})
	if e != nil {
		return out, e
	}
	e = json.Unmarshal(saved.Payload, &out)
	if e == nil {
		projectAndClipSurvey(s, &out)
	}
	return out, e
}
