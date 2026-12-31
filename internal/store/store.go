package store

import (
	"crypto/rand"
	"encoding/base32"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/kksty/saker/internal/model"
)

type DB struct {
	Notebooks        []model.Notebook        `json:"notebooks,omitempty"`
	Routes           []model.RouteCheckpoint `json:"routes,omitempty"`
	NoticeDeliveries []NoticeDelivery        `json:"notice_deliveries,omitempty"`
	Instructions     []model.Instruction     `json:"instructions,omitempty"`
	ReadEdges        []Relation              `json:"-"`
	ReadExistence    map[string]string       `json:"-"`
	ReadRevision     uint64                  `json:"-"`
	ContentHash      string                  `json:"-"`
	Memory           *Memory                 `json:"memory,omitempty"`
	Actions          []model.ExternalAction  `json:"actions,omitempty"`
	Version          int                     `json:"version"`
	Intents          []model.Intent          `json:"intents"`
	Facts            []model.Fact            `json:"facts"`
	Evidence         []model.Evidence        `json:"evidence"`
	Goals            []model.Goal            `json:"goals"`
	Reviews          []model.Review          `json:"reviews"`
	Runs             []model.Run             `json:"runs"`
	Playbooks        []model.Playbook        `json:"playbooks,omitempty"`
	OperatorRequests []model.OperatorRequest `json:"operator_requests,omitempty"`
	Messages         []model.Message         `json:"messages,omitempty"`
	MessageSeq       uint64                  `json:"message_seq,omitempty"`

	Documents []model.Document `json:"documents,omitempty"`
}

type Store struct {
	liveRunObservations map[string]*model.RunObservation
	sqlite              *sqliteBackend
	records             map[string]record
	recordKinds         map[string]map[string]record
	readCacheMu         sync.Mutex
	readCache           map[uint64]cachedRead
	readCacheOrder      []uint64
	readCacheBytes      int
	readEpoch           string
	mu                  sync.RWMutex
	path                string
	db                  DB
	rev                 uint64
	committedRev        uint64
	committedMeta       sqliteMeta
	onFact              func(model.Fact, []string)
	onReview            func(model.Fact, model.Review)
}

func (s *Store) OnFact(fn func(model.Fact, []string)) {
	s.mu.Lock()
	s.onFact = fn
	s.mu.Unlock()
}

func (s *Store) OnReview(fn func(model.Fact, model.Review)) {
	s.mu.Lock()
	s.onReview = fn
	s.mu.Unlock()
}

func (s *Store) evidenceURIsLocked(ids []string) []string {
	if len(ids) == 0 {
		return nil
	}
	byID := make(map[string]string, len(s.db.Evidence))
	for _, e := range s.db.Evidence {
		byID[e.ID] = e.URI
	}
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if uri, ok := byID[id]; ok {
			out = append(out, uri)
		}
	}
	return out
}

const schemaVersion = 18

const schemaMinReadable = 18

func CurrentSchemaVersion() int { return schemaVersion }

func Open(path string) (*Store, error) { return OpenSQLite(path) }

func NewCode(n int) string {
	if n <= 0 {
		return ""
	}
	if n > 12 {
		n = 12
	}
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("ledger identity entropy unavailable: " + err.Error())
	}
	code := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b[:])
	return strings.ToLower(code[:n])
}

func NewID(prefix string) string {
	return prefix + "_" + NewCode(7)
}

func (s *Store) uniqueIDLocked(prefix string) string {
	for {
		id := NewID(prefix)
		exists := false
		for kind := range s.recordKinds {
			if _, ok := s.records[recordKey(kind, id)]; ok {
				exists = true
				break
			}
		}
		if !exists {
			return id
		}
	}
}

func (s *Store) flush(kinds ...string) error {
	s.rev++
	return s.flushNoRev(kinds...)
}

func (s *Store) flushNoRev(kinds ...string) error { return s.flushSQLite(kinds...) }

func (s *Store) CreateIntent(in model.Intent) (model.Intent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	created, err := s.createIntentLocked(in)
	if err != nil {
		return model.Intent{}, err
	}
	return created, s.flush("intent")
}

func (s *Store) createIntentLocked(in model.Intent) (model.Intent, error) {
	in.ParentIntentID = strings.TrimSpace(in.ParentIntentID)
	if err := s.applyInitialContextLocked(&in); err != nil {
		return model.Intent{}, err
	}
	s.snapshotPremiseClaimsLocked(&in)
	now := time.Now()
	in.ID = s.uniqueIDLocked("in")
	if err := s.validateIntentParentLocked(in.ID, in.ParentIntentID); err != nil {
		return model.Intent{}, err
	}
	in.Status = model.StatusPending
	in.CreatedAt, in.UpdatedAt = now, now
	in = detachIntent(in)
	s.db.Intents = append(s.db.Intents, in)
	return detachIntent(in), nil
}

func (s *Store) ListIntents() []model.Intent {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]model.Intent, len(s.db.Intents))
	for i, in := range s.db.Intents {
		out[i] = markIntentDoneReceipt(detachIntent(in), s.db.Facts)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out
}

func (s *Store) GetIntent(id string) (model.Intent, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, in := range s.db.Intents {
		if in.ID == id {
			return markIntentDoneReceipt(detachIntent(in), s.db.Facts), true
		}
	}
	return model.Intent{}, false
}

func (s *Store) ReopenIntent(id string) (model.Intent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.db.Intents {
		in := &s.db.Intents[i]
		if in.ID != id {
			continue
		}
		if in.Status != model.StatusParked {
			return detachIntent(*in), fmt.Errorf("intent %s 不是停放状态（%s）", id, in.Status)
		}
		in.Status = model.StatusPending
		in.ParkReason = ""
		in.ParkedPremiseFactIDs = nil
		in.ParkedPremiseClaims = nil
		in.ParkedAt = nil
		in.StoppedBy, in.StoppedReason = "", ""
		in.HandoffOperation = ""
		in.ClearDoneDeclared()
		in.UpdatedAt = time.Now()
		return detachIntent(*in), s.flush("intent")
	}
	return model.Intent{}, fmt.Errorf("intent %s not found", id)
}

func (s *Store) UpdateIntent(id string, fn func(*model.Intent)) (model.Intent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.db.Intents {
		if s.db.Intents[i].ID != id {
			continue
		}
		previous := detachIntent(s.db.Intents[i])
		fn(&s.db.Intents[i])
		row := detachIntent(s.db.Intents[i])
		if err := s.validateIntentStructureLocked(&row, previous); err != nil {
			s.db.Intents[i] = previous
			return model.Intent{}, err
		}
		s.db.Intents[i] = row
		s.db.Intents[i].UpdatedAt = time.Now()
		return detachIntent(s.db.Intents[i]), s.flush("intent")
	}
	return model.Intent{}, fmt.Errorf("intent %s not found", id)
}

func (s *Store) UpdateIntentIfCurrent(id, status, runID string, fn func(*model.Intent)) (model.Intent, bool, error) {
	return s.updateIntentIfCurrent(id, status, runID, nil, fn)
}

func (s *Store) UpdateIntentIfStopped(id, status, runID, stoppedBy string, fn func(*model.Intent)) (model.Intent, bool, error) {
	return s.updateIntentIfCurrent(id, status, runID, func(in *model.Intent) bool {
		return in.StoppedBy == stoppedBy
	}, fn)
}

func (s *Store) updateIntentIfCurrent(id, status, runID string, match func(*model.Intent) bool, fn func(*model.Intent)) (model.Intent, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.db.Intents {
		in := &s.db.Intents[i]
		if in.ID != id {
			continue
		}
		if in.Status != status || in.RunID != runID || (match != nil && !match(in)) {
			return detachIntent(*in), false, nil
		}
		previous := detachIntent(*in)
		fn(in)
		if err := s.validateIntentStructureLocked(in, previous); err != nil {
			return model.Intent{}, false, err
		}
		*in = detachIntent(*in)
		in.UpdatedAt = time.Now()
		out := detachIntent(*in)
		err := s.flush("intent")
		return out, err == nil, err
	}
	return model.Intent{}, false, fmt.Errorf("intent %s not found", id)
}

func (s *Store) UpdateIntentWhen(id string, allow func(model.Intent) bool, fn func(*model.Intent)) (model.Intent, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.db.Intents {
		in := &s.db.Intents[i]
		if in.ID != id {
			continue
		}
		if allow != nil && !allow(detachIntent(*in)) {
			return detachIntent(*in), false, nil
		}
		previous := detachIntent(*in)
		fn(in)
		if err := s.validateIntentStructureLocked(in, previous); err != nil {
			return model.Intent{}, false, err
		}
		*in = detachIntent(*in)
		in.UpdatedAt = time.Now()
		out := detachIntent(*in)
		err := s.flush("intent")
		return out, err == nil, err
	}
	return model.Intent{}, false, fmt.Errorf("intent %s not found", id)
}

func (s *Store) AddFact(f model.Fact) (model.Fact, error) {
	s.mu.Lock()
	f = detachFact(f)
	f.Withheld, f.SummaryTruncated = nil, false
	f.ID = s.uniqueIDLocked("f")
	if f.CreatedAt.IsZero() {
		f.CreatedAt = time.Now()
	}
	if f.DeclaredConfidence == "" {
		f.ConfidenceSource = ""
	} else if f.ConfidenceSource == "" {
		f.ConfidenceSource = model.ValueSourceDeclared
	}
	if f.Proof == "" {
		f.ProofSource = ""
	} else if f.ProofSource == "" {
		f.ProofSource = model.ValueSourceDeclared
	}
	f.RetractedAt, f.RetractedBy, f.RetractedRunID = nil, "", ""
	f.RetractionReason, f.RetractedClaimVersion = "", 0
	f.ClaimEnteredAt = nil
	f.ClaimVersion, f.ClaimHash = 1, claimHash(f)
	s.db.Facts = append(s.db.Facts, f)
	err := s.flush("fact")
	hook := s.onFact
	uris := s.evidenceURIsLocked(f.EvidenceIDs)
	s.mu.Unlock()

	if err == nil && hook != nil {
		hook(f, uris)
	}

	return detachFact(f), err
}

// applyFactChange reuses the claim-version/hash rules of UpdateFact for both a
// single update and an atomic batch.
func applyFactChange(previous model.Fact, fn func(*model.Fact)) model.Fact {
	row := detachFact(previous)
	if fn != nil {
		fn(&row)
	}
	row.Withheld, row.SummaryTruncated = nil, false
	if row.DeclaredConfidence != previous.DeclaredConfidence {
		if row.DeclaredConfidence == "" {
			row.ConfidenceSource = ""
		} else if row.ConfidenceSource == previous.ConfidenceSource {
			row.ConfidenceSource = model.ValueSourceDeclared
		}
	}
	if row.Proof != previous.Proof {
		if row.Proof == "" {
			row.ProofSource = ""
		} else if row.ProofSource == previous.ProofSource {
			row.ProofSource = model.ValueSourceDeclared
		}
	}
	row.ClaimEnteredAt = previous.ClaimEnteredAt
	row.ClaimHash = claimHash(row)
	if row.ClaimHash != previous.ClaimHash {
		row.ClaimVersion = previous.ClaimVersion + 1
		row.RetractedAt, row.RetractedBy, row.RetractedRunID = nil, "", ""
		row.RetractionReason, row.RetractedClaimVersion = "", 0
	} else {
		row.ClaimVersion = previous.ClaimVersion
	}
	return detachFact(row)
}

func (s *Store) UpdateFact(id string, fn func(*model.Fact)) (model.Fact, error) {
	s.mu.Lock()
	var out model.Fact
	index := -1
	for i := range s.db.Facts {
		if s.db.Facts[i].ID != id {
			continue
		}
		out = applyFactChange(s.db.Facts[i], fn)
		s.db.Facts[i] = out
		index = i
		break
	}
	if index < 0 {
		s.mu.Unlock()
		return model.Fact{}, fmt.Errorf("fact %s not found", id)
	}
	err := s.flush("fact")
	if err == nil {
		out = detachFact(s.db.Facts[index])
	}
	hook := s.onFact
	uris := s.evidenceURIsLocked(out.EvidenceIDs)
	s.mu.Unlock()
	if err == nil && hook != nil {
		hook(out, uris)
	}

	return out, err
}

func (s *Store) RunFactCount(runID string) int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	seen := make(map[string]bool, len(s.db.Facts))
	for _, f := range s.db.Facts {
		if f.SourceRunID == runID {
			seen[f.ID] = true
		}
	}
	return len(seen)
}

func (s *Store) RunFacts(runID string) []model.Fact {
	if strings.TrimSpace(runID) == "" {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []model.Fact
	for _, f := range s.db.Facts {
		if f.SourceRunID == runID {
			out = append(out, detachFact(f))
		}
	}
	return out
}

func (s *Store) WithdrawFact(id, actor, runID, reason string) (model.Fact, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return model.Fact{}, fmt.Errorf("撤回必须写理由：说明为什么这条记录不应保留")
	}
	s.mu.Lock()
	var out model.Fact
	found, changed := false, false
	for i := range s.db.Facts {
		if s.db.Facts[i].ID != id {
			continue
		}
		f := &s.db.Facts[i]
		if f.Withdrawn() {
			out = detachFact(*f)
			found = true
			break
		}
		now := time.Now()
		f.RetractedAt = &now
		f.RetractedBy = actor
		f.RetractedRunID = runID
		f.RetractionReason = reason
		f.RetractedClaimVersion = f.ClaimVersion
		s.db.Facts[i] = detachFact(*f)
		out = detachFact(s.db.Facts[i])
		found, changed = true, true
		break
	}
	if !found {
		s.mu.Unlock()
		return model.Fact{}, fmt.Errorf("fact %s not found", id)
	}
	if !changed {
		s.mu.Unlock()
		return out, nil
	}
	err := s.flush("fact")
	hook := s.onFact
	uris := s.evidenceURIsLocked(out.EvidenceIDs)
	s.mu.Unlock()
	if err == nil && hook != nil {
		hook(out, uris)
	}

	return out, err
}

func (s *Store) ListFacts(intentID string, limit int) []model.Fact {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]model.Fact, 0, len(s.db.Facts))
	for _, f := range s.db.Facts {
		if intentID == "" || f.IntentID == intentID {
			out = append(out, detachFact(f))
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

func (s *Store) AddEvidence(e model.Evidence) (model.Evidence, error) {
	e, err := normalizeEvidence(e)
	if err != nil {
		return model.Evidence{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if e.Digest != "" && e.IntentID != "" {
		for _, old := range s.db.Evidence {
			if old.IntentID == e.IntentID && old.URI == e.URI && old.Digest == e.Digest &&
				old.SourceURI == e.SourceURI && old.From == e.From && old.Name == e.Name && old.Mime == e.Mime && old.Size == e.Size &&
				old.Conditions.Equal(e.Conditions) {
				return old, nil
			}
		}
	}
	e.ID = s.uniqueIDLocked("e")
	if e.CreatedAt.IsZero() {
		e.CreatedAt = time.Now()
	}
	s.db.Evidence = append(s.db.Evidence, e)
	return e, s.flush("evidence")
}

func (s *Store) AddRun(r model.Run) (model.Run, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r.ID = s.uniqueIDLocked("r")
	stampRunIdentity(&r)
	r.StartedAt = time.Now()
	r.Status = "running"
	r = detachRun(r)
	s.db.Runs = append(s.db.Runs, r)
	return detachRun(r), s.flush("run")
}

func (s *Store) NoteEvent(id string, at time.Time, kind, tool, text string) {
	s.NoteHarnessEvent(id, at, kind, tool, text, "")
}

func (s *Store) TouchRunEvent(id string, at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.db.Runs {
		if s.db.Runs[i].ID != id {
			continue
		}
		s.db.Runs[i].LastEventAt = &at
		s.db.Runs[i].Events++
		return
	}
}

func (s *Store) NoteHarnessEvent(id string, at time.Time, kind, tool, text, callID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.db.Runs {
		if s.db.Runs[i].ID != id {
			continue
		}
		s.db.Runs[i].LastEventAt = &at
		s.db.Runs[i].Events++
		run := &s.db.Runs[i]
		switch kind {
		case "turn_started":
			run.HarnessTurnEnded = false
		case "turn_ended", "session_ended":
			run.HarnessTurnEnded = true
			run.OpenToolCalls = nil
		case "tool_call", "tool_result":
			if callID != "" && !run.HarnessTurnEnded {
				if kind == "tool_call" {
					if run.OpenToolCalls == nil {
						run.OpenToolCalls = make(map[string]bool)
					}
					run.OpenToolCalls[callID] = true
				} else {
					delete(run.OpenToolCalls, callID)
				}
			}
		}
		if kind == "turn_started" {
			s.db.Runs[i].LastTurnStartedAt = &at
		}
		switch kind {
		case "", "usage", "message_delta", "raw", "turn_started":
		default:
			s.db.Runs[i].LastEventKind = kind
			s.db.Runs[i].LastEventTool = tool
			s.db.Runs[i].LastEventText = clipEventText(text, 160)
		}
		break
	}
}

func (s *Store) ObserveRun(id, sessionID string, failed bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.db.Runs {
		r := &s.db.Runs[i]
		if r.ID != id {
			continue
		}
		if failed {
			r.ToolFailures++
		}
		if sessionID != "" && r.SessionID != sessionID {
			r.SessionID = sessionID
			return s.flush("run")
		}
		return nil
	}
	return fmt.Errorf("run %s not found", id)
}

func (s *Store) ObserveToolResult(id string, at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.db.Runs {
		run := &s.db.Runs[i]
		if run.ID != id {
			continue
		}
		run.ObservedResults++
		if run.FirstObservationAt == nil {
			v := at
			run.FirstObservationAt = &v
		}
		return
	}
}

func (s *Store) NoteRunFact(runID string, at time.Time) {
	runID = strings.TrimSpace(runID)
	if runID == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.db.Runs {
		run := &s.db.Runs[i]
		if run.ID != runID {
			continue
		}
		if run.LastFactAt != nil && !at.After(*run.LastFactAt) {
			return
		}
		v := at
		run.LastFactAt = &v
		return
	}
}

func (s *Store) noteRunAcceptanceLocked(runID string, at time.Time) {
	runID = strings.TrimSpace(runID)
	if runID == "" {
		return
	}
	for i := range s.db.Runs {
		run := &s.db.Runs[i]
		if run.ID != runID {
			continue
		}
		if run.LastAcceptanceAt != nil && !at.After(*run.LastAcceptanceAt) {
			return
		}
		v := at
		run.LastAcceptanceAt = &v
		return
	}
}

func (s *Store) MarkLedgerNudge(runID string, at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.db.Runs {
		run := &s.db.Runs[i]
		if run.ID != runID {
			continue
		}
		v := at
		run.LedgerNudgeAt = &v
		return
	}
}

func clipEventText(s string, n int) string {
	s = strings.TrimSpace(s)
	if n <= 0 {
		return s
	}
	r := []rune(s)
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n]) + "…"
}

func (s *Store) UpdateRun(id string, fn func(*model.Run)) (model.Run, error) {
	r, _, err := s.updateRun(id, false, fn)
	return r, err
}

func (s *Store) FinishRunningRun(id string, fn func(*model.Run)) (bool, error) {
	_, applied, err := s.updateRun(id, true, fn)
	return applied, err
}

func (s *Store) updateRun(id string, runningOnly bool, fn func(*model.Run)) (model.Run, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.db.Runs {
		if s.db.Runs[i].ID != id {
			continue
		}
		if runningOnly && s.db.Runs[i].Status != model.RunRunning {
			return model.Run{}, false, nil
		}
		s.db.Runs[i] = detachRun(s.db.Runs[i])
		fn(&s.db.Runs[i])
		s.db.Runs[i] = detachRun(s.db.Runs[i])
		if s.db.Runs[i].Status != model.RunRunning && s.db.Runs[i].CancelCause != model.CancelCauseActionWait {
			s.markActionsUnknownLocked(id)
		}
		return detachRun(s.db.Runs[i]), true, s.flush("run", "action", "intent")
	}
	return model.Run{}, false, fmt.Errorf("run %s not found", id)
}

func (s *Store) RecordRunIngest(runID string, out model.IngestOutcome) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.db.Runs {
		if s.db.Runs[i].ID != runID {
			continue
		}
		s.db.Runs[i].Ingest = detachIngestOutcome(&out)
		return s.flushNoRev("run")
	}
	return fmt.Errorf("run %s not found", runID)
}

func (s *Store) UpdateRunDiagnostics(id string, fn func(*model.Run)) (model.Run, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.db.Runs {
		if s.db.Runs[i].ID != id {
			continue
		}
		s.db.Runs[i] = detachRun(s.db.Runs[i])
		fn(&s.db.Runs[i])
		s.db.Runs[i] = detachRun(s.db.Runs[i])
		return detachRun(s.db.Runs[i]), s.flushNoRev("run")
	}
	return model.Run{}, fmt.Errorf("run %s not found", id)
}

func (s *Store) GetRun(id string) (model.Run, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, r := range s.db.Runs {
		if r.ID == id {
			return detachRun(r), true
		}
	}
	return model.Run{}, false
}

func (s *Store) ProgressRun(id string, contextTokens int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.db.Runs {
		if s.db.Runs[i].ID != id {
			continue
		}
		if contextTokens > s.db.Runs[i].ContextTokens {
			s.db.Runs[i].ContextTokens = contextTokens
		}
		return
	}
}

func (s *Store) ProgressWindow(id string, window int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.db.Runs {
		if s.db.Runs[i].ID != id {
			continue
		}
		s.db.Runs[i].ContextWindow = window
		return
	}
}

func (s *Store) RecordRunHandoffCycle(id string, cycle model.HandoffCycle) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.db.Runs {
		if s.db.Runs[i].ID != id {
			continue
		}
		r := &s.db.Runs[i]
		changed := r.HandoffDone != cycle.Done || r.HandoffCycle == nil || *r.HandoffCycle != cycle
		r.HandoffDone = cycle.Done
		snapshot := cycle
		r.HandoffCycle = &snapshot
		if !changed {
			return nil
		}
		return s.flushNoRev("run")
	}
	return fmt.Errorf("run %s not found", id)
}

func (s *Store) PublishRunObservation(id string, observation *model.RunObservation) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if observation == nil {
		delete(s.liveRunObservations, id)
		return
	}
	if s.liveRunObservations == nil {
		s.liveRunObservations = make(map[string]*model.RunObservation)
	}
	s.liveRunObservations[id] = observation
}

func (s *Store) Runs() []model.Run {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]model.Run, len(s.db.Runs))
	for i, r := range s.db.Runs {
		if r.Status == model.RunRunning {
			r.LiveObservation = s.liveRunObservations[r.ID]
		}
		out[i] = detachRun(r)
	}
	return out
}

func (s *Store) Evidence() []model.Evidence {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]model.Evidence, len(s.db.Evidence))
	copy(out, s.db.Evidence)
	return out
}

func (s *Store) AddGoal(g model.Goal) (model.Goal, error) {
	out, _, err := s.AddGoalIdempotent(g)
	return out, err
}

func (s *Store) Goals() []model.Goal {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]model.Goal, len(s.db.Goals))
	for i, g := range s.db.Goals {
		out[i] = markGoalReceipt(detachGoal(g), s.db.Facts)
	}
	return out
}

func (s *Store) PinGoal(id, evidenceID, note string, from []string) (model.Goal, error) {
	return s.PinGoalByRun(id, evidenceID, note, from, "", nil)
}

func (s *Store) PinGoalByRun(id, evidenceID, note string, from []string, byRun string, coverage *model.CoverageReceipt) (model.Goal, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	evidenceID = strings.TrimSpace(evidenceID)
	if evidenceID == "" {
		return model.Goal{}, fmt.Errorf("盖章必须挂证据：evidence_id 不能为空")
	}
	note = strings.TrimSpace(note)
	if note == "" {
		return model.Goal{}, fmt.Errorf("盖章必须写理由：说清这些证据为什么足以证明目标达成")
	}
	from = cleanIDs(from)
	claims := make(map[string]uint64, len(from))
	knownEvidence := map[string]bool{}
	for _, e := range s.db.Evidence {
		knownEvidence[e.ID] = true
	}
	associated := false
	for _, fid := range from {
		r, ok := s.records[recordKey("fact", fid)]
		if !ok {
			return model.Goal{}, fmt.Errorf("引用事实 %s 不存在", fid)
		}
		f := r.value.(model.Fact)
		if f.Unusable() || len(f.EvidenceIDs) == 0 {
			return model.Goal{}, fmt.Errorf("引用事实 %s 已撤回/已否定或没有证据，不能支持目标达成", fid)
		}
		if !model.ReviewableKind(f.Kind) {
			return model.Goal{}, fmt.Errorf("引用事实 %s 是线索（%s），不能支持目标达成", fid, f.Kind)
		}
		available := false
		for _, eid := range f.EvidenceIDs {
			if knownEvidence[eid] {
				available = true
			}
			if eid == evidenceID {
				associated = true
			}
		}
		if !available {
			return model.Goal{}, fmt.Errorf("事实 %s 引用的证据均不存在", fid)
		}
		claims[fid] = f.ClaimVersion
	}
	if len(from) > 0 && !associated {
		return model.Goal{}, fmt.Errorf("所选证据不属于引用事实，不能写入完成收据")
	}
	found := false
	for _, e := range s.db.Evidence {
		if e.ID == evidenceID {
			found = true
			break
		}
	}
	if !found {
		return model.Goal{}, fmt.Errorf("evidence %s 不存在：盖章必须挂真实证据", evidenceID)
	}
	for i := range s.db.Goals {
		if s.db.Goals[i].ID != id {
			continue
		}
		if s.db.Goals[i].Met {
			return model.Goal{}, fmt.Errorf("目标 %s 已经达成", id)
		}
		if s.db.Goals[i].Closed {
			return model.Goal{}, fmt.Errorf("目标 %s 已关闭", id)
		}
		now := time.Now()
		s.db.Goals[i].Met = true
		s.db.Goals[i].EvidenceID = evidenceID
		s.db.Goals[i].Note = note
		s.db.Goals[i].From = from
		s.db.Goals[i].FromClaimVersions = claims
		s.db.Goals[i].CompletedAt = &now
		s.db.Goals[i].MetByRun = strings.TrimSpace(byRun)
		s.db.Goals[i].UpdatedBy = strings.TrimSpace(byRun)
		if s.db.Goals[i].UpdatedBy == "" {
			s.db.Goals[i].UpdatedBy = "operator"
		}
		s.db.Goals[i].Coverage = coverage
		s.noteRunAcceptanceLocked(byRun, now)
		out := markGoalReceipt(detachGoal(s.db.Goals[i]), s.db.Facts)
		_, docChanged := s.syncTaskDocumentToCurrentGoalLocked(s.db.Goals[i].UpdatedBy)
		kinds := []string{"goal"}
		if docChanged {
			kinds = append(kinds, "document")
		}
		return out, s.flush(kinds...)
	}
	return model.Goal{}, fmt.Errorf("goal %s not found", id)
}

func (s *Store) ReopenGoal(id string) (model.Goal, error) {
	return s.reopenGoalByRun(id, "operator")
}

func (s *Store) ReopenGoalByRun(id, by string) (model.Goal, error) {
	if strings.TrimSpace(by) == "" {
		by = "operator"
	}
	return s.reopenGoalByRun(id, by)
}

func (s *Store) reopenGoalByRun(id, by string) (model.Goal, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.db.Goals {
		if s.db.Goals[i].ID != id {
			continue
		}
		if !s.db.Goals[i].Met {
			return model.Goal{}, fmt.Errorf("目标 %s 没有盖章，无需撤销", id)
		}
		if s.db.Goals[i].Closed {
			return model.Goal{}, fmt.Errorf("目标 %s 已关闭", id)
		}
		s.db.Goals[i].Met = false
		s.db.Goals[i].Coverage = nil
		s.db.Goals[i].EvidenceID = ""
		s.db.Goals[i].Note = ""
		s.db.Goals[i].From = nil
		s.db.Goals[i].FromClaimVersions = nil
		s.db.Goals[i].CompletedAt = nil
		s.db.Goals[i].MetByRun = ""
		s.db.Goals[i].UpdatedBy = strings.TrimSpace(by)
		s.db.Goals[i].ReceiptStale, s.db.Goals[i].ReceiptChanged = false, nil
		out := detachGoal(s.db.Goals[i])
		_, docChanged := s.syncTaskDocumentToCurrentGoalLocked(by)
		kinds := []string{"goal"}
		if docChanged {
			kinds = append(kinds, "document")
		}
		return out, s.flush(kinds...)
	}
	return model.Goal{}, fmt.Errorf("goal %s not found", id)
}

func cleanIDs(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, len(in))
	seen := make(map[string]bool, len(in))
	for _, v := range in {
		v = strings.TrimSpace(v)
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}

func (s *Store) ReviewFact(r model.Review) (model.Review, error) {
	s.mu.Lock()
	switch r.Verdict {
	case "pass", "reject", "needs_evidence":
	default:
		s.mu.Unlock()
		return model.Review{}, fmt.Errorf("verdict 不合法：%q", r.Verdict)
	}

	idx := -1
	for i := range s.db.Facts {
		if s.db.Facts[i].ID == r.FactID {
			idx = i
			break
		}
	}
	if idx < 0 {
		s.mu.Unlock()
		return model.Review{}, fmt.Errorf("fact %s not found", r.FactID)
	}
	fact := &s.db.Facts[idx]
	if fact.Withdrawn() {
		s.mu.Unlock()
		return model.Review{}, fmt.Errorf("事实已撤回，不能复核；需要重新采用请先更正断言或由操作员重新裁定")
	}
	if r.ClaimVersion != 0 && (r.ClaimVersion != fact.ClaimVersion || r.ClaimHash != "" && r.ClaimHash != fact.ClaimHash) {
		s.mu.Unlock()
		return model.Review{}, fmt.Errorf("%w（判定 v%d，当前 v%d）", ErrReviewConflict, r.ClaimVersion, fact.ClaimVersion)
	}
	r.ClaimVersion, r.ClaimHash = fact.ClaimVersion, fact.ClaimHash
	r.ID = s.uniqueIDLocked("rv")
	if r.CreatedAt.IsZero() {
		r.CreatedAt = time.Now()
	}
	s.db.Reviews = append(s.db.Reviews, r)
	err := s.flushNoRev("review")
	hook := s.onReview
	f := *fact
	s.mu.Unlock()
	if err == nil && hook != nil {
		hook(f, r)
	}
	return r, err
}

func (s *Store) Reviews(factID string) []model.Review {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]model.Review, 0, len(s.db.Reviews))
	for _, r := range s.db.Reviews {
		if factID == "" || r.FactID == factID {
			out = append(out, r)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out
}

func playbookKey(title string) string {
	return strings.ToLower(strings.TrimSpace(title))
}

func (s *Store) playbookIndexLocked(p model.Playbook) int {
	if p.ID != "" {
		for i := range s.db.Playbooks {
			if s.db.Playbooks[i].ID == p.ID {
				return i
			}
		}
		return -1
	}
	key := playbookKey(p.Title)
	if key == "" {
		return -1
	}
	var matches []int
	for i := range s.db.Playbooks {
		if playbookKey(s.db.Playbooks[i].Title) == key {
			matches = append(matches, i)
		}
	}
	if len(matches) == 0 {
		return -1
	}
	sharesSource := func(i int) bool {
		cur := s.db.Playbooks[i]
		if p.SourceRunID != "" && cur.SourceRunID == p.SourceRunID {
			return true
		}
		for _, a := range p.FromFactIDs {
			for _, b := range cur.FromFactIDs {
				if a == b {
					return true
				}
			}
		}
		return false
	}
	if len(p.FromFactIDs) > 0 {
		for _, i := range matches {
			if sharesSource(i) {
				return i
			}
		}
		for _, i := range matches {
			if len(s.db.Playbooks[i].FromFactIDs) == 0 {
				return i
			}
		}
		return -1
	}
	for _, i := range matches {
		if len(s.db.Playbooks[i].FromFactIDs) == 0 {
			return i
		}
	}
	if p.SourceRunID != "" {
		for _, i := range matches {
			if s.db.Playbooks[i].SourceRunID == p.SourceRunID {
				return i
			}
		}
	}
	if len(matches) == 1 {
		return matches[0]
	}
	return -1
}

func (s *Store) Playbooks() []model.Playbook {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]model.Playbook, len(s.db.Playbooks))
	copy(out, s.db.Playbooks)
	for i := range out {
		out[i] = detachPlaybook(out[i])
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].UpdatedAt.After(out[j].UpdatedAt) })
	return out
}

func (s *Store) PlaybookByID(id string) (model.Playbook, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, p := range s.db.Playbooks {
		if p.ID == id {
			return detachPlaybook(p), true
		}
	}
	return model.Playbook{}, false
}

func (s *Store) UpsertPlaybook(p model.Playbook) (model.Playbook, bool, error) {
	row, receipt, err := s.UpsertPlaybookReceipt(p)
	return row, receipt.Written, err
}

type PlaybookWrite struct {
	Written bool
	Created bool
}

func (s *Store) UpsertPlaybookReceipt(p model.Playbook) (model.Playbook, PlaybookWrite, error) {
	return s.upsertPlaybookReceipt(p, nil)
}

func (s *Store) UpsertPlaybookReceiptIfRunCurrent(p model.Playbook, guard RunWriteGuard) (model.Playbook, PlaybookWrite, error) {
	return s.upsertPlaybookReceipt(p, &guard)
}

func (s *Store) upsertPlaybookReceipt(p model.Playbook, guard *RunWriteGuard) (model.Playbook, PlaybookWrite, error) {
	p.Title = strings.TrimSpace(p.Title)
	p.When = strings.TrimSpace(p.When)
	p.Doc = strings.TrimSpace(p.Doc)
	p.Tags = cleanTags(p.Tags)
	p.RequiredTags = cleanRequirements(p.RequiredTags)
	if err := ValidatePattern(p.Pattern); err != nil {
		return model.Playbook{}, PlaybookWrite{}, err
	}
	p.Pattern = model.NormalizePattern(p.Pattern)
	p = detachPlaybook(p)
	if p.Title == "" {
		return model.Playbook{}, PlaybookWrite{}, fmt.Errorf("playbook 需要 title")
	}
	if p.Outcome != model.PlaybookDeadEnd {
		p.Outcome = model.PlaybookSuccess
	}
	if p.Origin != model.PlaybookFromExecutor {
		p.Origin = model.PlaybookFromCommander
	}
	if p.Status == "" {
		if p.Origin == model.PlaybookFromExecutor {
			p.Status = model.PlaybookConfirmed
		} else {
			p.Status = model.PlaybookCandidate
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if guard != nil && !s.runOwnsLocked(*guard) {
		return model.Playbook{}, PlaybookWrite{}, ErrRunNotCurrent
	}
	now := time.Now()
	idx := s.playbookIndexLocked(p)
	if idx < 0 {
		p.FromFactVersions, p.FromFactClaims = map[string]uint64{}, map[string]uint64{}
		p.Confirmations = nil
		p.ContentVersion = 0
		s.stampPlaybookSourcesLocked(&p, p.FromFactIDs)
		if p.ID == "" {
			p.ID = s.uniqueIDLocked("pb")
		}
		p.CreatedAt, p.UpdatedAt = now, now
		if p.Status == model.PlaybookConfirmed {
			s.confirmDeclarationLocked(&p, p.FromFactIDs, now)
		}
		s.db.Playbooks = append(s.db.Playbooks, p)
		if err := s.flush("playbook"); err != nil {
			return model.Playbook{}, PlaybookWrite{}, err
		}
		return detachPlaybook(p), PlaybookWrite{Written: true, Created: true}, nil
	}

	cur := &s.db.Playbooks[idx]
	p.ID = cur.ID
	switch {
	case p.Origin == model.PlaybookFromExecutor:
		before := cur.ContentDigest()
		beforePattern, beforeRequired := cur.Pattern, cur.RequiredTags
		if p.Pattern != nil {
			cur.Pattern = p.Pattern
		}
		cur.SourceRunID = p.SourceRunID
		if p.RequiredTags != nil {
			cur.RequiredTags = append([]string(nil), p.RequiredTags...)
		}
		if p.When != "" {
			cur.When = p.When
		}
		if p.Doc != "" {
			cur.Doc = p.Doc
		}
		cur.Outcome = p.Outcome
		if cur.ContentDigest() != before || playbookMatcherChanged(beforePattern, beforeRequired, cur.Pattern, cur.RequiredTags) {
			cur.ContentVersion++
		}
		cur.Origin = model.PlaybookFromExecutor
		cur.IntentID = p.IntentID
		cur.Tags = mergeTags(cur.Tags, p.Tags)
		cur.FromFactIDs = mergeIDs(cur.FromFactIDs, p.FromFactIDs)
		s.stampPlaybookSourcesLocked(cur, p.FromFactIDs)
		s.confirmDeclarationLocked(cur, p.FromFactIDs, now)
		cur.UpdatedAt = now
	case cur.Status == model.PlaybookCandidate && cur.Origin != model.PlaybookFromExecutor:
		before := cur.ContentDigest()
		beforePattern, beforeRequired := cur.Pattern, cur.RequiredTags
		if p.Pattern != nil {
			cur.Pattern = p.Pattern
		}
		if p.RequiredTags != nil {
			cur.RequiredTags = append([]string(nil), p.RequiredTags...)
		}
		if p.When != "" {
			cur.When = p.When
		}
		if p.Doc != "" {
			cur.Doc = p.Doc
		}
		cur.Outcome = p.Outcome
		cur.Tags = mergeTags(cur.Tags, p.Tags)
		cur.FromFactIDs = mergeIDs(cur.FromFactIDs, p.FromFactIDs)
		if cur.ContentDigest() != before || playbookMatcherChanged(beforePattern, beforeRequired, cur.Pattern, cur.RequiredTags) {
			cur.ContentVersion++
		}
		s.stampPlaybookSourcesLocked(cur, p.FromFactIDs)
		cur.UpdatedAt = now
	default:
		return detachPlaybook(*cur), PlaybookWrite{}, nil
	}
	if err := s.flush("playbook"); err != nil {
		return model.Playbook{}, PlaybookWrite{}, err
	}
	return detachPlaybook(*cur), PlaybookWrite{Written: true}, nil
}

func (s *Store) stampPlaybookSourcesLocked(p *model.Playbook, ids []string) {
	if p.FromFactVersions == nil {
		p.FromFactVersions = map[string]uint64{}
	}
	if p.FromFactClaims == nil {
		p.FromFactClaims = map[string]uint64{}
	}
	for _, id := range ids {
		r, ok := s.records[recordKey("fact", id)]
		if !ok {
			continue
		}
		p.FromFactVersions[id] = r.version
		if f, ok := r.value.(model.Fact); ok {
			p.FromFactClaims[id] = f.ClaimVersion
		}
	}
}

func (s *Store) confirmDeclarationLocked(p *model.Playbook, declared []string, at time.Time) {
	facts := s.playbookFactsLocked(p.FromFactIDs)
	if len(declared) > 0 {
		p.Status = model.PlaybookCandidate
		if p.SourceProblem(facts) != "" {
			return
		}
		p.Status = model.PlaybookConfirmed
		s.appendPlaybookConfirmationLocked(p, at)
		return
	}
	if p.Status == model.PlaybookConfirmed && len(p.Confirmations) > 0 &&
		p.SourceProblem(facts) == "" && p.ContentProblem() == "" {
		return
	}
	p.Status = model.PlaybookCandidate
}

func (s *Store) appendPlaybookConfirmationLocked(p *model.Playbook, at time.Time) {
	c := model.PlaybookConfirmation{
		At: at, Origin: p.Origin, SourceRunID: p.SourceRunID,
		FromFactIDs:    append([]string(nil), p.FromFactIDs...),
		FromFactClaims: copyVersions(p.FromFactClaims),
		ContentVersion: p.ContentVersion,
		ContentHash:    p.ContentDigest(),
	}
	if n := len(p.Confirmations); n > 0 && samePlaybookConfirmation(p.Confirmations[n-1], c) {
		return
	}
	p.Confirmations = append(p.Confirmations, c)
}

func samePlaybookConfirmation(a, b model.PlaybookConfirmation) bool {
	if a.SourceRunID != b.SourceRunID || a.Origin != b.Origin ||
		a.ContentVersion != b.ContentVersion || a.ContentHash != b.ContentHash ||
		len(a.FromFactIDs) != len(b.FromFactIDs) || len(a.FromFactClaims) != len(b.FromFactClaims) {
		return false
	}
	for i := range a.FromFactIDs {
		if a.FromFactIDs[i] != b.FromFactIDs[i] {
			return false
		}
	}
	for id, v := range a.FromFactClaims {
		if b.FromFactClaims[id] != v {
			return false
		}
	}
	return true
}

func (s *Store) RetirePlaybook(id string, expected time.Time, by, reason string) (model.Playbook, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.db.Playbooks {
		if s.db.Playbooks[i].ID != id {
			continue
		}
		reason = strings.TrimSpace(reason)
		if expected.IsZero() || reason == "" {
			return model.Playbook{}, fmt.Errorf("%w：退役需要 updated_at 和理由", ErrPlaybookEditInvalid)
		}
		if !s.db.Playbooks[i].UpdatedAt.Equal(expected) {
			return model.Playbook{}, ErrPlaybookChanged
		}
		now := time.Now()
		p := &s.db.Playbooks[i]
		p.Status = model.PlaybookRetired
		p.UpdatedAt = now
		p.Curations = append(p.Curations, model.PlaybookCuration{At: now, By: by, Action: model.PlaybookCurateRetire, Reason: reason})
		return detachPlaybook(*p), s.flush("playbook")
	}
	return model.Playbook{}, os.ErrNotExist
}

var ErrPlaybookChanged = errors.New("战场知识已更新，请刷新后再操作")

func (s *Store) DeletePlaybook(id string, updatedAt time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, p := range s.db.Playbooks {
		if p.ID != id {
			continue
		}
		if !p.UpdatedAt.Equal(updatedAt) {
			return ErrPlaybookChanged
		}
		s.db.Playbooks = append(s.db.Playbooks[:i], s.db.Playbooks[i+1:]...)
		return s.flushNoRev("playbook")
	}
	return os.ErrNotExist
}

func cleanTags(in []string) []string {
	out := model.NormalizeTags(in, 8)
	if out == nil {
		return []string{}
	}
	return out
}

func mergeTags(a, b []string) []string {
	combined := make([]string, 0, len(a)+len(b))
	combined = append(combined, a...)
	combined = append(combined, b...)
	out := model.NormalizeTags(combined, 8)
	if out == nil {
		return []string{}
	}
	return out
}

func mergeIDs(a, b []string) []string {
	seen := make(map[string]bool, len(a)+len(b))
	out := make([]string, 0, len(a)+len(b))
	for _, list := range [][]string{a, b} {
		for _, id := range list {
			id = strings.TrimSpace(id)
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

func (s *Store) FactByID(id string) (model.Fact, bool) {
	f, _, ok := s.FactVersion(id)
	return f, ok
}

func (s *Store) FactVersion(id string) (model.Fact, uint64, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	r, ok := s.records[recordKey("fact", id)]
	if !ok {
		return model.Fact{}, 0, false
	}
	f, ok := r.value.(model.Fact)
	return detachFact(f), r.version, ok
}

func (s *Store) EvidenceByID(id string) (model.Evidence, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if r, ok := s.records[recordKey("evidence", id)]; ok {
		if e, ok := r.value.(model.Evidence); ok {
			return detachEvidence(e), true
		}
	}
	for _, e := range s.db.Evidence {
		if e.ID == id {
			return detachEvidence(e), true
		}
	}
	return model.Evidence{}, false
}

func (s *Store) SearchFacts(q, kind string, limit int) []model.Fact {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	q = strings.ToLower(strings.TrimSpace(q))
	out := make([]model.Fact, 0, limit)
	for _, f := range s.db.Facts {
		if kind != "" && f.Kind != kind {
			continue
		}
		if q != "" &&
			!strings.Contains(strings.ToLower(f.Title), q) &&
			!strings.Contains(strings.ToLower(f.Summary), q) &&
			!strings.Contains(strings.ToLower(f.Doc), q) {
			continue
		}
		out = append(out, f)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

func (s *Store) Snapshot() DB {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := s.db.clone()
	out.ReadRevision = s.rev
	if s.db.Memory != nil {
		out.ContentHash = s.db.Memory.ContentHash
	} else {
		out.ContentHash = contentHash(s.records)
	}
	return out
}

func (s *Store) ProjectSessionFacts(facts []model.Fact) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for i, f := range facts {
		current, ok := s.records[recordKey("fact", f.ID)]
		reason, note := model.WithheldMissing, "本次读取未展示正文：当前账本中找不到该记录"
		if ok {
			live := current.value.(model.Fact)
			if !live.Withdrawn() && f.ClaimVersion == live.ClaimVersion && f.ClaimHash == live.ClaimHash {
				facts[i] = live
				continue
			}
			if live.Withdrawn() {
				reason, note = model.WithheldWithdrawn, "本次读取未展示正文：该记录已撤回"
				f.RetractedAt = live.RetractedAt
			} else {
				reason, note = model.WithheldAssertionChanged, "本次读取未展示正文：该记录已有更新断言"
				f.RetractedAt = nil
			}
		}
		placeholder := model.FactPlaceholder(f)
		placeholder.Withheld.Reason = reason
		placeholder.Withheld.Note = note
		facts[i] = placeholder
	}
}

func (db DB) clone() DB {
	out := db
	out.Notebooks = append([]model.Notebook(nil), db.Notebooks...)
	for i := range out.Notebooks {
		out.Notebooks[i] = detachNotebook(out.Notebooks[i])
	}
	out.Routes = append([]model.RouteCheckpoint(nil), db.Routes...)
	out.NoticeDeliveries = append([]NoticeDelivery(nil), db.NoticeDeliveries...)
	out.Instructions = append([]model.Instruction(nil), db.Instructions...)
	out.Actions = append([]model.ExternalAction(nil), db.Actions...)
	out.Intents = append([]model.Intent(nil), db.Intents...)
	for i := range out.Intents {
		out.Intents[i] = markIntentDoneReceipt(detachIntent(out.Intents[i]), out.Facts)
	}
	out.Facts = append([]model.Fact(nil), db.Facts...)
	for i := range out.Facts {
		out.Facts[i] = detachFact(out.Facts[i])
	}
	out.Evidence = append([]model.Evidence(nil), db.Evidence...)
	out.Goals = append([]model.Goal(nil), db.Goals...)
	for i := range out.Goals {
		out.Goals[i] = markGoalReceipt(detachGoal(out.Goals[i]), out.Facts)
	}
	out.Reviews = append([]model.Review(nil), db.Reviews...)
	out.Runs = append([]model.Run(nil), db.Runs...)
	for i := range out.Runs {
		out.Runs[i] = detachRun(out.Runs[i])
	}
	out.Playbooks = append([]model.Playbook(nil), db.Playbooks...)
	for i := range out.Playbooks {
		out.Playbooks[i] = detachPlaybook(out.Playbooks[i])
	}
	out.OperatorRequests = append([]model.OperatorRequest(nil), db.OperatorRequests...)
	out.Messages = append([]model.Message(nil), db.Messages...)
	out.Documents = append([]model.Document(nil), db.Documents...)
	return out
}

func (s *Store) Path() string { return s.path }

func (s *Store) Revision() uint64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.rev
}
