// Package store is Saker's ledger persistence.
//
// All project ledgers use embedded SQLite. JSON is only a portable export format.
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
	Notebooks     []model.Notebook        `json:"notebooks,omitempty"`
	Routes        []model.RouteCheckpoint `json:"routes,omitempty"`
	Instructions  []model.Instruction     `json:"instructions,omitempty"`
	ReadEdges     []Relation              `json:"-"`
	ReadExistence map[string]string       `json:"-"`
	ReadRevision  uint64                  `json:"-"`
	ContentHash   string                  `json:"-"`
	Memory        *Memory                 `json:"memory,omitempty"`
	Actions       []model.ExternalAction  `json:"actions,omitempty"`
	Version       int                     `json:"version"`
	Intents       []model.Intent          `json:"intents"`
	Facts         []model.Fact            `json:"facts"`
	Evidence      []model.Evidence        `json:"evidence"`
	Goals         []model.Goal            `json:"goals"`
	Reviews       []model.Review          `json:"reviews"`
	Runs          []model.Run             `json:"runs"`
	// Playbooks is project knowledge, not findings: a reusable tactic with
	// provenance but no evidence and no review lifecycle. It is a table in the
	// same snapshot because the ledger is one atomic state, not because a
	// playbook is a fact — nothing in the fact paths (board counts, report,
	// verification) reads this field (D70).
	Playbooks []model.Playbook `json:"playbooks,omitempty"`
	// OperatorRequests are project-level asks for the operator (authorization,
	// blocked next step). They are control state, not findings: board/report/
	// review never read them, and they do not enter the content digest.
	OperatorRequests []model.OperatorRequest `json:"operator_requests,omitempty"`
	// Messages are participant-to-participant conversation. They share the
	// atomic snapshot because idempotency and delivery state must survive a
	// restart with the rest of the project, but they are not facts: board,
	// report, review and coverage never read this field.
	Messages []model.Message `json:"messages,omitempty"`
	// MessageSeq is the read cursor's high-water mark. It is stored instead of
	// derived from the rows because a withdrawn or swept message is deleted: a
	// maximum over the surviving rows would rewind and a reader's `after`
	// cursor would then skip the next message (D86).
	MessageSeq uint64 `json:"message_seq,omitempty"`

	// Documents are the three project documents the prompts are built from.
	// Each save is a new revision of the same row, so the ledger's version
	// history is the audit trail; no second table stores their text.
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
	// rev counts durable writes. It is the decider's "the world changed" signal
	// for edits no count can see: a fact's title/doc/summary rewritten, a ref
	// added, a row changed while it sat outside the board's top-N (D79). Live
	// pulse touches (NoteEvent, ProgressRun) deliberately do not bump it — those
	// are "still alive", not news, and waking on them would burn a round per
	// event.
	rev uint64
	// Committed metadata shares copy-on-write Memory. The record indexes own
	// the committed row bytes independently of mutable working rows in db.
	committedRev  uint64
	committedMeta sqliteMeta
	// onFact is called after a write, outside the lock. The instance uses it to
	// mirror vulnerabilities into the global library; the store itself stays
	// project-scoped and knows nothing about the library.
	onFact func(model.Fact, []string)
	// onReview is called after a review record is appended, outside the lock.
	// Reviews no longer change the fact, so the mirror needs its own hook to keep
	// the library's review history current.
	onReview func(model.Fact, model.Review)
}

// OnFact registers a mirror hook. It runs with the store unlocked, after the
// write is durable: a hook that reads this store would deadlock otherwise.
func (s *Store) OnFact(fn func(model.Fact, []string)) {
	s.mu.Lock()
	s.onFact = fn
	s.mu.Unlock()
}

// OnReview registers the review mirror hook. Like OnFact it runs with the store
// unlocked, after the record is durable.
func (s *Store) OnReview(fn func(model.Fact, model.Review)) {
	s.mu.Lock()
	s.onReview = fn
	s.mu.Unlock()
}

// evidenceURIsLocked maps evidence ids to case-relative URIs. Caller holds the
// lock.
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

// schemaVersion is the ledger layout this build writes; schemaMinReadable is
// the oldest layout it accepts. From schema 18 on, the ledger no longer has
// proposal rows: an executor's next step is a pending intent registered through
// the intent path. Schema 17 ledgers may still contain proposal rows the new
// code must not reinterpret, so they are refused rather than migrated.
const schemaVersion = 18

const schemaMinReadable = 18

// CurrentSchemaVersion is the layout this build writes and accepts. It is
// exported for fixtures that build a ledger snapshot directly: a hard-coded
// number in a test is a silent schema claim that stops being true on the next
// bump.
func CurrentSchemaVersion() int { return schemaVersion }

func Open(path string) (*Store, error) { return OpenSQLite(path) }

// NewCode returns n lowercase base32 characters (5 random bits each) from the
// system entropy source. Identifiers are the only consumer: each caller owns its
// uniqueness rule (uniqueIDLocked inside a ledger, Manager.uniqueID across
// project directories), because a random code alone cannot promise it.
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
	// 8 bytes encode to 13 base32 characters, enough for the 12-character cap.
	code := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b[:])
	return strings.ToLower(code[:n])
}

// NewID is a record identity: prefix + "_" + 7 base32 characters (35 random
// bits). Portability matters more than length here: an imported ledger keeps its
// historical ids, which may encode a different width, and nothing parses them.
func NewID(prefix string) string {
	return prefix + "_" + NewCode(7)
}

// Call with the store lock held. Short identities must never overwrite a
// surviving imported record, even in the unlikely event of a random collision.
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

// flush must be called with the write lock held.
//
// Affected rows, revisions, indexes and metadata commit in one SQLite
// transaction. A failed commit restores the last committed in-memory state.
func (s *Store) flush(kinds ...string) error {
	s.rev++
	return s.flushNoRev(kinds...)
}

// flushNoRev persists without bumping the decider's change counter. Messages
// use it: they are durable project state, but a chat line is not a change to the
// fact/intent graph, and waking the commander once per message would burn a
// model round for nothing (D79 defines rev as that wake signal, not a raw write
// count).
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

// createIntentLocked is the one intent-creation path. Caller holds the write
// lock and is responsible for flushing the kinds it touched.
func (s *Store) createIntentLocked(in model.Intent) (model.Intent, error) {
	if err := s.applyInitialContextLocked(&in); err != nil {
		return model.Intent{}, err
	}
	s.snapshotPremiseClaimsLocked(&in)
	now := time.Now()
	in.ID = s.uniqueIDLocked("in")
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

// ReopenIntent moves a parked intent back to pending. Re-opening is explicit:
// a park is a decision, so undoing it is one too (docs/06, D9).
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
		// A park invalidated any handoff token taken before it (ParkIntentBy
		// drops it in the same write). Reopening returns the direction to the
		// queue as a plain pending unit, so a leftover token — an older ledger
		// shape, or another stop writer that did not own it — must not survive
		// to block the next claim.
		in.HandoffOperation = ""
		// Reopening puts the direction back on the queue: a completion that a
		// previous turn declared is history now, not the current state.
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

// UpdateIntentIfCurrent prepares a lifecycle transition only for the run/status
// the caller inspected. Stale retries must not reset an already claimed run.
func (s *Store) UpdateIntentIfCurrent(id, status, runID string, fn func(*model.Intent)) (model.Intent, bool, error) {
	return s.updateIntentIfCurrent(id, status, runID, nil, fn)
}

// UpdateIntentIfStopped is UpdateIntentIfCurrent plus the stop actor the caller
// inspected. A concurrent stop changes StoppedBy/StoppedReason without touching
// status or runID; a settle that read the old row must not overwrite that
// decision. Unmatched stop fields are a lost CAS, not an error.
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

// UpdateIntentWhen runs fn only when allow accepts the row as it is under the
// write lock. Guards that depend on the caller's identity or on a state another
// writer can change between a read and a write (for example "may this caller
// release this hold?") must be evaluated here: checking a detached snapshot and
// then calling UpdateIntent would overwrite a stop that landed in between.
// A refused predicate is a lost race, not an error.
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
	// Read-projection state is never persisted in the ledger.
	f.Withheld, f.SummaryTruncated = nil, false
	f.ID = s.uniqueIDLocked("f")
	if f.CreatedAt.IsZero() {
		f.CreatedAt = time.Now()
	}
	// DeclaredConfidence/Proof are optional declarations: empty means the
	// writer did not declare a value and is never rewritten to observed/dynamic.
	// A non-empty value supplied on a new row is explicit provenance; the
	// declaration channel preserves the old value and source on updates.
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
	// Withdrawal is a state change on an existing assertion, never a birth
	// state: a new row is active and its retraction fields are empty.
	f.RetractedAt, f.RetractedBy, f.RetractedRunID = nil, "", ""
	f.RetractionReason, f.RetractedClaimVersion = "", 0
	// Origin is writer-declared provenance, never inferred: an empty value stays
	// empty and reads as unknown on the board instead of being defaulted to
	// heuristic. A historical row that already carries "heuristic" is left as
	// written.
	// A new row is the first version of its assertion. The fingerprint is
	// computed from the claim only, never from the withdrawal bookkeeping or the
	// display title (see claimHash).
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

// FindFact is gone: matching explicit observations by (intent, kind, title)
// made two real observations with the same label collapse into one row. The
// remaining title identity belongs to a single derived note and lives in
// FindDerivedFact (claim.go); explicit declarations resolve through
// FindDeclaration by writer-supplied identity (D74).

// UpdateFact mutates an existing row and flushes. The ID and CreatedAt stay:
// a live fact that later gains evidence is the same fact, not a new one.
//
// Changing the claim itself (summary, doc, evidence, tags, proof, ...) starts a
// new assertion version and clears a withdrawal: the retraction belonged to the
// old assertion, and carrying it forward would let a correction hide under an
// old "do not use" mark. Bookkeeping-only writes (source run, declaration ref,
// display title) keep the version and the withdrawal exactly as written.
func (s *Store) UpdateFact(id string, fn func(*model.Fact)) (model.Fact, error) {
	s.mu.Lock()
	var out model.Fact
	index := -1
	for i := range s.db.Facts {
		if s.db.Facts[i].ID != id {
			continue
		}
		previous := s.db.Facts[i]
		s.db.Facts[i] = detachFact(previous)
		fn(&s.db.Facts[i])
		row := &s.db.Facts[i]
		// Read-projection state is never persisted in the ledger.
		row.Withheld, row.SummaryTruncated = nil, false
		// DeclaredConfidence/Proof are not defaulted here: an empty field stays
		// empty, and a correction that omits the field leaves the stored value
		// untouched (the declaration layer preserves it). An actual value change
		// in the closure is an explicit new declaration unless the caller set a
		// provenance source itself.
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
		row.ClaimHash = claimHash(*row)
		claimChanged := row.ClaimHash != previous.ClaimHash
		if claimChanged {
			row.ClaimVersion = previous.ClaimVersion + 1
			row.RetractedAt, row.RetractedBy, row.RetractedRunID = nil, "", ""
			row.RetractionReason, row.RetractedClaimVersion = "", 0
		} else {
			row.ClaimVersion = previous.ClaimVersion
		}
		s.db.Facts[i] = detachFact(s.db.Facts[i])
		out = detachFact(s.db.Facts[i])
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

// RunFactCount counts the distinct facts this run declared into the ledger
// (Fact.SourceRunID == runID). Structured declarations commit while the run is
// live, so this is readable before settlement; the file channel's rows carry the
// same SourceRunID once settlement registers them, so both transports count
// under one rule.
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

// RunFacts returns the rows this run declared (Fact.SourceRunID == runID) as
// detached copies. It exists for live readers that need the content, not just a
// count — the evaluator stop line asks "did this run add acceptance evidence
// since the last round". The read is scoped to one run so it never clones the
// whole ledger. Structured declarations commit while the run is live; the file
// channel's rows carry the same SourceRunID once settlement registers them.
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

// WithdrawFact marks the current assertion withdrawn. It is a state change on an
// existing row, never a delete: the id, the evidence and every earlier version
// stay readable, and the change itself enters the version journal.
//
// The actor rules live in the API (authoring direction or operator); the store
// enforces only what the ledger needs: a reason, an existing row, and the
// transition itself. Repeating a withdrawal is a no-op that returns the row, so
// a retried request cannot overwrite the first actor or reason.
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
	// Replaying a committed declaration must keep its proof identity. The same
	// preserved bytes at the same source in one intent reuse their first
	// admission; a new capture time belongs to the fact's observation metadata.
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

// NoteEvent updates the live pulse of a running run without flushing to disk.
// It is called for every executor event: the board needs to see activity, but
// a durable transaction per event would make the ledger the bottleneck. A
// later run write persists the pulse; finish replaces Events with the harness's
// authoritative count.
//
// Beyond the counter it keeps the one-line glance: the most recent *meaningful*
// event's kind/tool/text. Usage and delta events keep the counter moving but do
// not overwrite the glance — "still alive" is not "doing something", and a
// board that says "usage" on every run tells the decider nothing.
//
// The text is clipped here, at the write: this field rides in every board
// prompt, so it must stay a glance, not a transcript. The run_events tool
// carries the tail for the rounds that need to look closer (D57, D71).
func (s *Store) NoteEvent(id string, at time.Time, kind, tool, text string) {
	s.NoteHarnessEvent(id, at, kind, tool, text, "")
}

// TouchRunEvent records a child session's activity without feeding the root
// run's turn/tool state. A subagent event is part of the run's work (so it keeps
// the idle reaper from killing a run whose parent turn is waiting), but its
// turn_ended is not the parent's terminal and its tool ids are not the parent's
// open calls. Only the pulse and the event counter move here.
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
			// Persisted by the run's finish (which overwrites/flushes the row).
			// Redelivery uses it as "messages from this instant on may be
			// unread"; zero means the run never started a turn.
			s.db.Runs[i].LastTurnStartedAt = &at
		}
		switch kind {
		case "", "usage", "message_delta", "raw", "turn_started":
			// Keep the previous glance.
		default:
			s.db.Runs[i].LastEventKind = kind
			s.db.Runs[i].LastEventTool = tool
			s.db.Runs[i].LastEventText = clipEventText(text, 160)
		}
		break
	}
}

// ObserveRun records execution metadata separately from the human-readable pulse.
// Failures are transient until the next durable write, like NoteEvent. Session
// identity is flushed once so communication remains attributable after restart.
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

// ObserveToolResult records one tool result seen by the run's own session. It
// is deliberately not a progress counter: a denied or blocked result is the
// observation a dead-end note exists to preserve. The field is transient while
// the run is live and is written with the run row at settlement, like NoteEvent.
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

// NoteRunFact records the ledger creation time of a fact this run declared. The
// ledger-lag hint compares it with FirstObservationAt; it is the write time,
// never the observed_at the writer supplied, so a backfilled observation time
// cannot make an old declaration look timely. No flush: the fact write already
// flushed the ledger, and the run row is written when it settles (the same
// contract as NoteEvent).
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

// noteRunAcceptanceLocked records acceptance evidence contributed by one run
// (today: the goal receipt it stamped). Caller holds the write lock. It needs no
// separate flush: the run row is written when the run settles, like the other
// live pulse fields. The evaluator's own dry-round counter is written by the
// session-health path, not here: it counts eval_end verdicts, not goal receipts.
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

// MarkLedgerNudge records that the control plane asked this run to ledger its
// confirmed observations. Like the other live pulse fields it is written with
// the run row at settlement; while the run lives it is the one-per-stretch
// guard that keeps a 30s watchdog tick from repeating the same hint.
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

// FinishRunningRun tests ownership of the first terminal write under the same
// lock as the write. Duplicate receipts do not flush or settle actions again.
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

// RecordRunIngest stores one run's structured handoff settlement. It is not a
// fact/intent graph change, so it uses flushNoRev and does not run UpdateRun's
// action cleanup: replaying an old batch must not rewrite unrelated action rows.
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

// UpdateRunDiagnostics writes a run's diagnostic fields without treating the
// run as settling: no action cleanup and no decider wake. Offline repair uses it
// so replaying an old batch cannot rewrite unrelated action rows.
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

// ProgressRun records the live context pulse of a running run without flushing
// to disk: one write per model call would make the ledger the bottleneck, and
// the settled run is written by finish (the same contract as NoteEvent).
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

// ProgressWindow records the harness-resolved context window while the run is
// live, without flushing: the window is constant for the run, so the first
// report is the useful one, and the settled run is written by finish. The
// console pressure bar needs it before the run ends (D80).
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

// RecordRunHandoffDone stores the commander pressure cycle's state at the end of
// a round. It deliberately skips the decider's change counter (flushNoRev): this
// is scheduler memory recovered after a restart, not a fact/intent graph change,
// and waking the commander for its own bookkeeping is exactly what D79 forbids.
func (s *Store) RecordRunHandoffDone(id string, done bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.db.Runs {
		if s.db.Runs[i].ID != id {
			continue
		}
		if s.db.Runs[i].HandoffDone == done {
			return nil
		}
		s.db.Runs[i].HandoffDone = done
		return s.flushNoRev("run")
	}
	return fmt.Errorf("run %s not found", id)
}

// PublishRunObservation stores an immutable live snapshot outside the ledger.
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

// Runs returns detached copies, one per row, for the same reason Snapshot does:
// a caller keeps the values after the lock is released while writers edit the
// live rows in place (UpdateRun, and the instruction notice/ack paths write into
// the row's maps directly). A shallow copy shares those maps with the ledger, so
// a reader that marshals a run while an executor acknowledges an instruction
// races a map write — Go turns that into `fatal error: concurrent map read and
// map write`, which no recover catches: the whole control plane dies with every
// project's scheduling. Detaching is the same rule detachIntent follows.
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

// ---- goals ----

// AddGoal appends one goal. It is the plain create path the operator console
// uses (the agent surface cannot create goals); the explicit "append a goal and
// continue" path uses AddGoalIdempotent so a retried request finds the goal it
// already created instead of appending a second one.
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

// PinGoal stamps the goal on the operator's evidence. Every cited fact must
// exist, stand (not withdrawn or rejected), be an assertion rather than a note,
// and carry its own evidence; the byte check of those originals runs in the API
// handlers before this is called.
func (s *Store) PinGoal(id, evidenceID, note string, from []string) (model.Goal, error) {
	return s.PinGoalByRun(id, evidenceID, note, from, "", nil)
}

// PinGoalByRun is PinGoal with the stamp's author: the commander run that
// completed the goal, or "" for the operator's manual pin (and for every stamp
// written before MetByRun existed). ReopenGoal's caller uses this to decide
// whether a session may withdraw the stamp at all.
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
		s.db.Goals[i].Coverage = coverage
		// The stamp is the explicit acceptance record; the run that wrote it
		// contributed acceptance evidence at this moment.
		s.noteRunAcceptanceLocked(byRun, now)
		return markGoalReceipt(detachGoal(s.db.Goals[i]), s.db.Facts), s.flush("goal")
	}
	return model.Goal{}, fmt.Errorf("goal %s not found", id)
}

// ReopenGoal withdraws a stamp. Since D97 the judgement belongs to the
// commander, and a judgement can be wrong; until this existed there was no way
// back — the only workaround was to add another goal, which hid the mistake
// instead of correcting it (D98). The receipt is cleared with the stamp:
// note/from/completed_at describe a decision that no longer stands, and a
// reason sitting next to "未达成" would read as if the goal were still met. The
// round that made the stamp still names it in that round's decisions.jsonl.
//
// Only a met goal can be reopened: an open goal has no stamp to withdraw.
func (s *Store) ReopenGoal(id string) (model.Goal, error) {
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
		s.db.Goals[i].ReceiptStale, s.db.Goals[i].ReceiptChanged = false, nil
		return detachGoal(s.db.Goals[i]), s.flush("goal")
	}
	return model.Goal{}, fmt.Errorf("goal %s not found", id)
}

// cleanIDs trims, drops empties and de-duplicates while keeping the caller's
// order: the citation list is a receipt, so it must not silently reorder.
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

// ---- reviews ----

// ReviewFact appends one independent review record. It never changes the fact:
// a review says who looked, at which assertion version, with what verdict and
// notes; the row keeps its claim and its evidence. A non-zero ClaimVersion binds
// the record to the assertion that was judged: an asynchronous verifier must
// carry the version it started with, and a fact changed meanwhile rejects the
// stale record (ErrReviewConflict) rather than letting a verdict on old content
// look like a verdict on the new one. A zero version is the synchronous human
// verdict: it is recorded under this lock, so "the assertion I judged" is
// exactly the current row.
//
// The record is deliberately not a news event for the decider: a review is
// evidence about a claim, not a change to the ledger's facts, and waking the
// commander for it would buy a round that can only reread the same rows. The
// mirror hook (OnReview) lets the global library show the record.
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

// ---- playbooks ----

// playbookKey is the duplicate guard: case and surrounding whitespace only.
// Folding punctuation away made different tactics collide, the same mistake the
// intent title guard avoids (D21, D54).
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
		// An explicit identity that is not in the ledger is a new entry, even
		// when the title matches an existing one: title is not identity.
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
	// One explicit source lineage: the write continues that row. A different
	// source with the same title is a different tactic and must not overwrite
	// the first one's history.
	if len(p.FromFactIDs) > 0 {
		for _, i := range matches {
			if sharesSource(i) {
				return i
			}
		}
		for _, i := range matches {
			if len(s.db.Playbooks[i].FromFactIDs) == 0 {
				// An unsourced candidate has no source history to lose; the first
				// explicit citation may adopt it.
				return i
			}
		}
		return -1
	}
	// An unsourced write can only continue an unsourced row (or the same source
	// run). If several independent sourced rows share the title, title is not
	// identity enough to pick one.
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

// Playbooks returns the whole table, most recently touched first. It is a copy:
// callers sort and filter their own view.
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

// UpsertPlaybook writes one entry, deduplicated by title. It returns the stored
// row and whether the write changed anything (false means a confirmed or
// retired row already existed and was left alone).
//
// The two writers are not equal. An executor declaration is a live observation
// of the tactic and always wins: it overwrites content, promotes a candidate,
// revives a retired row and confirms the entry. A commander nomination may only
// create or refine a candidate; it can never rewrite a row an executor
// confirmed, because the commander never saw the bytes (D70). Text curation is a
// separate, explicit act (EditPlaybook).
//
// Every declared change to the asserted content bumps ContentVersion, and the
// receipt the declaration appends binds that version: a later rewrite makes the
// old receipt visibly stale on read instead of silently covering new text.
func (s *Store) UpsertPlaybook(p model.Playbook) (model.Playbook, bool, error) {
	row, receipt, err := s.UpsertPlaybookReceipt(p)
	return row, receipt.Written, err
}

// PlaybookWrite separates row creation from a write to an existing row.
// Both timestamps may be identical even when two commits are distinct.
type PlaybookWrite struct {
	Written bool
	Created bool
}

// UpsertPlaybookReceipt reports the branch taken under the store lock.
func (s *Store) UpsertPlaybookReceipt(p model.Playbook) (model.Playbook, PlaybookWrite, error) {
	p.Title = strings.TrimSpace(p.Title)
	p.When = strings.TrimSpace(p.When)
	p.Doc = strings.TrimSpace(p.Doc)
	p.Tags = cleanTags(p.Tags)
	p.RequiredTags = cleanRequirements(p.RequiredTags)
	if err := ValidatePattern(p.Pattern); err != nil {
		return model.Playbook{}, PlaybookWrite{}, err
	}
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
	// Status is the write-time declaration only: an executor's declaration is
	// recorded as confirmed because the writer used the tactic in this run. It is
	// not the answer to "may this be called confirmed" — that is
	// model.Playbook.Confirmed, re-derived on every read from the source facts.
	// The writer cannot decide it here: the source facts may still be waiting for
	// evidence, and the review runs later, so a source check at write time would
	// freeze every legitimate tactic as a candidate with no way to promote it.
	if p.Status == "" {
		if p.Origin == model.PlaybookFromExecutor {
			p.Status = model.PlaybookConfirmed
		} else {
			p.Status = model.PlaybookCandidate
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	idx := s.playbookIndexLocked(p)
	if idx < 0 {
		p.FromFactVersions, p.FromFactClaims = map[string]uint64{}, map[string]uint64{}
		p.Confirmations = nil
		// A new row starts its content history at 0; the confirmation receipt
		// below names that version and its digest.
		p.ContentVersion = 0
		s.stampPlaybookSourcesLocked(&p, p.FromFactIDs)
		if p.ID == "" {
			p.ID = s.uniqueIDLocked("pb")
		}
		p.CreatedAt, p.UpdatedAt = now, now
		if p.Status == model.PlaybookConfirmed {
			s.appendPlaybookConfirmationLocked(&p, now)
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
		// Same write-time declaration as the new-row branch above: the executor
		// that used the tactic wins and the row is recorded as confirmed. Whether
		// the sources support that label is decided on read by
		// model.Playbook.Confirmed.
		before := cur.ContentDigest()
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
		// A declaration that changed the asserted content is a new content
		// version, and the receipt appended below binds that version: the
		// executor used the new text in this run, so its sources are the new
		// basis. The old receipt stays in the history untouched.
		if cur.ContentDigest() != before {
			cur.ContentVersion++
		}
		cur.Status = model.PlaybookConfirmed
		cur.Origin = model.PlaybookFromExecutor
		cur.IntentID = p.IntentID
		cur.Tags = mergeTags(cur.Tags, p.Tags)
		cur.FromFactIDs = mergeIDs(cur.FromFactIDs, p.FromFactIDs)
		s.stampPlaybookSourcesLocked(cur, p.FromFactIDs)
		s.appendPlaybookConfirmationLocked(cur, now)
		cur.UpdatedAt = now
	case cur.Status == model.PlaybookCandidate:
		before := cur.ContentDigest()
		if p.Pattern != nil {
			cur.Pattern = p.Pattern
		}
		if p.RequiredTags != nil {
			cur.RequiredTags = append([]string(nil), p.RequiredTags...)
		}
		// The latest nomination wins: candidates are suggestions, not decisions.
		if p.When != "" {
			cur.When = p.When
		}
		if p.Doc != "" {
			cur.Doc = p.Doc
		}
		cur.Outcome = p.Outcome
		cur.Tags = mergeTags(cur.Tags, p.Tags)
		cur.FromFactIDs = mergeIDs(cur.FromFactIDs, p.FromFactIDs)
		if cur.ContentDigest() != before {
			cur.ContentVersion++
		}
		s.stampPlaybookSourcesLocked(cur, p.FromFactIDs)
		cur.UpdatedAt = now
	default:
		// A nomination does not rewrite a confirmed or retired entry. Changing
		// its text is an explicit curation edit (EditPlaybook), and restoring the
		// confirmed label is the executor re-declaring the tactic.
		return detachPlaybook(*cur), PlaybookWrite{}, nil
	}
	if err := s.flush("playbook"); err != nil {
		return model.Playbook{}, PlaybookWrite{}, err
	}
	return detachPlaybook(*cur), PlaybookWrite{Written: true}, nil
}

// stampPlaybookSourcesLocked records the provenance the write actually cited:
// the record revision (history) and the assertion claim version (the confirmation
// binding). Only the ids this write named are restamped; an older confirmation
// stays tied to the versions it accepted.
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

// appendPlaybookConfirmationLocked appends one explicit confirmation receipt.
// The receipt binds the source assertion versions and the content version/digest
// of the row it confirms, so a later substantive rewrite or source correction
// makes the old receipt visibly stale instead of silently re-used. Repeating the
// same confirmation (same run, sources, claim versions and content) does not add
// a duplicate row.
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

// RetirePlaybook drops an entry out of recall without deleting its text. A
// wrong tactic is still a lesson: keeping it retired is friendlier than making
// the same mistake again to relearn it. by and reason are recorded with the
// entry; a zero expected time skips the version check (the operator's console
// retires without reading a version first).
func (s *Store) RetirePlaybook(id string, expected time.Time, by, reason string) (model.Playbook, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.db.Playbooks {
		if s.db.Playbooks[i].ID != id {
			continue
		}
		if !expected.IsZero() && !s.db.Playbooks[i].UpdatedAt.Equal(expected) {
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

// DeletePlaybook is explicit operator curation. It never removes source facts
// or independently published world knowledge, and does not wake a model.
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
	out := make([]string, 0, len(in))
	for _, t := range in {
		t = strings.TrimSpace(t)
		if t == "" {
			continue
		}
		out = append(out, t)
		if len(out) >= 8 {
			break
		}
	}
	return out
}

func mergeTags(a, b []string) []string {
	seen := make(map[string]bool, len(a)+len(b))
	out := make([]string, 0, len(a)+len(b))
	for _, list := range [][]string{a, b} {
		for _, t := range list {
			t = strings.TrimSpace(t)
			if t == "" || seen[strings.ToLower(t)] {
				continue
			}
			seen[strings.ToLower(t)] = true
			out = append(out, t)
			if len(out) >= 8 {
				return out
			}
		}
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

// ---- point reads ----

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
	// Evidence is part of the record index (memory.go visitKinds), so a point
	// read is the same map lookup FactVersion uses. The old scan was O(n): with
	// 100k rows the last row took ~273µs while the first stayed ~35µs.
	if r, ok := s.records[recordKey("evidence", id)]; ok {
		if e, ok := r.value.(model.Evidence); ok {
			return detachEvidence(e), true
		}
	}
	// A store constructed without initRecords still serves reads: keep the
	// linear fallback rather than answering "not found" for a live row.
	for _, e := range s.db.Evidence {
		if e.ID == id {
			return detachEvidence(e), true
		}
	}
	return model.Evidence{}, false
}

// SearchFacts is the "depth by query" path: the board never carries the full
// text, so looking something up is an explicit act with an explicit limit.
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

// Snapshot returns a detached copy of the ledger. It must be a copy, not a
// slice of the live DB: writers mutate rows in place under the lock
// (UpdateFact, UpdateIntent, UpdateRun, RetirePlaybook), so handing the live
// slices to a caller that reads them without the lock is a data race and a
// torn read — and every caller here (board, prompt, report) does exactly that.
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

// ProjectSessionFacts caps a frozen read at the current visibility of each
// assertion. A row whose current claim is unchanged and still active keeps its
// text; withdrawn, missing or re-stated rows are redacted to placeholders.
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

// clone copies the top-level slices. Row values never share mutable state with
// the live DB: writers replace rows wholesale (a new Tags/EvidenceIDs slice, a
// new *time.Time), they do not edit the slices inside a row.
func (db DB) clone() DB {
	out := db
	out.Notebooks = append([]model.Notebook(nil), db.Notebooks...)
	for i := range out.Notebooks {
		out.Notebooks[i] = detachNotebook(out.Notebooks[i])
	}
	out.Routes = append([]model.RouteCheckpoint(nil), db.Routes...)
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
		// The snapshot is read by the board and the graph: they need the same
		// "the cited claim has moved" signal the goals API carries, and it is
		// computed on the copy so the stored stamp is never rewritten.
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

// Path is where the ledger file lives. The bundle layer needs it to carry the
// ledger inside the archive.
func (s *Store) Path() string { return s.path }

// Revision is a monotonic count of durable writes to this ledger. It is not
// persisted: a restart starts at zero and the first board after it therefore
// looks changed, which is exactly right — no round has seen the reloaded world.
// The board puts it in the decider digest (D79); everything else ignores it.
func (s *Store) Revision() uint64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.rev
}
