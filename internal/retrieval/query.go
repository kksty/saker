// Package retrieval owns the shared read contract for commander, workers and
// console. It retrieves recorded state; it does not choose an attack strategy.
package retrieval

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

type cursor struct {
	Edge     int               `json:"edge,omitempty"`
	Boundary int               `json:"boundary,omitempty"`
	Semantic uint64            `json:"semantic,omitempty"`
	Version  store.ReadVersion `json:"version"`
	Query    string            `json:"query"`
	Offset   int               `json:"offset"`
	After    uint64            `json:"after,omitempty"`
}

func encode(c cursor) string { b, _ := json.Marshal(c); return base64.RawURLEncoding.EncodeToString(b) }
func decode(token, key string) (cursor, error) {
	var c cursor
	b, e := base64.RawURLEncoding.DecodeString(token)
	if e != nil {
		return c, fmt.Errorf("invalid_cursor")
	}
	if e = json.Unmarshal(b, &c); e != nil || c.Query != key || c.Offset < 0 {
		return c, fmt.Errorf("invalid_cursor: query changed")
	}
	return c, nil
}
func queryKey(v any) string { b, _ := json.Marshal(v); return fmt.Sprintf("%x", sha256.Sum256(b)) }
func pageLimit(n int) int {
	if n <= 0 {
		return 50
	}
	if n > 500 {
		return 500
	}
	return n
}

type PageInfo struct {
	NextCursor string            `json:"next_cursor,omitempty"`
	HasMore    bool              `json:"has_more"`
	Total      int               `json:"total"`
	Version    store.ReadVersion `json:"snapshot_version"`
}

type FactQuery struct {
	Session bool   `json:"session,omitempty"`
	Mode    string `json:"mode,omitempty"`
	Q       string `json:"q,omitempty"`
	Kind    string `json:"kind,omitempty"`
	Intent  string `json:"intent,omitempty"`
	// Status selects by the only state a fact records: active (not withdrawn)
	// or withdrawn. Empty means every row. An unknown value is a request error,
	// never an empty page.
	Status    string `json:"status,omitempty"`
	Tag       string `json:"tag,omitempty"`
	Cursor    string `json:"-"`
	Limit     int    `json:"-"`
	Ascending bool   `json:"ascending,omitempty"`
	// Sort reorders the matched rows before paging. Only "severity" is
	// accepted; empty keeps the existing relevance/time order. The rank is the
	// server's (model.SeverityRank), so the console never defines its own
	// weights. The cursor carries the query, so pages cannot mix orders.
	Sort string `json:"sort,omitempty"`
}

// AppliedQuery echoes the filters and ordering a fact read actually applied.
// It is returned with the page so a reader never has to remember which of the
// query parameters were accepted or silently lost. For lexical reads Order is
// oldest/newest (the time tie-break); semantic and hybrid reads reject sort and
// order and report their ranking mode instead.
type AppliedQuery struct {
	Q      string `json:"q"`
	Kind   string `json:"kind"`
	Intent string `json:"intent"`
	Status string `json:"status"`
	Tag    string `json:"tag"`
	Mode   string `json:"mode"`
	Sort   string `json:"sort"`
	Order  string `json:"order"`
}

// echo renders the effective read shape for the given mode. mode is passed in
// by the caller because the zero FactQuery.Mode is the lexical read, while a
// direct SemanticFacts call with an empty Mode still runs semantic ranking.
func (q FactQuery) echo(mode string) *AppliedQuery {
	order := "newest"
	sort := q.Sort
	switch mode {
	case "semantic":
		order = "semantic_rank"
		sort = ""
	case "hybrid":
		order = "hybrid_rank"
		sort = ""
	default:
		mode = "lexical"
		if q.Ascending {
			order = "oldest"
		}
	}
	return &AppliedQuery{
		Q: q.Q, Kind: q.Kind, Intent: q.Intent, Status: q.Status, Tag: q.Tag,
		Mode: mode, Sort: sort, Order: order,
	}
}

type FactPage struct {
	Search  *SearchStatus          `json:"search,omitempty"`
	Matches map[string]SearchMatch `json:"matches,omitempty"`
	Facts   []model.Fact           `json:"facts"`
	// DeclaredEvidence carries a fact's read-side evidence summary when it
	// retains a resolvable-file declaration path set without confirmed complete
	// preservation. Only the context survey fills it: there the facts' raw
	// pending_evidence field is cleared so the retained set is never presented
	// as a list of unregistered paths. Each entry's declared_evidence is the
	// size of that retained set (not a pending count), and evidence is the
	// registered count. It does not cover citations without a registered
	// original (missing files, URLs, artifacts): those stay on each fact row as
	// refs.
	DeclaredEvidence map[string]model.EvidenceReadout `json:"declared_evidence,omitempty"`
	// Query is the effective filter/ordering echo for this page. It is set for
	// every read built by Facts/SemanticFacts; working-context survey pages get
	// the same echo so a reader can see that no user query narrowed them.
	Query *AppliedQuery `json:"query,omitempty"`
	PageInfo
}

func read(s *store.Store, token, key string) (store.DB, cursor, error) {
	if token == "" {
		db, v := s.ReadView()
		return db, cursor{Version: v, Query: key}, nil
	}
	c, e := decode(token, key)
	if e != nil {
		return store.DB{}, c, e
	}
	db, e := s.ReadAt(c.Version)
	return db, c, e
}

// Terms are ANDed, with title/summary weighting; independent terms no longer
// require one contiguous substring. Exact IDs and explicit tags remain usable.
func TextScore(q, title, summary, doc string) (int, bool) {
	return textScore(strings.Fields(strings.ToLower(q)), title, summary, doc)
}

func textScore(terms []string, title, summary, doc string) (int, bool) {
	if len(terms) == 0 {
		return 0, true
	}
	title, summary, doc = strings.ToLower(title), strings.ToLower(summary), strings.ToLower(doc)
	score := 0
	for _, term := range terms {
		switch {
		case strings.Contains(title, term):
			score += 8
		case strings.Contains(summary, term):
			score += 3
		case strings.Contains(doc, term):
			score++
		default:
			return 0, false
		}
	}
	return score, true
}

// Fact status selectors accepted by ?status=. A fact carries exactly one
// recorded state beyond its claim — withdrawn — so the filter has two values.
const (
	FactStatusActive    = "active"
	FactStatusWithdrawn = "withdrawn"
)

// factStatusFilter maps the ?status= selector to a predicate. nil means "no
// filter". An unknown selector is an error: a typo must not read as "the
// ledger holds no such facts".
func factStatusFilter(status string) (func(model.Fact) bool, error) {
	switch status {
	case "":
		return nil, nil
	case FactStatusActive:
		return func(f model.Fact) bool { return !f.Withdrawn() }, nil
	case FactStatusWithdrawn:
		return func(f model.Fact) bool { return f.Withdrawn() }, nil
	default:
		return nil, fmt.Errorf("unknown status: %s", status)
	}
}

func Facts(s *store.Store, q FactQuery) (FactPage, error) {
	if q.Sort != "" && q.Sort != "severity" {
		return FactPage{}, fmt.Errorf("unknown sort: %s", q.Sort)
	}
	matchStatus, err := factStatusFilter(q.Status)
	if err != nil {
		return FactPage{}, err
	}
	key := queryKey(struct {
		Type  string
		Query FactQuery
	}{"facts", q})
	c := cursor{Query: key}
	var version *store.ReadVersion
	if q.Cursor != "" {
		var err error
		c, err = decode(q.Cursor, key)
		if err != nil {
			return FactPage{}, err
		}
		version = &c.Version
	}
	query := q.Q
	if q.Session {
		query = ""
	}
	original, snapshot, err := s.ReadFacts(version, query)
	if err != nil {
		return FactPage{}, err
	}
	c.Version = snapshot
	facts := original
	if q.Session {
		facts = append([]model.Fact(nil), original...)
		s.ProjectSessionFacts(facts)
	}
	type ranked struct {
		index int
		score int
	}
	rows := []ranked{}
	terms := strings.Fields(strings.ToLower(q.Q))
	for i := range facts {
		// Match and score the frozen snapshot row, not the session projection:
		// masking clears a row's text and tags, and filtering the masked copy
		// would shrink the match set mid-pagination and drop withheld hits from
		// total. The returned row still follows current visibility through facts.
		o := &original[i]
		if q.Kind != "" && o.Kind != q.Kind || q.Intent != "" && o.IntentID != q.Intent {
			continue
		}
		// Status is part of the snapshot query too. Filtering it against the
		// current projection after a cursor was taken would shrink the matched
		// set mid-pagination and skip rows whose state changed; the returned
		// row still carries current visibility through facts.
		if matchStatus != nil && !matchStatus(*o) {
			continue
		}
		if q.Tag != "" {
			ok := false
			for _, t := range o.Tags {
				if strings.EqualFold(t, q.Tag) {
					ok = true
				}
			}
			if !ok {
				continue
			}
		}
		score, ok := 0, true
		if len(terms) > 0 {
			score, ok = textScore(terms, o.ID+" "+o.Title, o.Summary, o.Doc)
		}
		if ok {
			rows = append(rows, ranked{i, score})
		}
	}
	sort.Slice(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if q.Sort == "severity" {
			// Severity is a sort key too: read it from the frozen row so a
			// masked row keeps its rank position instead of sliding to the end.
			if ra, rb := model.SeverityRank(original[a.index].Severity), model.SeverityRank(original[b.index].Severity); ra != rb {
				return ra > rb
			}
		}
		if a.score != b.score {
			return a.score > b.score
		}
		at, bt := original[a.index].CreatedAt, original[b.index].CreatedAt
		if !at.Equal(bt) {
			if q.Ascending {
				return at.Before(bt)
			}
			return at.After(bt)
		}
		return facts[a.index].ID < facts[b.index].ID
	})
	out := FactPage{Facts: []model.Fact{}, Query: q.echo("lexical"), PageInfo: PageInfo{Total: len(rows), Version: c.Version}}
	if c.Offset > len(rows) {
		return out, fmt.Errorf("invalid_cursor: offset outside snapshot")
	}
	end := c.Offset + pageLimit(q.Limit)
	if end > len(rows) {
		end = len(rows)
	}
	for _, r := range rows[c.Offset:end] {
		out.Facts = append(out.Facts, facts[r.index])
	}
	out.HasMore = end < len(rows)
	if out.HasMore {
		c.Offset = end
		out.NextCursor = encode(c)
	}
	return out, nil
}

type IntentQuery struct {
	Status string `json:"status,omitempty"`
	Cursor string `json:"-"`
	Limit  int    `json:"-"`
}
type IntentPage struct {
	Intents []model.Intent `json:"intents"`
	PageInfo
}

func Intents(s *store.Store, q IntentQuery) (IntentPage, error) {
	key := queryKey(struct {
		Type  string
		Query IntentQuery
	}{"intents", q})
	db, c, e := read(s, q.Cursor, key)
	if e != nil {
		return IntentPage{}, e
	}
	rows := []model.Intent{}
	for _, in := range db.Intents {
		if q.Status == "" || in.Status == q.Status {
			rows = append(rows, in)
		}
	}
	sort.Slice(rows, func(i, j int) bool {
		if !rows[i].CreatedAt.Equal(rows[j].CreatedAt) {
			return rows[i].CreatedAt.Before(rows[j].CreatedAt)
		}
		return rows[i].ID < rows[j].ID
	})
	out := IntentPage{Intents: []model.Intent{}, PageInfo: PageInfo{Total: len(rows), Version: c.Version}}
	if c.Offset > len(rows) {
		return out, fmt.Errorf("invalid_cursor")
	}
	end := c.Offset + pageLimit(q.Limit)
	if end > len(rows) {
		end = len(rows)
	}
	out.Intents = rows[c.Offset:end]
	out.HasMore = end < len(rows)
	if out.HasMore {
		c.Offset = end
		out.NextCursor = encode(c)
	}
	return out, nil
}

type ChangePage struct {
	Changes       []store.Change    `json:"changes"`
	NextCursor    string            `json:"next_cursor"`
	HasMore       bool              `json:"has_more"`
	HighWatermark store.ReadVersion `json:"high_watermark"`
	Pending       int               `json:"pending"`
}

func Changes(s *store.Store, token string, limit int, since uint64) (ChangePage, error) {
	live := s.Watermark()
	c := cursor{Version: live, Query: "changes"}
	switch {
	case token != "":
		var e error
		c, e = decode(token, "changes")
		if e != nil {
			return ChangePage{}, e
		}
		if c.Version.Epoch != live.Epoch || c.Version.Seq > live.Seq {
			return ChangePage{}, fmt.Errorf("cursor_expired")
		}
		if c.After >= c.Version.Seq {
			c.Version = live
		}
	case since > 0:
		// A content-only probe from a snapshot the caller already holds. Only
		// ledger *content* rows live in the versions table: run/message
		// bookkeeping advances the durable seq without a versions row, so using
		// the raw watermark for "the graph changed" would report changes that
		// never touched a node. A snapshot from another epoch or from ahead of
		// this ledger has no usable seq; report the current window instead of
		// inventing an empty one, and let the caller reload on the epoch change.
		if since <= live.Seq {
			c.After = since
		}
	}
	rows, pending, err := s.ChangeWindow(c.Version, c.After, pageLimit(limit))
	if err != nil {
		return ChangePage{}, err
	}
	out := ChangePage{Changes: rows, Pending: pending, HighWatermark: c.Version}
	out.HasMore = out.Pending > len(out.Changes)
	if out.HasMore {
		c.After = out.Changes[len(out.Changes)-1].Seq
	} else {
		c.After = c.Version.Seq
	}
	out.NextCursor = encode(c)
	return out, nil
}
