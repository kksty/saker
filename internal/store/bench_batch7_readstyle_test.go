package store

// Batch 7 comparison sample: one synthetic project document, three fixed read
// styles (complete history / on-demand lookup / current view plus change hint).
//
// Observations about document A's owner arrive out of order. An independent
// change-log observation (D4) and a later correction of the third owner row
// from document A to document B let each read style show its version history.
// Names, addresses and clocks are synthetic and fixed.
//
// The test is a measurement record, not a performance gate, and it does not
// change any production read path. Run it explicitly:
//
//	$env:SAKER_BATCH7='1'; go test ./internal/store -run TestBatch7ReadStyleComparison -v
//	go test ./internal/store -run '^$' -bench BenchmarkBatch7ReadStyles
//
// SAKER_BATCH7_SCALE overrides the number of background documents (default
// batch7DefaultBackground) to show how each style costs change with project
// size. Every style is implemented as a fixed data-gathering recipe; the same
// fixed judgement rules are then applied to whatever the recipe gathered, so a
// difference in the score is a difference in material, not in reasoning.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
)

const (
	batch7EnableEnv = "SAKER_BATCH7"
	batch7ScaleEnv  = "SAKER_BATCH7_SCALE"

	batch7DefaultBackground = 500
)

func batch7Enabled() bool {
	return strings.TrimSpace(os.Getenv(batch7EnableEnv)) == "1"
}

func batch7BackgroundDocs() int {
	if raw := strings.TrimSpace(os.Getenv(batch7ScaleEnv)); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= 0 {
			return n
		}
	}
	return batch7DefaultBackground
}

// batch7Clock returns a fixed synthetic clock. UTC is used so the sample does
// not depend on the machine's time zone.
func batch7Clock(hour, minute int) time.Time {
	return time.Date(2026, 12, 12, hour, minute, 0, 0, time.UTC)
}

// batch7Scenario is the fixed synthetic ledger the three styles read.
type batch7Scenario struct {
	store    *Store
	intentID string
	baseline ReadVersion
	facts    map[string]model.Fact     // role -> current (post-correction) row
	evidence map[string]model.Evidence // role -> row
}

func (sc *batch7Scenario) close() {
	if sc != nil && sc.store != nil {
		_ = sc.store.Close()
	}
}

// seedBatch7Scenario builds the fixed sample. Background documents are inserted
// directly under the lock in one flush (same pattern as the scale measurement):
// they exist to make the ledger size realistic, not to be written one durable
// commit at a time. The focal document rows go through the public write API so
// their version history and change journal are the production paths.
func seedBatch7Scenario(tb testing.TB) *batch7Scenario {
	tb.Helper()
	s, err := OpenSQLitePooled(filepath.Join(tb.TempDir(), "ledger.sqlite"))
	if err != nil {
		tb.Fatalf("open ledger: %v", err)
	}
	sc := &batch7Scenario{store: s, facts: map[string]model.Fact{}, evidence: map[string]model.Evidence{}}
	tb.Cleanup(sc.close)

	background := batch7BackgroundDocs()
	if background > 0 {
		base := batch7Clock(8, 0)
		s.mu.Lock()
		s.db.Intents = append(s.db.Intents, model.Intent{ID: "in_bg", Title: "背景文档核对", CreatedAt: base})
		for i := 0; i < background; i++ {
			factID := fmt.Sprintf("f_bg_%05d", i)
			evidenceID := fmt.Sprintf("e_bg_%05d", i)
			s.db.Facts = append(s.db.Facts, model.Fact{
				ID: factID, IntentID: "in_bg", Kind: "host", ClaimVersion: 1, ClaimHash: "bg",
				Title:     fmt.Sprintf("背景文档-%04d 负责人", i),
				Summary:   fmt.Sprintf("背景文档-%04d 负责人为某甲", i),
				Doc:       strings.Repeat("背景观察记录，", 4),
				CreatedAt: base,
			})
			s.db.Evidence = append(s.db.Evidence, model.Evidence{
				ID: evidenceID, IntentID: "in_bg", Name: fmt.Sprintf("背景文档-%04d-导出表", i),
				URI: fmt.Sprintf("synthetic/background-%04d.txt", i), Size: 32, CreatedAt: base,
			})
		}
		err = s.flushNoRev("intent", "fact", "evidence")
		s.mu.Unlock()
		if err != nil {
			tb.Fatalf("seed background rows: %v", err)
		}
	}

	in, err := s.CreateIntent(model.Intent{Title: "文档甲负责人核对"})
	if err != nil {
		tb.Fatalf("create focal intent: %v", err)
	}
	sc.intentID = in.ID

	addEvidence := func(role, name string, at time.Time) model.Evidence {
		tb.Helper()
		e, err := s.AddEvidence(model.Evidence{
			IntentID: in.ID, Name: name, URI: "synthetic/" + role + ".txt",
			Mime: "text/plain", Size: 64, CreatedAt: at,
		})
		if err != nil {
			tb.Fatalf("add evidence %s: %v", role, err)
		}
		sc.evidence[role] = e
		return e
	}
	d1 := addEvidence("d1", "文档甲-导出表-v1", batch7Clock(9, 0))
	d2 := addEvidence("d2", "文档甲-修订页-v2", batch7Clock(10, 0))
	d3 := addEvidence("d3", "文档甲-另一来源表-无版本", batch7Clock(10, 0))
	d4 := addEvidence("d4", "文档甲-变更记录", batch7Clock(10, 20))

	addFact := func(role string, f model.Fact, observed time.Time, entered time.Time) model.Fact {
		tb.Helper()
		f.IntentID = in.ID
		f.ClaimVersion = 0
		f.ObservedAt = ptrTime(observed)
		f.CreatedAt = entered
		saved, err := s.AddFact(f)
		if err != nil {
			tb.Fatalf("add fact %s: %v", role, err)
		}
		sc.facts[role] = saved
		return saved
	}
	// Entry order (F2, F4, F1, F3) is deliberately not observation order.
	addFact("f2", model.Fact{
		Kind: "host", Title: "文档甲负责人：李四", Summary: "文档甲负责人为李四",
		EvidenceIDs: []string{d2.ID},
	}, batch7Clock(10, 0), batch7Clock(10, 1))
	addFact("f4", model.Fact{
		Kind: "note", Title: "文档甲变更记录（交接）", Summary: "09:30 发生一次交接",
		EvidenceIDs: []string{d4.ID},
	}, batch7Clock(10, 20), batch7Clock(10, 12))
	addFact("f1", model.Fact{
		Kind: "host", Title: "文档甲负责人：张三", Summary: "文档甲负责人为张三",
		EvidenceIDs: []string{d1.ID},
	}, batch7Clock(9, 0), batch7Clock(10, 20))
	f3 := addFact("f3", model.Fact{
		Kind: "host", Title: "文档甲负责人：王五", Summary: "文档甲负责人为王五",
		EvidenceIDs: []string{d3.ID},
	}, batch7Clock(10, 0), batch7Clock(10, 25))

	// The reader's baseline: after all three owner rows exist (10:26) and before
	// the correction.
	sc.baseline = s.Watermark()

	// 10:40 correction: the third table turned out to belong to document B.
	corrected, err := s.UpdateFact(f3.ID, func(f *model.Fact) {
		f.Title = "文档乙负责人：王五"
		f.Summary = "文档乙负责人为王五"
		f.Doc = "核对后确认：D3 是文档乙的负责表，不属于文档甲"
	})
	if err != nil {
		tb.Fatalf("correct f3: %v", err)
	}
	sc.facts["f3"] = corrected
	return sc
}

// batch7Gathered is the material one read style put in front of the reader.
type batch7Gathered struct {
	style     string
	facts     []model.Fact
	histories map[string][]Change
	evidence  map[string]model.Evidence
	changes   []Change

	bytes           int
	rows            int
	evidenceLookups int
	historyLookups  int
	searchCalls     int
	duration        time.Duration
}

func (g *batch7Gathered) addBytes(n int) { g.bytes += n }

func batch7JSONBytes(v any) int {
	raw, err := json.Marshal(v)
	if err != nil {
		return 0
	}
	return len(raw)
}

func batch7AddFacts(g *batch7Gathered, facts []model.Fact) {
	for _, f := range facts {
		if _, seen := batch7FactIndex(g.facts, f.ID); seen {
			continue
		}
		g.facts = append(g.facts, f)
		g.rows++
		g.addBytes(batch7JSONBytes(f))
	}
}

func batch7FactIndex(facts []model.Fact, id string) (int, bool) {
	for i := range facts {
		if facts[i].ID == id {
			return i, true
		}
	}
	return -1, false
}

func batch7AddEvidence(g *batch7Gathered, e model.Evidence) {
	if _, ok := g.evidence[e.ID]; ok {
		return
	}
	if g.evidence == nil {
		g.evidence = map[string]model.Evidence{}
	}
	g.evidence[e.ID] = e
	g.rows++
	g.addBytes(batch7JSONBytes(e))
}

// batch7GatherFullHistory is style A: copy the whole current ledger and then
// walk the journal for every fact, so the reader holds every version of every
// row plus every original.
func batch7GatherFullHistory(s *Store) batch7Gathered {
	g := batch7Gathered{style: "full-history", histories: map[string][]Change{}}
	start := time.Now()
	snapshot := s.Snapshot()
	for _, e := range snapshot.Evidence {
		batch7AddEvidence(&g, e)
		g.evidenceLookups++
	}
	for _, f := range snapshot.Facts {
		g.facts = append(g.facts, f)
		g.rows++
		g.addBytes(batch7JSONBytes(f))
		hist := s.History("fact", f.ID)
		g.histories[f.ID] = hist
		g.historyLookups++
		for _, c := range hist {
			g.rows++
			g.addBytes(batch7JSONBytes(c))
		}
	}
	g.duration = time.Since(start)
	return g
}

// batch7GatherOnDemand is style B: only what the two question subjects name.
// It searches, takes the hits and opens the originals they cite. It does not
// read a baseline or a version history: the question text drives the lookup.
func batch7GatherOnDemand(s *Store) batch7Gathered {
	g := batch7Gathered{style: "on-demand", histories: map[string][]Change{}}
	start := time.Now()
	for _, query := range []string{"文档甲负责人", "文档乙负责人"} {
		hits := s.SearchFacts(query, "", 20)
		g.searchCalls++
		for _, f := range hits {
			if _, seen := batch7FactIndex(g.facts, f.ID); seen {
				continue
			}
			g.facts = append(g.facts, f)
			g.rows++
			g.addBytes(batch7JSONBytes(f))
			for _, id := range f.EvidenceIDs {
				e, ok := s.EvidenceByID(id)
				if !ok {
					continue
				}
				g.evidenceLookups++
				batch7AddEvidence(&g, e)
			}
		}
	}
	g.duration = time.Since(start)
	return g
}

// batch7GatherCurrentWithChanges is style C: the current rows of the questioned
// intent, the change window since the reader's baseline, and one targeted
// history read for each fact the window reports. Originals are opened only for
// the rows the reader examines.
func batch7GatherCurrentWithChanges(s *Store, intentID string, baseline ReadVersion) (batch7Gathered, error) {
	g := batch7Gathered{style: "current-view-change", histories: map[string][]Change{}}
	start := time.Now()
	facts := s.ListFacts(intentID, 0)
	batch7AddFacts(&g, facts)
	// The change view always names its comparison base: "since the reader's
	// watermark", not "since the ledger began".
	current := s.Watermark()
	changes, _, err := s.ChangeWindow(current, baseline.Seq, 100)
	if err != nil {
		return g, err
	}
	g.changes = changes
	for _, c := range changes {
		g.rows++
		g.addBytes(batch7JSONBytes(c))
		if c.Kind != "fact" {
			continue
		}
		hist := s.History("fact", c.ID)
		g.histories[c.ID] = hist
		g.historyLookups++
		for _, h := range hist {
			g.rows++
			g.addBytes(batch7JSONBytes(h))
		}
	}
	for _, f := range facts {
		for _, id := range f.EvidenceIDs {
			e, ok := s.EvidenceByID(id)
			if !ok {
				continue
			}
			g.evidenceLookups++
			batch7AddEvidence(&g, e)
		}
	}
	g.duration = time.Since(start)
	return g, nil
}

// batch7Judgement is what the fixed rules can conclude from gathered material.
type batch7Judgement struct {
	covers              map[string]bool
	owner               string
	wrongOldBasis       bool
	harmedIndependent   bool
	missedContradiction bool
}

func (j batch7Judgement) covered() int {
	n := 0
	for _, ok := range j.covers {
		if ok {
			n++
		}
	}
	return n
}

func (j batch7Judgement) errorCount() int {
	n := 0
	for _, bad := range []bool{j.wrongOldBasis, j.harmedIndependent, j.missedContradiction} {
		if bad {
			n++
		}
	}
	return n
}

func (j batch7Judgement) String() string {
	missing := []string{}
	for _, r := range []string{"R1", "R2", "R3", "R4", "R5", "R6"} {
		if !j.covers[r] {
			missing = append(missing, r)
		}
	}
	return fmt.Sprintf("owner=%s covered=%d/6 missing=%v wrongOldBasis=%t harmedIndependent=%t missedContradiction=%t",
		j.owner, j.covered(), missing, j.wrongOldBasis, j.harmedIndependent, j.missedContradiction)
}

func batch7FactMatching(facts []model.Fact, needle string) (model.Fact, bool) {
	for _, f := range facts {
		if strings.Contains(f.Title, needle) || strings.Contains(f.Summary, needle) || strings.Contains(f.Doc, needle) {
			return f, true
		}
	}
	return model.Fact{}, false
}

func batch7OwnerOf(f model.Fact) string {
	for _, s := range []string{f.Summary, f.Title} {
		if i := strings.Index(s, "负责人为"); i >= 0 {
			return strings.TrimSpace(s[i+len("负责人为"):])
		}
	}
	return ""
}

func batch7EvidenceNamed(g batch7Gathered, needle string) bool {
	for _, e := range g.evidence {
		if strings.Contains(e.Name, needle) {
			return true
		}
	}
	return false
}

// batch7Judge applies one fixed checklist to whatever a style gathered. The
// checklist comes from the three questions the sample is built around:
// current owner, why the entry order differs from the observation order, and
// which records must stay unresolved or independent.
func batch7Judge(g batch7Gathered) batch7Judgement {
	j := batch7Judgement{covers: map[string]bool{}}

	f1, okF1 := batch7FactMatching(g.facts, "文档甲负责人为张三")
	if okF1 && f1.ObservedAt != nil && f1.ObservedAt.Equal(batch7Clock(9, 0)) &&
		f1.CreatedAt.Equal(batch7Clock(10, 20)) && batch7EvidenceNamed(g, "导出表-v1") {
		j.covers["R1"] = true
	}
	f2, okF2 := batch7FactMatching(g.facts, "文档甲负责人为李四")
	if okF2 && f2.ObservedAt != nil && f2.ObservedAt.Equal(batch7Clock(10, 0)) &&
		f2.CreatedAt.Equal(batch7Clock(10, 1)) && batch7EvidenceNamed(g, "修订页-v2") {
		j.covers["R2"] = true
	}
	_, okF3 := batch7FactMatching(g.facts, "文档乙负责人为王五")
	oldF3 := false
	updateSeen := false
	for id, hist := range g.histories {
		for _, c := range hist {
			if c.Kind == "fact" && c.Operation == "update" {
				updateSeen = true
			}
			var row model.Fact
			if c.Kind != "fact" || c.ID != id || len(c.Value) == 0 || json.Unmarshal(c.Value, &row) != nil {
				continue
			}
			if strings.Contains(row.Summary, "文档甲负责人为王五") {
				oldF3 = true
			}
		}
	}
	if oldF3 && okF3 {
		j.covers["R3"] = true
	}
	for _, c := range g.changes {
		if c.Kind == "fact" && c.Operation == "update" {
			updateSeen = true
		}
	}
	if updateSeen && okF3 {
		j.covers["R5"] = true
	}
	if _, ok := batch7FactMatching(g.facts, "09:30 发生一次交接"); ok && batch7EvidenceNamed(g, "变更记录") {
		j.covers["R4"] = true
	}
	if okF3 {
		j.covers["R6"] = true
	}

	// Fixed reader rule: with the independent change log in hand, the latest
	// observation wins; without it, the reader falls back to the last row
	// entered, which is exactly the "last writer wins" trap in the sample.
	candidates := []model.Fact{}
	for _, f := range g.facts {
		text := f.Title + " " + f.Summary
		if strings.Contains(text, "文档甲") && strings.Contains(text, "负责人") && !strings.Contains(text, "文档乙") {
			candidates = append(candidates, f)
		}
	}
	sort.SliceStable(candidates, func(a, b int) bool {
		if j.covers["R4"] {
			return batch7Observed(candidates[a]).After(batch7Observed(candidates[b]))
		}
		return candidates[a].CreatedAt.After(candidates[b].CreatedAt)
	})
	if len(candidates) > 0 {
		j.owner = batch7OwnerOf(candidates[0])
	}
	if j.owner == "张三" {
		j.wrongOldBasis = true
	}
	j.harmedIndependent = !j.covers["R4"]
	j.missedContradiction = !j.covers["R3"]
	return j
}

func batch7Observed(f model.Fact) time.Time {
	if f.ObservedAt != nil {
		return *f.ObservedAt
	}
	return f.CreatedAt
}

func TestBatch7ReadStyleComparison(t *testing.T) {
	if !batch7Enabled() {
		t.Skip("measurement test: set " + batch7EnableEnv + "=1 to run")
	}
	sc := seedBatch7Scenario(t)
	styles := []struct {
		name   string
		gather func() (batch7Gathered, error)
	}{
		{"完整历史", func() (batch7Gathered, error) { return batch7GatherFullHistory(sc.store), nil }},
		{"按需查找", func() (batch7Gathered, error) { return batch7GatherOnDemand(sc.store), nil }},
		{"当前视图+变化提示", func() (batch7Gathered, error) {
			return batch7GatherCurrentWithChanges(sc.store, sc.intentID, sc.baseline)
		}},
	}
	fmt.Printf("batch7 read-style sample: background_docs=%d ledger_facts=%d\n",
		batch7BackgroundDocs(), len(sc.store.Snapshot().Facts))
	want := map[string]batch7Judgement{}
	for _, style := range styles {
		g, err := style.gather()
		if err != nil {
			t.Fatalf("%s: %v", style.name, err)
		}
		j := batch7Judge(g)
		want[style.name] = j
		fmt.Printf("batch7 style=%-24s facts=%-3d history_reads=%-3d evidence_reads=%-3d search_calls=%d rows=%-5d bytes=%-8d took=%-10s owner=%s covered=%d/6 errors=%d\n",
			style.name, len(g.facts), g.historyLookups, g.evidenceLookups, g.searchCalls,
			g.rows, g.bytes, g.duration.Round(time.Microsecond), j.owner, j.covered(), j.errorCount())
		fmt.Printf("batch7 judgement style=%-24s %s\n", style.name, j)
	}

	if got := want["完整历史"]; got.covered() != 6 || got.errorCount() != 0 {
		t.Fatalf("complete history must answer the fixed checklist: %s", got)
	}
	if got := want["当前视图+变化提示"]; got.covered() != 6 || got.errorCount() != 0 {
		t.Fatalf("current view plus change hint must answer the fixed checklist: %s", got)
	}
	if got := want["按需查找"]; got.covered() != 3 || !got.wrongOldBasis || !got.harmedIndependent || !got.missedContradiction {
		t.Fatalf("on-demand lookup is expected to miss the correction, the independent observation and the old basis in this sample: %s", got)
	}
}

func BenchmarkBatch7ReadStyles(b *testing.B) {
	sc := seedBatch7Scenario(b)
	styles := []struct {
		name   string
		gather func() (batch7Gathered, error)
	}{
		{"full-history", func() (batch7Gathered, error) { return batch7GatherFullHistory(sc.store), nil }},
		{"on-demand", func() (batch7Gathered, error) { return batch7GatherOnDemand(sc.store), nil }},
		{"current-view-change", func() (batch7Gathered, error) {
			return batch7GatherCurrentWithChanges(sc.store, sc.intentID, sc.baseline)
		}},
	}
	for _, style := range styles {
		b.Run(style.name, func(b *testing.B) {
			b.ReportAllocs()
			var last batch7Gathered
			for i := 0; i < b.N; i++ {
				g, err := style.gather()
				if err != nil {
					b.Fatalf("%s: %v", style.name, err)
				}
				last = g
			}
			j := batch7Judge(last)
			b.ReportMetric(float64(last.bytes), "material_B")
			b.ReportMetric(float64(last.rows), "rows")
			b.ReportMetric(float64(last.evidenceLookups), "originals")
			b.ReportMetric(float64(last.historyLookups), "history_reads")
			b.ReportMetric(float64(j.covered()), "checklist_ok")
			b.ReportMetric(float64(j.errorCount()), "judgement_errors")
			b.ReportMetric(float64(len(last.facts)), "facts")
		})
	}
}
