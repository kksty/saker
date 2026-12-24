package store

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
)

const (
	scaleFacts    = 4000
	scaleIntents  = 500
	scaleLive     = 100
	scaleMessages = 5000
	scaleRuns     = 1000
)

func openScaleStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "scale.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func seedScaleLedger(t *testing.T, s *Store) (factIDs, intentIDs []string) {
	t.Helper()
	now := time.Now()
	s.mu.Lock()
	for i := 0; i < scaleFacts; i++ {
		id := NewID("f")
		factIDs = append(factIDs, id)
		s.db.Facts = append(s.db.Facts, model.Fact{
			ID: id, IntentID: "pending-intent", Kind: "host",
			Title:     fmt.Sprintf("10.0.%d.%d 记录 %d", i/250, i%250, i),
			Summary:   strings.Repeat("观察摘要", 40),
			CreatedAt: now,
		})
	}
	for i := 0; i < scaleIntents; i++ {
		id := NewID("in")
		intentIDs = append(intentIDs, id)
		in := model.Intent{ID: id, Title: fmt.Sprintf("意图 %d", i), CreatedAt: now}
		if i < scaleLive {
			in.Status = model.StatusRunning
			in.Attempts = 1
			in.FromFactIDs = []string{factIDs[2*i], factIDs[2*i+1]}
			in.InterestEntityRefs = []string{fmt.Sprintf("host:10.0.%d.%d", i/250, i%250)}
			runID := NewID("r")
			in.RunID = runID
			s.db.Runs = append(s.db.Runs, model.Run{
				ID: runID, IntentID: id, Node: "local", Status: model.RunRunning,
				Generation: 1, StartedAt: now, ContextWindow: 32000, ContextTokens: 12000,
				Usage: model.Usage{InputTokens: 1000, OutputTokens: 200, TotalTokens: 1200, Known: true},
			})
		} else if i%3 == 0 {
			in.Status = model.StatusDone
		} else if i%3 == 1 {
			in.Status = model.StatusWaiting
		} else {
			in.Status = model.StatusParked
		}
		s.db.Intents = append(s.db.Intents, in)
	}
	for i := 0; len(s.db.Runs) < scaleRuns; i++ {
		in := intentIDs[i%len(intentIDs)]
		s.db.Runs = append(s.db.Runs, model.Run{
			ID: NewID("r"), IntentID: in, Node: "local", Status: model.RunDone,
			Generation: 1, StartedAt: now.Add(-time.Duration(i) * time.Minute),
			EndedAt: ptrTime(now), Tokens: 900,
			Usage: model.Usage{InputTokens: 800, OutputTokens: 100, TotalTokens: 900},
		})
	}
	err := s.flushNoRev("fact", "intent", "run")
	s.mu.Unlock()
	if err != nil {
		t.Fatalf("seed flush: %v", err)
	}
	return factIDs, intentIDs
}

func ptrTime(t time.Time) *time.Time { return &t }

func medianOf(t *testing.T, n int, fn func()) time.Duration {
	t.Helper()
	fn()
	times := make([]time.Duration, 0, n)
	for i := 0; i < n; i++ {
		start := time.Now()
		fn()
		times = append(times, time.Since(start))
	}
	sort.Slice(times, func(i, j int) bool { return times[i] < times[j] })
	return times[len(times)/2]
}

func TestScaleReadPathsRoutingAndTokenAggregation(t *testing.T) {
	s := openScaleStore(t)
	factIDs, intentIDs := seedScaleLedger(t, s)
	if len(factIDs) != scaleFacts || len(intentIDs) != scaleIntents {
		t.Fatalf("seeded facts=%d intents=%d", len(factIDs), len(intentIDs))
	}
	oneIntent := intentIDs[0]

	report := func(name string, d time.Duration, runs int) {
		t.Logf("scale %-28s median %9s (n=%d)", name, d.Round(time.Microsecond), runs)
	}

	report("Snapshot (full clone)", medianOf(t, 5, func() { _ = s.Snapshot() }), 5)
	report("Messages console page (200)", medianOf(t, 5, func() { _ = s.Messages(200) }), 5)
	report("ListIntents", medianOf(t, 5, func() { _ = s.ListIntents() }), 5)
	report("ListFacts(intent page 50)", medianOf(t, 5, func() { _ = s.ListFacts(oneIntent, 50) }), 5)
	report("SearchFacts(q, 50)", medianOf(t, 5, func() { _ = s.SearchFacts("10.0.1.", "", 50) }), 5)
	report("Runs (all)", medianOf(t, 5, func() { _ = s.Runs() }), 5)

	var aggregateRuns int
	tokenAgg := medianOf(t, 5, func() {
		var in, out, total int
		aggregateRuns = 0
		for _, r := range s.Runs() {
			in += r.Usage.InputTokens
			out += r.Usage.OutputTokens
			total += r.Usage.TotalTokens
			aggregateRuns++
		}
		if in < 0 || out < 0 || total < 0 {
			t.Fatalf("impossible usage sum")
		}
	})
	report(fmt.Sprintf("token aggregation (%d runs)", aggregateRuns), tokenAgg, 5)

	backlog := time.Now()
	notices, commit, err := s.PlanFactNotices(64)
	if err != nil {
		t.Fatalf("route backlog: %v", err)
	}
	if err := commit(); err != nil {
		t.Fatalf("route backlog commit: %v", err)
	}
	report(fmt.Sprintf("PlanFactNotices (backlog, %d notices)", len(notices)), time.Since(backlog), 1)
	report("PlanFactNotices (caught up)", medianOf(t, 5, func() {
		_, commit, err := s.PlanFactNotices(64)
		if err != nil {
			t.Fatalf("route caught-up: %v", err)
		}
		if err := commit(); err != nil {
			t.Fatalf("route caught-up commit: %v", err)
		}
	}), 5)

	writers := 60
	latencies := make([]time.Duration, 0, 64)
	writerDone := make(chan struct{})
	var writeErr error
	go func() {
		defer close(writerDone)
		for i := 0; i < writers; i++ {
			if _, err := s.AddFact(model.Fact{IntentID: intentIDs[(i+7)%len(intentIDs)], Title: "写入压力"}); err != nil {
				writeErr = err
				return
			}
		}
	}()
loop:
	for {
		start := time.Now()
		_, _ = s.GetIntent(oneIntent)
		latencies = append(latencies, time.Since(start))
		select {
		case <-writerDone:
			break loop
		default:
		}
		if len(latencies) > 200000 {
			t.Fatal("reader loop did not observe the writer finishing")
		}
	}
	if writeErr != nil {
		t.Fatalf("writer: %v", writeErr)
	}
	sort.Slice(latencies, func(i, j int) bool { return latencies[i] < latencies[j] })
	if len(latencies) == 0 {
		t.Fatal("no reader samples")
	}
	p50 := latencies[len(latencies)*50/100]
	p95 := latencies[min(len(latencies)-1, len(latencies)*95/100)]
	maxLat := latencies[len(latencies)-1]
	t.Logf("scale lock-held read (GetIntent during %d durable writes): n=%d p50=%s p95=%s max=%s",
		writers, len(latencies), p50.Round(time.Microsecond), p95.Round(time.Microsecond), maxLat.Round(time.Microsecond))

	for _, bound := range []struct {
		name string
		d    time.Duration
		upTo time.Duration
	}{
		{"Snapshot", medianOf(t, 1, func() { _ = s.Snapshot() }), 5 * time.Second},
		{"Messages page", medianOf(t, 1, func() { _ = s.Messages(200) }), 3 * time.Second},
		{"RouteFactChanges plan", medianOf(t, 1, func() { _, commit, _ := s.PlanFactNotices(64); _ = commit() }), 3 * time.Second},
		{"token aggregation", tokenAgg, 3 * time.Second},
	} {
		if bound.d > bound.upTo {
			t.Errorf("%s took %s, over the loose %s bound", bound.name, bound.d, bound.upTo)
		}
	}
}
