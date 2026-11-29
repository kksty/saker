// Package swarm projects the B (stigmergy) collaboration ledger: what a
// direction was registered from, who claims it, what it produced, and the
// current review/evidence state of those records.
//
// It is a read model over the same ledger, not a second store. Every row comes
// from one ReadView snapshot and one matching record-version map, so a page
// cannot pair a body from one commit with a version from another. The swarm API
// only serializes these values; no write path passes through here.
package swarm

import (
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/retrieval"
	"github.com/kksty/saker/internal/store"
)

const (
	// source roles. They say why a record is attached to the direction, not what
	// the record means.
	roleBasis     = "basis"
	rolePremise   = "premise"
	roleReference = "reference"
	rolePinned    = "pinned"

	// related reasons added to the retrieval candidates for explicit
	// subscriptions (the retrieval helper only knows shared premises/entities).
	reasonSubscribedIntent = "subscribed_intent"
	reasonSubscribedBy     = "subscribed_by"

	relatedLimit = 20
	excerptRunes = 300
)

// Ledger is the bounded list the console renders. It deliberately carries
// counts, not every child row: one intent's detail is a second read.
type Ledger struct {
	Enabled         bool    `json:"enabled"`
	ReviewsDisabled bool    `json:"reviews_disabled"`
	Intents         []Entry `json:"intents"`
	Total           int     `json:"total"`
	Note            string  `json:"note"`
}

// Entry is one direction's ledger summary.
type Entry struct {
	ID               string `json:"id"`
	Title            string `json:"title"`
	Status           string `json:"status"`
	RunID            string `json:"run_id,omitempty"`
	Acceptance       string `json:"acceptance,omitempty"`
	Constraints      string `json:"constraints,omitempty"`
	CreatedBy        string `json:"created_by,omitempty"`
	ClaimedBy        string `json:"claimed_by,omitempty"`
	AwaitingDispatch bool   `json:"awaiting_dispatch,omitempty"`
	Attempts         int    `json:"attempts,omitempty"`

	Sources           int `json:"sources"`
	Premises          int `json:"premises"`
	References        int `json:"references"`
	SubscribedIntents int `json:"subscribed_intents"`
	OutputFacts       int `json:"output_facts"`
	Evidence          int `json:"evidence"`

	VerifiedOutputs   int `json:"verified_outputs"`
	UnverifiedOutputs int `json:"unverified_outputs"`
	RejectedOutputs   int `json:"rejected_outputs"`

	RecordVersion uint64 `json:"record_version"`
	CreatedAt     string `json:"created_at"`
	UpdatedAt     string `json:"updated_at"`
}

// Detail is one direction plus its resolved sources, related directions,
// outputs and evidence. Current state is read at projection time; nothing here
// is frozen display text.
type Detail struct {
	Entry
	ReviewsDisabled bool                      `json:"reviews_disabled"`
	Sources         []Source                  `json:"sources"`
	RelatedIntents  []retrieval.RelatedIntent `json:"related_intents"`
	RelatedNote     string                    `json:"related_note"`
	Outputs         []Output                  `json:"outputs"`
	Evidence        []EvidenceView            `json:"evidence"`
	Subscriptions   []Subscription            `json:"subscriptions"`
	ReviewNote      string                    `json:"review_note"`
}

// Source is one resolved basis/premise/reference record. Roles are merged when
// the same fact plays more than one part.
type Source struct {
	Kind     string   `json:"kind"`
	ID       string   `json:"id,omitempty"`
	Document string   `json:"document,omitempty"`
	Roles    []string `json:"roles"`
	Note     string   `json:"note,omitempty"`

	Title         string   `json:"title,omitempty"`
	Status        string   `json:"status,omitempty"`
	ReviewLabel   string   `json:"review_label,omitempty"`
	ClaimVersion  uint64   `json:"claim_version,omitempty"`
	RecordVersion uint64   `json:"record_version,omitempty"`
	EvidenceIDs   []string `json:"evidence_ids,omitempty"`

	// Evidence sources and document sources carry their own current state.
	EvidenceStatus string `json:"evidence_status,omitempty"`
	DigestRecorded bool   `json:"digest_recorded,omitempty"`
	Size           int64  `json:"size,omitempty"`
	Revision       uint64 `json:"revision,omitempty"`
	Excerpt        string `json:"excerpt,omitempty"`

	Missing bool `json:"missing,omitempty"`
}

// Output is one fact produced by the direction.
type Output struct {
	ID            string   `json:"id"`
	Title         string   `json:"title"`
	Kind          string   `json:"kind"`
	Status        string   `json:"status"`
	ReviewLabel   string   `json:"review_label"`
	ClaimVersion  uint64   `json:"claim_version"`
	RecordVersion uint64   `json:"record_version"`
	EvidenceIDs   []string `json:"evidence_ids,omitempty"`
	CreatedAt     string   `json:"created_at"`
}

// EvidenceView is one original referenced by a source or an output. The digest
// presence is what the ledger can answer; opening the bytes is the evidence
// API's job.
type EvidenceView struct {
	ID             string   `json:"id"`
	Name           string   `json:"name,omitempty"`
	Mime           string   `json:"mime,omitempty"`
	Size           int64    `json:"size,omitempty"`
	SourceIntentID string   `json:"source_intent_id,omitempty"`
	SourceFactIDs  []string `json:"source_fact_ids,omitempty"`
	DigestRecorded bool     `json:"digest_recorded"`
	Missing        bool     `json:"missing,omitempty"`
	Status         string   `json:"status"`
	Label          string   `json:"label"`
}

// Subscription is one explicit edge recorded on this direction.
type Subscription struct {
	Kind    string `json:"kind"` // intent|entity
	ID      string `json:"id"`
	Title   string `json:"title,omitempty"`
	Status  string `json:"status,omitempty"`
	Missing bool   `json:"missing,omitempty"`
}

// BuildLedger reads one snapshot and returns the summary list. status is an
// exact intent status filter; empty means every status (open and settled).
func BuildLedger(st *store.Store, reviewsDisabled bool, status string, limit int) (Ledger, error) {
	db, v := st.ReadView()
	intentVersions, err := st.RecordVersionsAt(v, "intent")
	if err != nil {
		return Ledger{}, err
	}
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}
	factByID := map[string]model.Fact{}
	factsByIntent := map[string][]model.Fact{}
	for _, f := range db.Facts {
		factByID[f.ID] = f
		factsByIntent[f.IntentID] = append(factsByIntent[f.IntentID], f)
	}
	out := Ledger{
		Enabled:         true,
		ReviewsDisabled: reviewsDisabled,
		Intents:         []Entry{},
		Note:            "列表只含账本摘要；来源、相关意图、产出和证据按意图详情读取。接受标准与约束是登记时的原文，当前复核/证据状态以读取时为准。",
	}
	matched := make([]Entry, 0, len(db.Intents))
	for _, in := range db.Intents {
		if status != "" && in.Status != status {
			continue
		}
		outputs := factsByIntent[in.ID]
		entry := Entry{
			ID:                in.ID,
			Title:             in.Title,
			Status:            in.Status,
			RunID:             in.RunID,
			Acceptance:        strings.TrimSpace(in.Eval),
			Constraints:       strings.TrimSpace(in.Constraints),
			CreatedBy:         in.CreatedBy,
			ClaimedBy:         in.ClaimedBy,
			AwaitingDispatch:  store.HasParticipantClaim(in),
			Attempts:          in.Attempts,
			Sources:           len(in.Sources),
			Premises:          len(in.FromFactIDs),
			References:        uniqueCount(in.ContextFactIDs, in.PinnedFactIDs),
			SubscribedIntents: len(in.SubscribedIntentIDs),
			OutputFacts:       len(outputs),
			Evidence:          evidenceRefsFor(in, outputs, factByID),
			RecordVersion:     intentVersions[in.ID],
			CreatedAt:         formatTime(in.CreatedAt),
			UpdatedAt:         formatTime(in.UpdatedAt),
		}
		for _, f := range outputs {
			switch f.Status {
			case "verified":
				entry.VerifiedOutputs++
			case "rejected", "withdrawn":
				entry.RejectedOutputs++
			default:
				entry.UnverifiedOutputs++
			}
		}
		matched = append(matched, entry)
	}
	out.Total = len(matched)
	sort.SliceStable(matched, func(i, j int) bool {
		if matched[i].UpdatedAt != matched[j].UpdatedAt {
			return matched[i].UpdatedAt > matched[j].UpdatedAt
		}
		return matched[i].ID < matched[j].ID
	})
	if len(matched) > limit {
		matched = matched[:limit]
	}
	out.Intents = matched
	return out, nil
}

// BuildDetail resolves one direction. ok=false means the id is not in the
// ledger; an unresolved source inside an existing direction is reported as
// Missing instead, because the direction itself is still real.
func BuildDetail(st *store.Store, id string, reviewsDisabled bool) (Detail, bool, error) {
	db, v := st.ReadView()
	var in model.Intent
	found := false
	for _, candidate := range db.Intents {
		if candidate.ID == id {
			in, found = candidate, true
			break
		}
	}
	if !found {
		return Detail{}, false, nil
	}
	intentVersions, err := st.RecordVersionsAt(v, "intent")
	if err != nil {
		return Detail{}, false, err
	}
	factVersions, err := st.FactVersionsAt(v)
	if err != nil {
		return Detail{}, false, err
	}
	factByID := map[string]model.Fact{}
	for _, f := range db.Facts {
		factByID[f.ID] = f
	}
	evidenceByID := map[string]model.Evidence{}
	for _, e := range db.Evidence {
		evidenceByID[e.ID] = e
	}
	documents := map[string]model.Document{}
	for _, d := range db.Documents {
		documents[d.Kind] = d
	}
	outputs := make([]model.Fact, 0)
	for _, f := range db.Facts {
		if f.IntentID == in.ID {
			outputs = append(outputs, f)
		}
	}
	sort.SliceStable(outputs, func(i, j int) bool {
		if !outputs[i].CreatedAt.Equal(outputs[j].CreatedAt) {
			return outputs[i].CreatedAt.Before(outputs[j].CreatedAt)
		}
		return outputs[i].ID < outputs[j].ID
	})

	detail := Detail{
		Entry: Entry{
			ID:                in.ID,
			Title:             in.Title,
			Status:            in.Status,
			RunID:             in.RunID,
			Acceptance:        strings.TrimSpace(in.Eval),
			Constraints:       strings.TrimSpace(in.Constraints),
			CreatedBy:         in.CreatedBy,
			ClaimedBy:         in.ClaimedBy,
			AwaitingDispatch:  store.HasParticipantClaim(in),
			Attempts:          in.Attempts,
			Sources:           len(in.Sources),
			Premises:          len(in.FromFactIDs),
			References:        uniqueCount(in.ContextFactIDs, in.PinnedFactIDs),
			SubscribedIntents: len(in.SubscribedIntentIDs),
			OutputFacts:       len(outputs),
			Evidence:          evidenceRefsFor(in, outputs, factByID),
			RecordVersion:     intentVersions[in.ID],
			CreatedAt:         formatTime(in.CreatedAt),
			UpdatedAt:         formatTime(in.UpdatedAt),
		},
		ReviewsDisabled: reviewsDisabled,
		Sources:         []Source{},
		RelatedIntents:  []retrieval.RelatedIntent{},
		Outputs:         []Output{},
		Evidence:        []EvidenceView{},
		Subscriptions:   []Subscription{},
		ReviewNote:      reviewNote(reviewsDisabled),
	}
	sources := map[string]*Source{}
	addFact := func(factID, role string) {
		factID = strings.TrimSpace(factID)
		if factID == "" {
			return
		}
		key := model.IntentSourceFact + "\x00" + factID
		src, ok := sources[key]
		if !ok {
			src = &Source{Kind: model.IntentSourceFact, ID: factID}
			sources[key] = src
		}
		src.Roles = appendUnique(src.Roles, role)
	}
	addSourceNote := func(kind, id, note string) {
		key := kind + "\x00" + id
		if src, ok := sources[key]; ok && src.Note == "" {
			src.Note = note
		}
	}
	for _, source := range in.Sources {
		switch source.Kind {
		case model.IntentSourceFact:
			addFact(source.ID, roleBasis)
			addSourceNote(model.IntentSourceFact, source.ID, source.Note)
		case model.IntentSourceEvidence:
			key := model.IntentSourceEvidence + "\x00" + source.ID
			src := &Source{Kind: model.IntentSourceEvidence, ID: source.ID, Note: source.Note, Roles: []string{roleBasis}}
			sources[key] = src
		case model.IntentSourceDocument:
			key := model.IntentSourceDocument + "\x00" + source.Document
			src := &Source{Kind: model.IntentSourceDocument, Document: source.Document, Note: source.Note, Roles: []string{roleBasis}}
			sources[key] = src
		}
	}
	for _, factID := range in.FromFactIDs {
		addFact(factID, rolePremise)
	}
	for _, factID := range in.ContextFactIDs {
		addFact(factID, roleReference)
	}
	for _, factID := range in.PinnedFactIDs {
		addFact(factID, rolePinned)
	}

	// Resolve the collected source rows against the snapshot.
	sourceKeys := make([]string, 0, len(sources))
	for key := range sources {
		sourceKeys = append(sourceKeys, key)
	}
	sort.Strings(sourceKeys)
	for _, key := range sourceKeys {
		src := sources[key]
		switch src.Kind {
		case model.IntentSourceFact:
			f, ok := factByID[src.ID]
			if !ok {
				src.Missing = true
				src.Status = "missing"
				src.ReviewLabel = "事实记录缺失"
				break
			}
			src.Title, src.Status = visibleFactTitle(f), f.Status
			src.ReviewLabel = ReviewLabel(f, reviewsDisabled)
			src.ClaimVersion = f.ClaimVersion
			src.RecordVersion = factVersions[f.ID]
			src.EvidenceIDs = append([]string(nil), f.EvidenceIDs...)
		case model.IntentSourceEvidence:
			e, ok := evidenceByID[src.ID]
			if !ok {
				src.Missing = true
				src.EvidenceStatus = "missing_row"
				break
			}
			src.Title, src.Size = e.Name, e.Size
			src.DigestRecorded = e.Digest != ""
			src.EvidenceStatus = EvidenceStatus(e)
		case model.IntentSourceDocument:
			doc, ok := documents[src.Document]
			if !ok {
				src.Missing = true
				src.Status = "missing"
				break
			}
			src.Title = doc.Kind
			src.Revision = doc.Revision
			src.Status = "revision " + strconv.FormatUint(doc.Revision, 10)
			src.Excerpt = clipRunes(strings.TrimSpace(doc.Text), excerptRunes)
		}
		detail.Sources = append(detail.Sources, *src)
	}

	evidenceIDs := map[string][]string{}
	addEvidence := func(factID string, ids []string) {
		for _, evidenceID := range ids {
			if evidenceID == "" {
				continue
			}
			evidenceIDs[evidenceID] = appendUnique(evidenceIDs[evidenceID], factID)
		}
	}
	for _, source := range in.Sources {
		if source.Kind == model.IntentSourceEvidence {
			if _, ok := evidenceIDs[source.ID]; !ok {
				evidenceIDs[source.ID] = nil
			}
		}
	}
	for _, factID := range in.FromFactIDs {
		if f, ok := factByID[factID]; ok {
			addEvidence(factID, f.EvidenceIDs)
		}
	}
	for _, factID := range in.ContextFactIDs {
		if f, ok := factByID[factID]; ok {
			addEvidence(factID, f.EvidenceIDs)
		}
	}
	for _, f := range outputs {
		addEvidence(f.ID, f.EvidenceIDs)
		detail.Outputs = append(detail.Outputs, Output{
			ID:            f.ID,
			Title:         visibleFactTitle(f),
			Kind:          f.Kind,
			Status:        f.Status,
			ReviewLabel:   ReviewLabel(f, reviewsDisabled),
			ClaimVersion:  f.ClaimVersion,
			RecordVersion: factVersions[f.ID],
			EvidenceIDs:   append([]string(nil), f.EvidenceIDs...),
			CreatedAt:     formatTime(f.CreatedAt),
		})
	}
	evidenceKeys := make([]string, 0, len(evidenceIDs))
	for evidenceID := range evidenceIDs {
		if evidenceID != "" {
			evidenceKeys = append(evidenceKeys, evidenceID)
		}
	}
	sort.Strings(evidenceKeys)
	detail.Evidence = []EvidenceView{}
	for _, evidenceID := range evidenceKeys {
		view := EvidenceView{ID: evidenceID}
		if e, ok := evidenceByID[evidenceID]; ok {
			view.Name, view.Mime, view.Size = e.Name, e.Mime, e.Size
			view.SourceIntentID = e.IntentID
			view.DigestRecorded = e.Digest != ""
			view.Status = EvidenceStatus(e)
			view.Label = EvidenceLabel(e)
		} else {
			view.Missing = true
			view.Status = "missing_row"
			view.Label = "证据记录缺失"
		}
		view.SourceFactIDs = append([]string(nil), evidenceIDs[evidenceID]...)
		detail.Evidence = append(detail.Evidence, view)
	}

	for _, target := range in.SubscribedIntentIDs {
		sub := Subscription{Kind: "intent", ID: target}
		if candidate, ok := intentByID(db.Intents, target); ok {
			sub.Title, sub.Status = candidate.Title, candidate.Status
		} else {
			sub.Missing = true
		}
		detail.Subscriptions = append(detail.Subscriptions, sub)
	}
	for _, entity := range in.InterestEntityRefs {
		if strings.TrimSpace(entity) == "" {
			continue
		}
		detail.Subscriptions = append(detail.Subscriptions, Subscription{Kind: "entity", ID: entity})
	}

	detail.RelatedIntents, detail.RelatedNote = relatedIntents(db, in)
	return detail, true, nil
}

// relatedIntents combines the retrieval helper's shared-premise/entity
// candidates with the explicit subscription edges this mode adds. Both are
// judgement inputs: the caller decides whether to merge, continue or create new
// work.
func relatedIntents(db store.DB, in model.Intent) ([]retrieval.RelatedIntent, string) {
	proposal := model.Proposal{
		ID:             in.ID,
		FromFactIDs:    in.FromFactIDs,
		ContextFactIDs: in.ContextFactIDs,
		PinnedFactIDs:  in.PinnedFactIDs,
		FromIntentID:   in.ID,
	}
	related := retrieval.RelatedIntentsFor(db, proposal, relatedLimit)
	byID := map[string]int{}
	for i := range related.Candidates {
		byID[related.Candidates[i].IntentID] = i
	}
	addSubscription := func(targetID, reason string) {
		if targetID == "" || targetID == in.ID {
			return
		}
		if at, ok := byID[targetID]; ok {
			related.Candidates[at].Reasons = appendUniqueReason(related.Candidates[at].Reasons, retrieval.RelatedReason{Kind: reason, Value: targetID})
			return
		}
		target, ok := intentByID(db.Intents, targetID)
		if !ok {
			return
		}
		related.Candidates = append(related.Candidates, retrieval.RelatedIntent{
			IntentID: target.ID,
			Title:    target.Title,
			Eval:     strings.TrimSpace(target.Eval),
			Status:   target.Status,
			RunID:    target.RunID,
			Held:     target.Hold,
			Reasons:  []retrieval.RelatedReason{{Kind: reason, Value: targetID, Title: target.Title}},
		})
		byID[targetID] = len(related.Candidates) - 1
	}
	for _, target := range in.SubscribedIntentIDs {
		addSubscription(target, reasonSubscribedIntent)
	}
	for _, other := range db.Intents {
		for _, target := range other.SubscribedIntentIDs {
			if target == in.ID {
				addSubscription(other.ID, reasonSubscribedBy)
			}
		}
	}
	sort.SliceStable(related.Candidates, func(i, j int) bool {
		return related.Candidates[i].IntentID < related.Candidates[j].IntentID
	})
	if len(related.Candidates) > relatedLimit {
		related.Candidates = related.Candidates[:relatedLimit]
	}
	return related.Candidates, related.Note
}

// ReviewLabel is the single display rule for a fact's current review state. It
// never upgrades an unverified assertion: with reviews closed the honest label
// is "未核验（复核关闭）", not "verified". note is always a clue and never
// enters review, whatever the project switch says.
func ReviewLabel(f model.Fact, reviewsDisabled bool) string {
	switch f.Status {
	case "withdrawn":
		return "已撤回"
	case "rejected":
		return "已被否定"
	}
	if f.Kind == "note" {
		return "线索（note 不复核）"
	}
	if f.Status == "verified" {
		return "已核验"
	}
	if reviewsDisabled {
		return "未核验（复核关闭）"
	}
	return "未核验"
}

// EvidenceStatus is the machine code for what the ledger can say about one
// preserved original. It does not open the bytes; the evidence API does that.
func EvidenceStatus(e model.Evidence) string {
	if e.Digest == "" {
		return "missing_digest"
	}
	return "preserved"
}

// EvidenceLabel is the operator/model-facing text for EvidenceStatus. A row
// without a digest is not "missing" (the working path may still exist); it is
// the older record that never recorded a preservation digest.
func EvidenceLabel(e model.Evidence) string {
	if e.Digest == "" {
		return "缺少保全摘要"
	}
	return "已保全（摘要已记录）"
}

func reviewNote(reviewsDisabled bool) string {
	if reviewsDisabled {
		return "本项目复核已关闭：未核验断言按「未核验（复核关闭）」显示，仍不能冒充已核验结论；note 永不复核。"
	}
	return "复核按当前断言版本显示；更正的旧通知保留原引用，详情以当前版本为准。"
}

// evidenceRefsFor counts the distinct originals a direction's detail will list:
// its explicit evidence sources, the facts it reads, and its own outputs.
func evidenceRefsFor(in model.Intent, outputs []model.Fact, factByID map[string]model.Fact) int {
	seen := map[string]bool{}
	for _, source := range in.Sources {
		if source.Kind == model.IntentSourceEvidence && source.ID != "" {
			seen[source.ID] = true
		}
	}
	addFact := func(id string) {
		f, ok := factByID[id]
		if !ok {
			return
		}
		for _, evidenceID := range f.EvidenceIDs {
			if evidenceID != "" {
				seen[evidenceID] = true
			}
		}
	}
	for _, id := range in.FromFactIDs {
		addFact(id)
	}
	for _, id := range in.ContextFactIDs {
		addFact(id)
	}
	for _, id := range in.PinnedFactIDs {
		addFact(id)
	}
	for _, f := range outputs {
		for _, evidenceID := range f.EvidenceIDs {
			if evidenceID != "" {
				seen[evidenceID] = true
			}
		}
	}
	return len(seen)
}

func uniqueCount(lists ...[]string) int {
	seen := map[string]bool{}
	for _, list := range lists {
		for _, value := range list {
			if value != "" {
				seen[value] = true
			}
		}
	}
	return len(seen)
}

func appendUnique(list []string, value string) []string {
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

func appendUniqueReason(list []retrieval.RelatedReason, reason retrieval.RelatedReason) []retrieval.RelatedReason {
	for _, existing := range list {
		if existing.Kind == reason.Kind && existing.Value == reason.Value {
			return list
		}
	}
	return append(list, reason)
}

func intentByID(intents []model.Intent, id string) (model.Intent, bool) {
	for _, in := range intents {
		if in.ID == id {
			return in, true
		}
	}
	return model.Intent{}, false
}

func clipRunes(text string, limit int) string {
	runes := []rune(text)
	if limit <= 0 || len(runes) <= limit {
		return text
	}
	return string(runes[:limit]) + "…"
}

func formatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format(time.RFC3339)
}
