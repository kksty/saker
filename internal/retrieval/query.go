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
	Session   bool   `json:"session,omitempty"`
	Mode      string `json:"mode,omitempty"`
	Q         string `json:"q,omitempty"`
	Kind      string `json:"kind,omitempty"`
	Intent    string `json:"intent,omitempty"`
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
type FactPage struct {
	Search  *SearchStatus          `json:"search,omitempty"`
	Matches map[string]SearchMatch `json:"matches,omitempty"`
	Facts   []model.Fact           `json:"facts"`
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

func Facts(s *store.Store, q FactQuery) (FactPage, error) {
	if q.Sort != "" && q.Sort != "severity" {
		return FactPage{}, fmt.Errorf("unknown sort: %s", q.Sort)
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
		f := &facts[i]
		if q.Kind != "" && f.Kind != q.Kind || q.Intent != "" && original[i].IntentID != q.Intent || q.Status != "" && f.Status != q.Status {
			continue
		}
		if q.Tag != "" {
			ok := false
			for _, t := range f.Tags {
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
			score, ok = textScore(terms, f.ID+" "+f.Title, f.Summary, f.Doc)
		}
		if ok {
			rows = append(rows, ranked{i, score})
		}
	}
	sort.Slice(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if q.Sort == "severity" {
			if ra, rb := model.SeverityRank(facts[a.index].Severity), model.SeverityRank(facts[b.index].Severity); ra != rb {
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
	out := FactPage{Facts: []model.Fact{}, PageInfo: PageInfo{Total: len(rows), Version: c.Version}}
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
	Queue  string `json:"queue,omitempty"`
	Cursor string `json:"-"`
	Limit  int    `json:"-"`
}
type IntentPage struct {
	Intents        []model.Intent `json:"intents"`
	PreviousCursor string         `json:"previous_cursor,omitempty"`
	PageInfo
}

func Intents(s *store.Store, q IntentQuery) (IntentPage, error) {
	page, _, err := intentPage(s, q, false)
	return page, err
}

// UpdatedIntents provides the ledger summary's order and the matching
// snapshot for resolving its counts and references.
func UpdatedIntents(s *store.Store, q IntentQuery) (IntentPage, store.DB, error) {
	return intentPage(s, q, true)
}

func intentPage(s *store.Store, q IntentQuery, updatedFirst bool) (IntentPage, store.DB, error) {
	switch q.Queue {
	case "", "claimable", "claimed":
	default:
		return IntentPage{}, store.DB{}, fmt.Errorf("invalid intent queue")
	}
	kind := "intents"
	if updatedFirst {
		kind = "updated_intents"
	}
	key := queryKey(struct {
		Type  string
		Query IntentQuery
	}{kind, q})
	db, c, e := read(s, q.Cursor, key)
	if e != nil {
		return IntentPage{}, store.DB{}, e
	}
	rows := []model.Intent{}
	for _, in := range db.Intents {
		if q.Queue == "claimable" && !store.ClaimableWork(in) {
			continue
		}
		if q.Queue == "claimed" && !store.HasParticipantClaim(in) {
			continue
		}
		if q.Status == "" || in.Status == q.Status {
			rows = append(rows, in)
		}
	}
	sort.Slice(rows, func(i, j int) bool {
		if updatedFirst {
			return newerIntentFirst(rows[i], rows[j])
		}
		if !rows[i].CreatedAt.Equal(rows[j].CreatedAt) {
			return rows[i].CreatedAt.Before(rows[j].CreatedAt)
		}
		return rows[i].ID < rows[j].ID
	})
	out := IntentPage{Intents: []model.Intent{}, PageInfo: PageInfo{Total: len(rows), Version: c.Version}}
	if c.Offset > len(rows) {
		return out, store.DB{}, fmt.Errorf("invalid_cursor")
	}
	limit := pageLimit(q.Limit)
	end := c.Offset + limit
	if end > len(rows) {
		end = len(rows)
	}
	out.Intents = rows[c.Offset:end]
	if updatedFirst && c.Offset > 0 {
		previous := c
		previous.Offset = max(0, c.Offset-limit)
		out.PreviousCursor = encode(previous)
	}
	out.HasMore = end < len(rows)
	if out.HasMore {
		c.Offset = end
		out.NextCursor = encode(c)
	}
	return out, db, nil
}

func newerIntentFirst(a, b model.Intent) bool {
	if !a.UpdatedAt.Equal(b.UpdatedAt) {
		return a.UpdatedAt.After(b.UpdatedAt)
	}
	return a.ID < b.ID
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
