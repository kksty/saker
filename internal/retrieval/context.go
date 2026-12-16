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

// Delivery content states for a non-create fact change row. A row that was
// never enriched (a create row, a non-fact row, or an old saved payload) has no
// content_state and stays identity-only. A row that was enriched always carries
// one, so a reader can tell "known fields changed, and here are the current
// values" from "this record's content is not shown".
const (
	// DeliveryContentVisible: the live fact is active; the row's title, summary,
	// claim version, times and source describe that current assertion.
	DeliveryContentVisible = "visible"
	// DeliveryContentWithdrawn: the live fact was withdrawn. No title, summary,
	// claim version, times or source are shown.
	DeliveryContentWithdrawn = "withdrawn"
	// DeliveryContentMissing: the live ledger no longer holds the fact. No
	// content is shown.
	DeliveryContentMissing = "missing"
	// DeliveryContentAssertionChanged: the row carried a visible snapshot when
	// the delivery was built, but the live fact is now a different claim
	// version. The stale snapshot's title, summary, times, source and version
	// are cleared rather than re-shown.
	DeliveryContentAssertionChanged = "assertion_changed"
)

const (
	// displayTitleRunes and displaySummaryRunes keep one read-projection row an
	// index entry in the delivery and the survey (the same budgets focus rows
	// use).
	displayTitleRunes   = 160
	displaySummaryRunes = 240
)

func projectSessionDelivery(s *store.Store, out *Context) {
	s.ProjectSessionFacts(out.Survey.Facts)
	// Replay enrichment only needs the facts named by visible fact rows. Point
	// reads keep that O(change rows) instead of cloning the whole ledger (and
	// every doc body) on each replay.
	live := map[string]model.Fact{}
	for i := range out.Changes.Changes {
		c := &out.Changes.Changes[i]
		// Changes carry field names. Discard any values in an older saved payload.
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

// DeliveryChange is the change record the prompt delivery carries: identity,
// what happened, and — only when it is news — which fields changed.
//
// The ledger's own envelope is per-write bookkeeping: `transaction`, `at` and
// `position` say how and when the write was stored, and a `create` change's
// `fields` list is the row schema repeated verbatim for every row. A measured
// delivery of 20 evidence creates spent ~4 KB on that: the same ten column
// names 20 times, plus a transaction id and a timestamp nothing downstream can
// act on. `GET /api/changes` still returns the full store.Change record.
//
// An `update` keeps its field list: there it is the actual news (which column
// changed) rather than a restatement of the schema.
type DeliveryChange struct {
	Seq       uint64          `json:"seq"`
	Kind      string          `json:"kind"`
	ID        string          `json:"id"`
	Version   uint64          `json:"version"`
	Operation string          `json:"operation"`
	Fields    []string        `json:"fields,omitempty"`
	Value     json.RawMessage `json:"value,omitempty"`

	// The fields below enrich a non-create fact row with the live row's current
	// visible values, so the reader can locate the record and see the new value
	// instead of only knowing which column changed. They are derived display
	// state, filled at build time and re-projected on replay; all are omitempty
	// so create rows, non-fact rows and old payloads keep their identity-only
	// shape. Withheld content is never filled: a non-visible state carries no
	// title, summary, claim_version, times or source_ref.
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

// DeliveryChangePage keeps the pagination frame of ChangePage; only the record
// shape inside it is narrowed.
type DeliveryChangePage struct {
	Changes       []DeliveryChange  `json:"changes"`
	NextCursor    string            `json:"next_cursor"`
	HasMore       bool              `json:"has_more"`
	HighWatermark store.ReadVersion `json:"high_watermark"`
	Pending       int               `json:"pending"`
}

// deliveryChanges projects a ledger page into what the prompt needs. It never
// drops a row or reorders: seq ordering is what tells the model what happened
// after its last delivery. A non-create fact row is enriched from live, the
// snapshot the delivery is built from; create rows stay minimal.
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

// setDeliverySnapshot fills a change row's display fields from a live fact and
// sets its content state. Missing and withdrawn rows carry the state only: no
// title, summary, claim version, times or source are shown for content the
// reader cannot currently verify.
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

// clearDeliverySnapshot removes every value a visible snapshot would carry, so
// a stale or withheld row cannot keep showing it. ContentState is set by the
// caller.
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

// projectDeliveryChange re-projects one saved change row against the live
// ledger, so an unacknowledged delivery never replays values that have since
// become unverifiable. Only a row that currently claims a visible snapshot is
// looked up: create rows, non-fact rows and old payloads without content_state
// keep their identity-only shape and gain nothing from the live ledger.
//
// A visible row whose live fact is gone, withdrawn, or now a different claim
// version loses its stale title/summary/times/source/version and reports that
// state instead. With the same claim version it is refreshed from the live row
// (a display title can change without a new claim version).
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
		// Still the same claim version: re-enrich from live, never from the
		// values the payload happened to save.
		setDeliverySnapshot(dc, f, true)
	}
}

// copyTime returns an independent copy of a recorded timestamp; the delivery
// must not alias the live fact it was read from.
func copyTime(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	v := *t
	return &v
}

// clipSurveyFacts keeps the survey a summary layer. projectSessionDelivery
// replaces a survey row with the live ledger row when its claim is unchanged
// (ProjectSessionFacts), which restores Doc and the provenance fields the
// caller had just cleared. Measured on the long projects, ten survey facts were
// ~44 KB per commander round, ~23 KB of it `doc` bodies the reader can fetch by
// id; that was the dominant prompt cost, not the board. Clipping is applied
// after projection so a changed row cannot restore its body either.
//
// The raw model.Fact field pending_evidence stores the retained resolvable-file
// declaration path set, so the survey does not emit it under that name: it
// clears the field and publishes a per-fact readout under
// survey.declared_evidence instead. The readout's declared_evidence is the
// full retained count even when the path list is clipped to five; registered
// evidence is counted separately, and the note says the per-path gap is not
// recorded. Citations without a registered original (missing file, URL,
// artifact) are not in that set: they stay on the fact row as refs.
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
		// The flag reports an actual cut by this projection, computed from the
		// full summary before clipping. Re-projection (ProjectSessionFacts)
		// restores the live row on every read, so a replay rebuilds the flag from
		// the full text instead of trusting the clipped payload; a summary that
		// was already short — even one ending in "…" — is not marked.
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

// projectAndClipSurvey is the one place a survey is both projected and
// clipped, and the one place saved change rows are re-projected. It runs on
// every read path (fresh build and pending replay), so the two calls are never
// written separately.
func projectAndClipSurvey(s *store.Store, out *Context) {
	projectSessionDelivery(s, out)
	clipSurveyFacts(&out.Survey)
}

// A delivery preserves its ID and cursors until explicitly acknowledged. Its
// fact body visibility is checked again on each presentation.
func WorkingContext(s *store.Store, name string) (Context, error) {

	if pending, ok := s.PendingDelivery(name); ok {
		var out Context
		e := json.Unmarshal(pending.Payload, &out)
		if e == nil {
			// The saved payload is already clipped, but projecting it again
			// replaces the survey rows with their live ledger row, so the clip
			// must run again on this replay path too. The change rows are
			// re-projected against live for the same reason: a stale visible
			// snapshot must not reappear after the fact was corrected/withdrawn.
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
	out := Context{DeliveryID: store.NewID("delivery"), Changes: deliveryChanges(changes, live), Survey: survey, Impacts: Impacts(db, factIDs), Acknowledge: "POST /api/context/ack with delivery_id after processing or explicitly retaining the references in state"}
	projectAndClipSurvey(s, &out)
	for i := range out.Impacts {
		v := &out.Impacts[i]
		v.Query = "/api/graph?root=fact:" + v.Fact + "&direction=descendants&depth=0"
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
