package retrieval

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

// HistoryEntry is one journal row plus the time bases a reader needs to compare
// it against other versions and against the view itself.
//
// The embedded store.Change keeps its meaning: At is when the ledger wrote this
// row, which is also the row-version time. The added fields separate the four
// times that used to be conflated:
//
//   - FirstCreatedAt: when the record first entered the ledger;
//   - DeclaredAt: when the tool call that declared this assertion version ran
//     (resolved from the run journal by the recorded invocation);
//   - EnteredAt: when this assertion version entered the ledger (a display-only
//     edit keeps the version's own entry time, not the edit time);
//   - the page's ReadAt: when this view was read.
//
// A missing time is left absent with a reason in Unknown; the reader must not
// substitute another time for it.
type HistoryEntry struct {
	store.Change
	FirstCreatedAt *time.Time `json:"first_created_at,omitempty"`
	DeclaredAt     *time.Time `json:"declared_at,omitempty"`
	EnteredAt      *time.Time `json:"entered_at,omitempty"`
	// EffectiveAt is the effective time the document declared for this
	// assertion version. It is separate from the observation and ledger clocks;
	// nil means the document did not provide one.
	EffectiveAt *time.Time `json:"effective_at,omitempty"`
	// Unknown names which time is unknown and why, in a stable order.
	Unknown []string `json:"unknown,omitempty"`
}

type HistoryPage struct {
	History []HistoryEntry `json:"history"`
	// ReadAt is when this page was built: the view time, not an observation or
	// entry time.
	ReadAt time.Time `json:"read_at"`
	PageInfo
}

func History(s *store.Store, kind, id, token string, limit int) (HistoryPage, error) {
	key := queryKey([]string{"history", kind, id})
	c := cursor{Version: s.Watermark(), Query: key}
	if token != "" {
		var err error
		c, err = decode(token, key)
		if err != nil {
			return HistoryPage{}, err
		}
		live := s.Watermark()
		if c.Version.Epoch != live.Epoch || c.Version.Seq > live.Seq {
			return HistoryPage{}, fmt.Errorf("cursor_expired")
		}
	}
	rows := []store.Change{}
	for _, v := range s.History(kind, id) {
		if v.Seq <= c.Version.Seq || v.Operation == "baseline" {
			rows = append(rows, v)
		}
	}
	readAt := time.Now()
	out := HistoryPage{History: []HistoryEntry{}, ReadAt: readAt, PageInfo: PageInfo{Total: len(rows), Version: c.Version}}
	if c.Offset > len(rows) {
		return out, fmt.Errorf("invalid_cursor")
	}
	end := c.Offset + pageLimit(limit)
	if end > len(rows) {
		end = len(rows)
	}
	basis := newHistoryBasis(s, kind, id, rows)
	page := rows[c.Offset:end]
	out.History = make([]HistoryEntry, 0, len(page))
	for _, row := range page {
		out.History = append(out.History, basis.entry(row))
	}
	out.HasMore = end < len(rows)
	if out.HasMore {
		c.Offset = end
		out.NextCursor = encode(c)
	}
	return out, nil
}

// historyBasis is the per-page context shared by every row: the object's first
// creation time, its assertion versions, and a cache for journal lookups.
type historyBasis struct {
	store        *store.Store
	kind         string
	firstCreated *time.Time
	createdGap   string
	claims       map[uint64]store.ClaimEntry
	callTimes    map[string]callTime
}

// newHistoryBasis computes the shared time basis. Only facts have assertion
// versions and declaration calls; other record kinds still get the first
// creation time and the per-row entry time.
func newHistoryBasis(s *store.Store, kind, id string, rows []store.Change) historyBasis {
	b := historyBasis{store: s, kind: kind, claims: map[uint64]store.ClaimEntry{}, callTimes: map[string]callTime{}}
	if kind != "fact" {
		b.firstCreated, b.createdGap = firstCreatedFromJournal(rows)
		return b
	}
	fact, factOK := s.FactByID(id)
	if factOK && !fact.CreatedAt.IsZero() {
		at := fact.CreatedAt
		b.firstCreated = &at
	} else {
		b.firstCreated, b.createdGap = firstCreatedFromJournal(rows)
	}
	entries, _ := s.FactClaimEntries(id)
	for _, e := range entries {
		b.claims[e.Version] = e
	}
	return b
}

// firstCreatedFromJournal derives the first creation time from the journal when
// the live row cannot supply it. A baseline-only history has no creation time:
// the baseline was written when the journal was created, which is not when the
// record entered the ledger.
func firstCreatedFromJournal(rows []store.Change) (*time.Time, string) {
	sawBaseline := false
	for _, c := range rows {
		switch c.Operation {
		case "baseline":
			sawBaseline = true
		case "create":
			at := c.At
			return &at, ""
		}
	}
	if sawBaseline {
		return nil, "只有历史基线，首次创建时刻未知（基线是建立日志时写的，不是创建时刻）"
	}
	return nil, "历史中没有创建记录，首次创建时刻未知"
}

// historyRow is the recorded content of one journal row, decoded only for the
// fields the time basis needs. A row that does not decode keeps its ledger time
// and reports the unknown time instead of guessing.
type historyRow struct {
	ClaimVersion uint64                       `json:"claim_version"`
	ClaimHash    string                       `json:"claim_hash"`
	Invocation   *model.DeclarationInvocation `json:"invocation"`
	EffectiveAt  *time.Time                   `json:"effective_at,omitempty"`
}

func decodeHistoryRow(c store.Change) (historyRow, bool) {
	if len(c.Value) == 0 {
		return historyRow{}, false
	}
	var row historyRow
	if err := json.Unmarshal(c.Value, &row); err != nil {
		return historyRow{}, false
	}
	return row, true
}

// entry annotates one journal row with its creation/declaration/entry times.
func (b historyBasis) entry(c store.Change) HistoryEntry {
	out := HistoryEntry{Change: c}
	if b.firstCreated != nil {
		at := *b.firstCreated
		out.FirstCreatedAt = &at
	} else if b.createdGap != "" {
		out.Unknown = append(out.Unknown, b.createdGap)
	}

	if b.kind != "fact" {
		if c.Operation == "baseline" {
			out.Unknown = append(out.Unknown, "只有历史基线，本行入账时刻未知")
			return out
		}
		at := c.At
		out.EnteredAt = &at
		return out
	}

	row, decoded := decodeHistoryRow(c)
	if decoded && row.EffectiveAt != nil {
		at := *row.EffectiveAt
		out.EffectiveAt = &at
	}
	if c.Operation == "baseline" {
		out.Unknown = append(out.Unknown, "只有历史基线，断言版本的入账时刻未知")
		out.Unknown = append(out.Unknown, "缺少声明调用引用，声明调用时刻未知")
		return out
	}
	// The assertion version's entry time, not this row's write time: a title
	// edit is a journal row but not a new assertion version.
	entry, hasClaim := b.claims[row.ClaimVersion]
	if decoded && hasClaim && entry.EnteredKnown {
		at := entry.EnteredAt
		out.EnteredAt = &at
	} else if decoded && hasClaim && entry.Baseline {
		out.Unknown = append(out.Unknown, fmt.Sprintf("断言 v%d 只有历史基线，入账时刻未知", row.ClaimVersion))
	} else {
		at := c.At
		out.EnteredAt = &at
	}
	if !decoded {
		out.Unknown = append(out.Unknown, "无法解析该行内容，声明调用时刻未知")
		return out
	}
	invocation := row.Invocation
	if invocation == nil && hasClaim {
		invocation = entry.Invocation
	}
	if invocation == nil {
		out.Unknown = append(out.Unknown, "缺少声明调用引用，声明调用时刻未知")
		return out
	}
	if at, ok := b.callTime(invocation); ok {
		value := at
		out.DeclaredAt = &value
	} else {
		out.Unknown = append(out.Unknown, fmt.Sprintf(
			"运行日志中找不到声明调用（run=%s turn=%s call=%s），调用时刻未知",
			clipHistory(invocation.RunID), clipHistory(invocation.TurnID), clipHistory(invocation.CallID)))
	}
	return out
}

type callTime struct {
	at time.Time
	ok bool
}

// callTime resolves the tool call's own journal timestamp. It reads the run
// journal the same way the console does (the ledger row alone records the call
// identity, not its time) and treats an unreadable/absent journal as unknown.
func (b historyBasis) callTime(inv *model.DeclarationInvocation) (time.Time, bool) {
	if b.store == nil || inv == nil || inv.RunID == "" || inv.CallID == "" {
		return time.Time{}, false
	}
	key := inv.RunID + "\x00" + inv.SessionID + "\x00" + inv.TurnID + "\x00" + inv.CallID
	if cached, ok := b.callTimes[key]; ok {
		return cached.at, cached.ok
	}
	at, ok := readDeclarationCallTime(b.store, inv)
	b.callTimes[key] = callTime{at: at, ok: ok}
	return at, ok
}

// readDeclarationCallTime finds the journal line of the exact tool call. Run ids
// come from the ledger but are still validated before they are joined into a
// path: a malformed historical id must not escape the runs directory.
func readDeclarationCallTime(s *store.Store, inv *model.DeclarationInvocation) (time.Time, bool) {
	if strings.ContainsAny(inv.RunID, `/\`) || strings.Contains(inv.RunID, "..") {
		return time.Time{}, false
	}
	ledger := s.Path()
	if strings.TrimSpace(ledger) == "" {
		return time.Time{}, false
	}
	path := filepath.Join(filepath.Dir(ledger), "runs", inv.RunID+".jsonl")
	f, err := os.Open(path)
	if err != nil {
		return time.Time{}, false
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	for scanner.Scan() {
		line := scanner.Bytes()
		var ev struct {
			Kind      string    `json:"kind"`
			SessionID string    `json:"session_id"`
			TurnID    string    `json:"turn_id"`
			CallID    string    `json:"call_id"`
			At        time.Time `json:"at"`
		}
		if json.Unmarshal(line, &ev) != nil {
			continue
		}
		// executor.KindToolCall is "tool_call"; the constant lives in
		// internal/executor, which this read path does not otherwise depend on.
		if ev.Kind != "tool_call" || ev.CallID != inv.CallID {
			continue
		}
		if inv.SessionID != "" && ev.SessionID != inv.SessionID {
			continue
		}
		if inv.TurnID != "" && ev.TurnID != inv.TurnID {
			continue
		}
		if ev.At.IsZero() {
			return time.Time{}, false
		}
		return ev.At, true
	}
	return time.Time{}, false
}

// clipHistory bounds a recorded identity in a reason string.
func clipHistory(s string) string {
	const max = 60
	if len(s) <= max {
		return s
	}
	return s[:max] + "…"
}
