package store

// Batch 7 storage measurement: fixed synthetic ledgers, explicit run only.
//
// These measurements describe SQLite costs at a fixed scale. They have no
// pass/fail threshold. Every row is synthetic and lives in t.TempDir().
// The tests use no real Hub, model or project ledger. Run them with:
//
//	$env:SAKER_BATCH7='1'
//	go test ./internal/store -run 'TestBatch7Storage' -v -count=1
//	go test ./internal/store -run '^$' -bench 'BenchmarkBatch7Storage'
//
// The tests print raw percentages and byte counts so the same command
// reproduces the table recorded in the docs. The values are machine- and
// disk-dependent; compare shapes and orders of magnitude, not exact numbers.

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
)

const (
	batch7StorageFacts    = 2000
	batch7StorageEvidence = 600
	batch7StorageIntents  = 300
	batch7StorageGoals    = 40

	batch7WorkloadFacts    = 400
	batch7WorkloadEvidence = 100
	batch7WorkloadIntents  = 50
	// One workload batch is 100 mixed reads and 25 durable writes (an 80/20
	// read/write ratio); each worker repeats the batch this many times.
	batch7WorkloadBatches = 6
	batch7WorkloadReads   = 100
	batch7WorkloadWrites  = 25
)

// batch7NewStore opens a pooled synthetic ledger whose directory is cleaned up
// with the test.
func batch7NewStore(tb testing.TB) *Store {
	tb.Helper()
	s, err := OpenSQLitePooled(filepath.Join(tb.TempDir(), "ledger.sqlite"))
	if err != nil {
		tb.Fatalf("open synthetic ledger: %v", err)
	}
	tb.Cleanup(func() { _ = s.Close() })
	return s
}

// batch7SeedStorageLedger plants a fixed read/snapshot/search workload in one
// flush, matching the pattern of the existing scale measurement: the direct
// append measures read paths, not one durable commit per row. A handful of rows
// carry the "文档甲负责人" text so the synthetic Chinese queries have a known
// answer; every id and name is synthetic.
func batch7SeedStorageLedger(tb testing.TB) (*Store, string, []string) {
	tb.Helper()
	s := batch7NewStore(tb)
	base := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	factIDs := make([]string, 0, batch7StorageFacts)
	s.mu.Lock()
	for i := 0; i < batch7StorageIntents; i++ {
		s.db.Intents = append(s.db.Intents, model.Intent{
			ID: fmt.Sprintf("in_storage_%04d", i), Title: fmt.Sprintf("合成意图-%03d", i), CreatedAt: base,
		})
	}
	for i := 0; i < batch7StorageFacts; i++ {
		factID := fmt.Sprintf("f_storage_%05d", i)
		evidenceID := fmt.Sprintf("e_storage_%05d", i)
		factIDs = append(factIDs, factID)
		summary := fmt.Sprintf("合成观察-%04d：文档丙负责人为某乙", i)
		doc := strings.Repeat("合成观察记录。", 8)
		if i < 6 {
			summary = fmt.Sprintf("文档甲负责人观察-%02d：负责人为某甲", i)
			doc = "文档甲负责人记录 " + strings.Repeat("合成说明。", 6)
		}
		evidenceIDs := []string(nil)
		if i < batch7StorageEvidence {
			evidenceIDs = []string{evidenceID}
			s.db.Evidence = append(s.db.Evidence, model.Evidence{
				ID: evidenceID, IntentID: fmt.Sprintf("in_storage_%04d", i%batch7StorageIntents),
				Name: fmt.Sprintf("合成原件-%04d", i), URI: fmt.Sprintf("synthetic/storage-%04d.txt", i),
				Size: 128, CreatedAt: base,
			})
		}
		s.db.Facts = append(s.db.Facts, model.Fact{
			ID: factID, IntentID: fmt.Sprintf("in_storage_%04d", i%batch7StorageIntents),
			Kind: "host", ClaimVersion: 1, ClaimHash: "seed",
			Title: fmt.Sprintf("合成主机-%04d", i), Summary: summary, Doc: doc,
			EvidenceIDs: evidenceIDs, CreatedAt: base.Add(time.Duration(i) * time.Second),
		})
	}
	for i := 0; i < batch7StorageGoals; i++ {
		claims := map[string]uint64{}
		from := []string{}
		for j := 0; j < 3; j++ {
			id := factIDs[(i*3+j)%len(factIDs)]
			from = append(from, id)
			claims[id] = 1
		}
		s.db.Goals = append(s.db.Goals, model.Goal{
			ID: fmt.Sprintf("g_storage_%03d", i), Statement: fmt.Sprintf("合成目标-%03d", i),
			Met: true, From: from, FromClaimVersions: claims,
			Note: "合成验收理由", CreatedAt: base,
		})
	}
	err := s.flushNoRev("intent", "fact", "evidence", "goal")
	s.mu.Unlock()
	if err != nil {
		tb.Fatalf("seed storage ledger: %v", err)
	}
	return s, "in_storage_0000", factIDs
}

// batch7SeedWorkloadLedger is the concurrency workload's smaller ledger.
func batch7SeedWorkloadLedger(tb testing.TB) (*Store, string, []string) {
	tb.Helper()
	s := batch7NewStore(tb)
	base := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	factIDs := make([]string, 0, batch7WorkloadFacts)
	s.mu.Lock()
	for i := 0; i < batch7WorkloadIntents; i++ {
		s.db.Intents = append(s.db.Intents, model.Intent{
			ID: fmt.Sprintf("in_work_%03d", i), Title: fmt.Sprintf("并发意图-%02d", i), CreatedAt: base,
		})
	}
	for i := 0; i < batch7WorkloadFacts; i++ {
		factID := fmt.Sprintf("f_work_%04d", i)
		evidenceID := fmt.Sprintf("e_work_%04d", i)
		factIDs = append(factIDs, factID)
		evidenceIDs := []string(nil)
		if i < batch7WorkloadEvidence {
			evidenceIDs = []string{evidenceID}
			s.db.Evidence = append(s.db.Evidence, model.Evidence{
				ID: evidenceID, IntentID: fmt.Sprintf("in_work_%03d", i%batch7WorkloadIntents),
				Name: fmt.Sprintf("并发原件-%04d", i), URI: fmt.Sprintf("synthetic/work-%04d.txt", i),
				Size: 64, CreatedAt: base,
			})
		}
		s.db.Facts = append(s.db.Facts, model.Fact{
			ID: factID, IntentID: fmt.Sprintf("in_work_%03d", i%batch7WorkloadIntents),
			Kind: "host", ClaimVersion: 1, ClaimHash: "seed",
			Title: fmt.Sprintf("并发主机-%04d", i), Summary: "合成观察：文档丙负责人为某乙",
			Doc: strings.Repeat("合成并发观察。", 4), EvidenceIDs: evidenceIDs,
			CreatedAt: base.Add(time.Duration(i) * time.Second),
		})
	}
	err := s.flushNoRev("intent", "fact", "evidence")
	s.mu.Unlock()
	if err != nil {
		tb.Fatalf("seed workload ledger: %v", err)
	}
	return s, "in_work_000", factIDs
}

func batch7Percentiles(samples []time.Duration) (p50, p95, p99, max time.Duration) {
	if len(samples) == 0 {
		return 0, 0, 0, 0
	}
	sorted := append([]time.Duration(nil), samples...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	at := func(p int) time.Duration {
		i := len(sorted) * p / 100
		if i >= len(sorted) {
			i = len(sorted) - 1
		}
		return sorted[i]
	}
	return at(50), at(95), at(99), sorted[len(sorted)-1]
}

func batch7SampleDurations(n int, fn func()) []time.Duration {
	fn() // warm-up
	out := make([]time.Duration, 0, n)
	for i := 0; i < n; i++ {
		start := time.Now()
		fn()
		out = append(out, time.Since(start))
	}
	return out
}

// batch7SampleOps times perSample calls as one sample and reports the derived
// per-operation duration. The machine's wall clock advances in roughly 0.5ms
// ticks, so an operation that takes microseconds cannot be timed one call at a
// time; batching keeps the derived number above the clock resolution.
func batch7SampleOps(perSample, nSamples int, fn func()) []time.Duration {
	fn() // warm-up
	out := make([]time.Duration, 0, nSamples)
	for i := 0; i < nSamples; i++ {
		start := time.Now()
		for j := 0; j < perSample; j++ {
			fn()
		}
		out = append(out, time.Since(start)/time.Duration(perSample))
	}
	return out
}

func batch7Millis(d time.Duration) string {
	return fmt.Sprintf("%.3fms", float64(d)/float64(time.Millisecond))
}

func batch7PrintDur(label string, samples []time.Duration) {
	p50, p95, p99, max := batch7Percentiles(samples)
	fmt.Printf("batch7 %-44s n=%-4d p50=%-10s p95=%-10s p99=%-10s max=%s\n",
		label, len(samples), batch7Millis(p50), batch7Millis(p95), batch7Millis(p99), batch7Millis(max))
}

func batch7AllocPerOp(fn func(), n int) (bytesPerOp, allocsPerOp uint64) {
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for i := 0; i < n; i++ {
		fn()
	}
	runtime.ReadMemStats(&after)
	return (after.TotalAlloc - before.TotalAlloc) / uint64(n), (after.Mallocs - before.Mallocs) / uint64(n)
}

func batch7SearchIDs(facts []model.Fact) []string {
	ids := make([]string, 0, len(facts))
	for _, f := range facts {
		ids = append(ids, f.ID)
	}
	sort.Strings(ids)
	return ids
}

func batch7PrintQueryPlan(tb testing.TB, s *Store, label, query string, args ...any) {
	tb.Helper()
	rows, err := s.sqlite.db.Query("EXPLAIN QUERY PLAN "+query, args...)
	if err != nil {
		tb.Fatalf("query plan %s: %v", label, err)
	}
	defer rows.Close()
	for rows.Next() {
		var id, parent, notused int
		var detail string
		if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
			tb.Fatalf("query plan scan %s: %v", label, err)
		}
		fmt.Printf("batch7 query-plan %-18s %s\n", label, detail)
	}
	if err := rows.Err(); err != nil {
		tb.Fatalf("query plan %s: %v", label, err)
	}
}

// TestBatch7StorageReadCost measures one synthetic ledger's read, snapshot and
// search paths (§10 row 2: copy cost, allocations, query plan, result shape).
func TestBatch7StorageReadCost(t *testing.T) {
	if !batch7Enabled() {
		t.Skip("measurement test: set " + batch7EnableEnv + "=1 to run")
	}
	s, focalIntent, factIDs := batch7SeedStorageLedger(t)
	basePeak := batch7PeakWorkingSetBytes()
	fmt.Printf("batch7 storage scale: facts=%d evidence=%d intents=%d goals=%d\n",
		len(s.Snapshot().Facts), len(s.Snapshot().Evidence), len(s.Snapshot().Intents), len(s.Snapshot().Goals))
	fmt.Printf("batch7 timing note: wall clock advances in ~0.5ms ticks on this machine; rows marked [batch N] time N calls per sample and report per-op\n")

	var lastSnapshot DB
	batch7PrintDur("Snapshot (copy + receipt recompute)", batch7SampleDurations(30, func() { lastSnapshot = s.Snapshot() }))
	if len(lastSnapshot.Facts) != batch7StorageFacts || len(lastSnapshot.Goals) != batch7StorageGoals {
		t.Fatalf("snapshot shape: facts=%d goals=%d", len(lastSnapshot.Facts), len(lastSnapshot.Goals))
	}
	batch7PrintDur("ReadView (detached current view)", batch7SampleDurations(30, func() { _, _ = s.ReadView() }))
	batch7PrintDur("ListFacts(intent) [batch 200]", batch7SampleOps(200, 20, func() { _ = s.ListFacts(focalIntent, 0) }))
	batch7PrintDur("SearchFacts(负责人, lexical scan)", batch7SampleDurations(30, func() {
		if got := s.SearchFacts("负责人", "", 50); len(got) == 0 {
			t.Fatal("synthetic lexical query returned nothing")
		}
	}))
	batch7PrintDur("FullTextCandidates(FTS5 trigram) [batch 200]", batch7SampleOps(200, 20, func() {
		matches, used, err := s.FullTextCandidates("文档甲负责人")
		if err != nil || !used || len(matches) == 0 {
			t.Fatalf("synthetic FTS query: matches=%d used=%v err=%v", len(matches), used, err)
		}
	}))
	batch7PrintDur("FactClaimEntries(version chain) [batch 500]", batch7SampleOps(500, 10, func() {
		entries, ok := s.FactClaimEntries(factIDs[0])
		if !ok || len(entries) == 0 {
			t.Fatal("synthetic claim chain missing")
		}
	}))
	current := s.Watermark()
	after := uint64(0)
	if current.Seq > 20 {
		after = current.Seq - 20
	}
	batch7PrintDur("ChangeWindow(last 20 changes) [batch 200]", batch7SampleOps(200, 10, func() {
		if _, _, err := s.ChangeWindow(current, after, 100); err != nil {
			t.Fatalf("change window: %v", err)
		}
	}))

	snapshotBytes, snapshotAllocs := batch7AllocPerOp(func() { _ = s.Snapshot() }, 5)
	for i := 0; i < 20; i++ {
		_ = s.Snapshot()
	}
	peak := batch7PeakWorkingSetBytes()
	fmt.Printf("batch7 Snapshot allocs: bytes/op=%d allocs/op=%d\n", snapshotBytes, snapshotAllocs)
	fmt.Printf("batch7 Snapshot peak memory: process_peak_working_set after_seed=%d after=%d delta=%d bytes; go_heap_sys=%d bytes\n",
		basePeak, peak, int64(peak)-int64(basePeak), batch7HeapSysBytes())
	fmt.Printf("batch7 ledger files: db=%d bytes wal=%d bytes goroutines=%d gomaxprocs=%d\n",
		fileSize(s.Path()), fileSize(s.Path()+"-wal"), runtime.NumGoroutine(), runtime.GOMAXPROCS(0))

	batch7PrintQueryPlan(t, s, "fts-match", `SELECT id,bm25(fact_search,0,8,3,1) FROM fact_search WHERE fact_search MATCH ?`, `"文档甲负责人"`)
	batch7PrintQueryPlan(t, s, "objects-all", `SELECT kind,payload FROM objects ORDER BY kind,position,id`)
	batch7PrintQueryPlan(t, s, "objects-point", `SELECT payload FROM objects WHERE kind=? AND id=?`, "fact", factIDs[0])
	batch7PrintQueryPlan(t, s, "versions-window", `SELECT payload FROM versions WHERE seq>? AND seq<=? AND kind!='notebook' ORDER BY seq LIMIT ?`, after, current.Seq, 100)
	matches, sentinel, err := s.FullTextCandidates("文档甲负责人")
	if err != nil || !sentinel {
		t.Fatalf("FTS final check used=%v err=%v", sentinel, err)
	}
	fmt.Printf("batch7 FTS result: query=文档甲负责人 matches=%d ids=%v\n", len(matches), batch7SortedKeys(matches))
}

func batch7SortedKeys(m map[string]float64) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if len(keys) > 6 {
		keys = keys[:6]
	}
	return keys
}

func fileSize(path string) int64 {
	info, err := os.Stat(path)
	if err != nil {
		return 0
	}
	return info.Size()
}

// batch7WorkloadResult aggregates one concurrent workload run. Reads are
// reported as an aggregate mean: on this machine an in-memory read is below the
// clock granularity, so a per-call percentile would be fake precision. Writes
// are timed individually because each one includes a durable commit.
type batch7WorkloadResult struct {
	name         string
	workers      int
	readTotal    time.Duration
	readOps      int
	writeSamples []time.Duration
	lockSamples  []time.Duration
	lockOver500  int
	waitCount    int64
	waitDuration time.Duration
	busy         int
	writeErrors  int
	totalOps     int
	elapsed      time.Duration
}

func (r *batch7WorkloadResult) String() string {
	writeP50, writeP95, writeP99, writeMax := batch7Percentiles(r.writeSamples)
	lockP50, lockP95, _, lockMax := batch7Percentiles(r.lockSamples)
	readMean := time.Duration(0)
	if r.readOps > 0 {
		readMean = r.readTotal / time.Duration(r.readOps)
	}
	rate := 0.0
	if r.elapsed > 0 {
		rate = float64(r.totalOps) / r.elapsed.Seconds()
	}
	return fmt.Sprintf("workers=%d ops=%d (reads=%d writes=%d) elapsed=%s ops/s=%.0f\n"+
		"    read   mean=%s per op (aggregate; below clock granularity per call)\n"+
		"    write  p50=%-10s p95=%-10s p99=%-10s max=%s\n"+
		"    app-lock probe p50=%-10s p95=%-10s max=%-10s probes>500us=%d/%d\n"+
		"    sqlite conn wait count=%d total=%s; busy_errors=%d write_errors=%d",
		r.workers, r.totalOps, r.readOps, len(r.writeSamples), batch7Millis(r.elapsed), rate,
		batch7Millis(readMean),
		batch7Millis(writeP50), batch7Millis(writeP95), batch7Millis(writeP99), batch7Millis(writeMax),
		batch7Millis(lockP50), batch7Millis(lockP95), batch7Millis(lockMax), r.lockOver500, len(r.lockSamples),
		r.waitCount, batch7Millis(r.waitDuration), r.busy, r.writeErrors)
}

type batch7WorkerResult struct {
	mu          sync.Mutex
	result      *batch7WorkloadResult
	lockOver500 int
}

func (w *batch7WorkerResult) addRead(total time.Duration, ops int) {
	w.mu.Lock()
	w.result.readTotal += total
	w.result.readOps += ops
	w.mu.Unlock()
}

func (w *batch7WorkerResult) read(d time.Duration) {
	w.mu.Lock()
	w.result.readTotal += d
	w.result.readOps++
	w.mu.Unlock()
}

func (w *batch7WorkerResult) write(d time.Duration, err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.result.writeSamples = append(w.result.writeSamples, d)
	if err == nil {
		return
	}
	w.result.writeErrors++
	text := strings.ToLower(err.Error())
	if strings.Contains(text, "busy") || strings.Contains(text, "locked") {
		w.result.busy++
	}
}

// batch7WorkloadWorker runs the fixed 80/20 read/write mix against one store.
func batch7WorkloadWorker(s *Store, intentID string, factIDs []string, worker int, out *batch7WorkerResult) {
	for i := 0; i < batch7WorkloadBatches; i++ {
		start := time.Now()
		for j := 0; j < batch7WorkloadReads; j++ {
			switch j % 4 {
			case 0:
				_, _ = s.FactByID(factIDs[(i*7+j)%len(factIDs)])
			case 1:
				_ = s.ListFacts(intentID, 20)
			case 2:
				_ = s.SearchFacts("负责人", "", 20)
			case 3:
				wm := s.Watermark()
				after := uint64(0)
				if wm.Seq > 10 {
					after = wm.Seq - 10
				}
				_, _, _ = s.ChangeWindow(wm, after, 20)
			}
		}
		out.addRead(time.Since(start), batch7WorkloadReads)
		for j := 0; j < batch7WorkloadWrites; j++ {
			writeStart := time.Now()
			_, err := s.AddFact(model.Fact{
				IntentID: intentID, Kind: "host",
				Title:     fmt.Sprintf("并发写入-%d-%02d-%02d", worker, i, j),
				Summary:   "合成并发写入：文档丙负责人为某乙",
				CreatedAt: time.Now(),
			})
			out.write(time.Since(writeStart), err)
		}
	}
}

// batch7ProbeReadLock measures how long acquiring the store's read lock takes,
// which is the wait a read path goes through while a writer holds the lock and
// its SQLite commit. Production code is not instrumented; this probes the same
// sync.RWMutex directly from the package test. It is a proxy, not a store
// metric.
func batch7ProbeReadLock(s *Store, stop <-chan struct{}, wg *sync.WaitGroup, out *batch7WorkerResult) {
	defer wg.Done()
	for {
		select {
		case <-stop:
			return
		default:
		}
		start := time.Now()
		s.mu.RLock()
		wait := time.Since(start)
		s.mu.RUnlock()
		out.mu.Lock()
		out.result.lockSamples = append(out.result.lockSamples, wait)
		if wait > 500*time.Microsecond {
			out.lockOver500++
		}
		out.mu.Unlock()
		time.Sleep(300 * time.Microsecond)
	}
}

func batch7AddStats(totalWaitCount *int64, totalWait *time.Duration, before, after sql.DBStats) {
	*totalWaitCount += after.WaitCount - before.WaitCount
	*totalWait += after.WaitDuration - before.WaitDuration
}

func batch7RunSingleWorkload(t *testing.T) *batch7WorkloadResult {
	t.Helper()
	s, intentID, factIDs := batch7SeedWorkloadLedger(t)
	out := &batch7WorkerResult{result: &batch7WorkloadResult{name: "single-project(2 writers)"}}
	stop := make(chan struct{})
	var probes sync.WaitGroup
	for i := 0; i < 2; i++ {
		probes.Add(1)
		go batch7ProbeReadLock(s, stop, &probes, out)
	}
	before := s.sqlite.db.Stats()
	start := time.Now()
	var writers sync.WaitGroup
	for i := 0; i < 2; i++ {
		writers.Add(1)
		go func(worker int) {
			defer writers.Done()
			batch7WorkloadWorker(s, intentID, factIDs, worker, out)
		}(i)
	}
	writers.Wait()
	out.result.elapsed = time.Since(start)
	close(stop)
	probes.Wait()
	after := s.sqlite.db.Stats()
	out.result.workers = 2
	out.result.totalOps = out.result.readOps + len(out.result.writeSamples)
	out.result.lockOver500 = out.lockOver500
	batch7AddStats(&out.result.waitCount, &out.result.waitDuration, before, after)
	return out.result
}

func batch7RunMultiWorkload(t *testing.T, projects int) *batch7WorkloadResult {
	t.Helper()
	type seed struct {
		store    *Store
		intentID string
		factIDs  []string
	}
	seeds := make([]seed, 0, projects)
	for i := 0; i < projects; i++ {
		s, intentID, factIDs := batch7SeedWorkloadLedger(t)
		seeds = append(seeds, seed{s, intentID, factIDs})
	}
	out := &batch7WorkerResult{result: &batch7WorkloadResult{name: fmt.Sprintf("multi-project(%d ledgers)", projects)}}
	stop := make(chan struct{})
	var probes sync.WaitGroup
	for _, sd := range seeds {
		probes.Add(1)
		go batch7ProbeReadLock(sd.store, stop, &probes, out)
	}
	before := make([]sql.DBStats, len(seeds))
	for i, sd := range seeds {
		before[i] = sd.store.sqlite.db.Stats()
	}
	start := time.Now()
	var writers sync.WaitGroup
	for i := range seeds {
		writers.Add(1)
		go func(worker int) {
			defer writers.Done()
			batch7WorkloadWorker(seeds[worker].store, seeds[worker].intentID, seeds[worker].factIDs, worker, out)
		}(i)
	}
	writers.Wait()
	out.result.elapsed = time.Since(start)
	close(stop)
	probes.Wait()
	for i, sd := range seeds {
		batch7AddStats(&out.result.waitCount, &out.result.waitDuration, before[i], sd.store.sqlite.db.Stats())
	}
	out.result.workers = projects
	out.result.totalOps = out.result.readOps + len(out.result.writeSamples)
	out.result.lockOver500 = out.lockOver500
	return out.result
}

// TestBatch7StorageConcurrency measures the §10 row 1 workload: a fixed 80/20
// read/write mix against one project (two writers sharing one ledger) and the
// same per-project mix against four independent project ledgers.
func TestBatch7StorageConcurrency(t *testing.T) {
	if !batch7Enabled() {
		t.Skip("measurement test: set " + batch7EnableEnv + "=1 to run")
	}
	single := batch7RunSingleWorkload(t)
	fmt.Printf("batch7 workload %s\n    %s\n", single.name, single)
	multi := batch7RunMultiWorkload(t, 4)
	fmt.Printf("batch7 workload %s\n    %s\n", multi.name, multi)

	busyStore, busyIntent, _ := batch7SeedWorkloadLedger(t)
	busyTook, busyErr := batch7MeasureBusyWrite(t, busyStore, busyIntent)
	fmt.Printf("batch7 busy injection: second connection holds the write lock; store write waited=%s error=%v\n",
		batch7Millis(busyTook), busyErr)
	if busyErr == nil {
		t.Fatal("a write against a locked ledger did not report SQLITE_BUSY")
	}

	commitSamples := batch7MeasureCommitSamples(t, 30)
	batch7PrintDur("SQLite tx COMMIT (tiny row, WAL+FULL)", commitSamples)

	probeStore := batch7NewStore(t)
	var journal, syncMode string
	var busy int
	if err := probeStore.sqlite.db.QueryRow("PRAGMA journal_mode").Scan(&journal); err != nil {
		t.Fatal(err)
	}
	if err := probeStore.sqlite.db.QueryRow("PRAGMA synchronous").Scan(&syncMode); err != nil {
		t.Fatal(err)
	}
	if err := probeStore.sqlite.db.QueryRow("PRAGMA busy_timeout").Scan(&busy); err != nil {
		t.Fatal(err)
	}
	fmt.Printf("batch7 pragmas: journal_mode=%s synchronous=%s busy_timeout=%dms max_open_conns=%d\n",
		journal, syncMode, busy, 1)
}

// batch7MeasureBusyWrite holds the ledger's write lock from a second connection
// and times one store write against it. With the store's 5s busy timeout the
// write must fail with SQLITE_BUSY, which is the cross-process contention shape
// the single in-process connection otherwise hides.
func batch7MeasureBusyWrite(t *testing.T, s *Store, intentID string) (time.Duration, error) {
	t.Helper()
	db, err := sql.Open("sqlite", sqliteURL(s.Path(), false))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec("INSERT INTO versions(seq,kind,id,version,payload) VALUES(?,?,?,?,?)",
		int64(9_000_000), "fact", "f_busy_blocker", 1, []byte(`{"synthetic":true}`)); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	_, writeErr := s.AddFact(model.Fact{
		IntentID: intentID, Kind: "host", Title: "忙注入写入", Summary: "合成忙注入写入",
	})
	return time.Since(start), writeErr
}

func batch7MeasureCommitSamples(t *testing.T, n int) []time.Duration {
	t.Helper()
	path := filepath.Join(t.TempDir(), "commit.sqlite")
	db, err := sql.Open("sqlite", sqliteURL(path, false))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if err := initializeSQLite(db); err != nil {
		t.Fatal(err)
	}
	samples := make([]time.Duration, 0, n)
	for i := 0; i < n; i++ {
		tx, err := db.Begin()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec("INSERT INTO versions(seq,kind,id,version,payload) VALUES(?,?,?,?,?)",
			int64(1_000_000+i), "fact", fmt.Sprintf("f_commit_%04d", i), 1, []byte(`{"synthetic":true}`)); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		samples = append(samples, time.Since(start))
	}
	return samples
}

// TestBatch7StorageRecovery covers the §10 row 3: a VACUUM INTO backup is
// reopened and compared on version chain, original references, stored receipt
// and Chinese search; then a write is failed inside its transaction to prove
// the committed ledger is restored, and the file is reopened once more.
func TestBatch7StorageRecovery(t *testing.T) {
	if !batch7Enabled() {
		t.Skip("measurement test: set " + batch7EnableEnv + "=1 to run")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "ledger.sqlite")
	s, err := OpenSQLitePooled(path)
	if err != nil {
		t.Fatal(err)
	}
	closed := false
	t.Cleanup(func() {
		if !closed {
			_ = s.Close()
		}
	})
	base := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	in, err := s.CreateIntent(model.Intent{Title: "合成恢复核对"})
	if err != nil {
		t.Fatal(err)
	}
	d1, err := s.AddEvidence(model.Evidence{IntentID: in.ID, Name: "合成原件-导出表", URI: "synthetic/recovery-d1.txt", Mime: "text/plain", Size: 48, CreatedAt: base})
	if err != nil {
		t.Fatal(err)
	}
	d2, err := s.AddEvidence(model.Evidence{IntentID: in.ID, Name: "合成原件-修订页", URI: "synthetic/recovery-d2.txt", Mime: "text/plain", Size: 48, CreatedAt: base})
	if err != nil {
		t.Fatal(err)
	}
	f1, err := s.AddFact(model.Fact{
		IntentID: in.ID, Kind: "host", Title: "文档甲负责人：张三", Summary: "文档甲负责人为张三",
		Doc: "文档甲负责人记录，合成文本", EvidenceIDs: []string{d1.ID},
		ObservedAt: ptrTime(base), CreatedAt: batch7Clock(10, 20),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddFact(model.Fact{
		IntentID: in.ID, Kind: "host", Title: "文档甲负责人：李四", Summary: "文档甲负责人为李四",
		EvidenceIDs: []string{d2.ID}, ObservedAt: ptrTime(batch7Clock(10, 0)), CreatedAt: batch7Clock(10, 1),
	}); err != nil {
		t.Fatal(err)
	}
	goal, err := s.AddGoal(model.Goal{Statement: "合成目标：负责人已核对"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.PinGoalByRun(goal.ID, d1.ID, "合成验收：导出表足以证明", []string{f1.ID}, "", nil); err != nil {
		t.Fatal(err)
	}
	// Two claim revisions give the version chain and a receipt that must read
	// stale both before and after the backup/reopen.
	if f1, err = s.UpdateFact(f1.ID, func(f *model.Fact) { f.Summary = "文档甲负责人为李四" }); err != nil {
		t.Fatal(err)
	}
	if f1, err = s.UpdateFact(f1.ID, func(f *model.Fact) {
		f.Title = "文档甲负责人：王五"
		f.Summary = "文档甲负责人为王五"
	}); err != nil {
		t.Fatal(err)
	}

	liveSnapshot := s.Snapshot()
	liveClaims, ok := s.FactClaimEntries(f1.ID)
	if !ok || len(liveClaims) != 3 {
		t.Fatalf("live claim chain: ok=%t entries=%d", ok, len(liveClaims))
	}
	liveSearch := batch7SearchIDs(s.SearchFacts("负责人", "", 100))
	liveFTS, used, err := s.FullTextCandidates("负责人")
	if err != nil || !used || len(liveFTS) == 0 {
		t.Fatalf("live FTS: matches=%d used=%t err=%v", len(liveFTS), used, err)
	}
	liveGoal := liveSnapshot.Goals[0]
	if !liveGoal.Met || !liveGoal.ReceiptStale || !containsString(liveGoal.ReceiptChanged, f1.ID) {
		t.Fatalf("stored receipt must read stale after the claim moved: %+v", liveGoal)
	}

	backupPath := filepath.Join(dir, "backup.sqlite")
	start := time.Now()
	if err := s.BackupTo(backupPath); err != nil {
		t.Fatal(err)
	}
	backupTook := time.Since(start)
	start = time.Now()
	backupDB, err := ReadSnapshot(backupPath)
	if err != nil {
		t.Fatal(err)
	}
	readTook := time.Since(start)
	if len(backupDB.Facts) != len(liveSnapshot.Facts) || len(backupDB.Goals) != len(liveSnapshot.Goals) {
		t.Fatalf("backup shape: facts=%d/%d goals=%d/%d",
			len(backupDB.Facts), len(liveSnapshot.Facts), len(backupDB.Goals), len(liveSnapshot.Goals))
	}
	backupStore, err := OpenSQLite(backupPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = backupStore.Close() })
	backupClaims, ok := backupStore.FactClaimEntries(f1.ID)
	if !ok || !jsonEqual(liveClaims, backupClaims) {
		t.Fatalf("backup claim chain differs: %+v vs %+v", liveClaims, backupClaims)
	}
	backupSearch := batch7SearchIDs(backupStore.SearchFacts("负责人", "", 100))
	if !reflect.DeepEqual(liveSearch, backupSearch) {
		t.Fatalf("backup lexical search differs: %v vs %v", liveSearch, backupSearch)
	}
	backupFTS, used, err := backupStore.FullTextCandidates("负责人")
	if err != nil || !used || !reflect.DeepEqual(liveFTS, backupFTS) {
		t.Fatalf("backup FTS differs: %v vs %v used=%t err=%v", liveFTS, backupFTS, used, err)
	}
	if backupFact, ok := backupStore.FactByID(f1.ID); !ok || !reflect.DeepEqual(backupFact.EvidenceIDs, f1.EvidenceIDs) {
		t.Fatalf("backup original references differ: %+v", backupFact.EvidenceIDs)
	}
	backupGoal := backupStore.Snapshot().Goals[0]
	if !reflect.DeepEqual(backupGoal.ReceiptChanged, liveGoal.ReceiptChanged) ||
		!reflect.DeepEqual(backupGoal.FromClaimVersions, liveGoal.FromClaimVersions) ||
		backupGoal.ReceiptStale != liveGoal.ReceiptStale {
		t.Fatalf("backup receipt differs: %+v vs %+v", backupGoal, liveGoal)
	}

	// Failure injection: an FTS content trigger aborts the index write inside
	// UpdateFact's transaction. The store must restore the committed rows and
	// keep the claim version, receipt and watermark exactly where they were.
	beforeFail := s.Snapshot()
	beforeClaims, _ := s.FactClaimEntries(f1.ID)
	if _, err := s.sqlite.db.Exec(`CREATE TRIGGER batch7_block_search BEFORE DELETE ON fact_search_content
		BEGIN SELECT RAISE(ABORT,'batch7 injected index failure'); END`); err != nil {
		t.Fatal(err)
	}
	failedStart := time.Now()
	_, failErr := s.UpdateFact(f1.ID, func(f *model.Fact) {
		f.Summary = "文档甲负责人为赵六"
		f.Doc = "文档甲负责人记录，失败注入"
	})
	failedTook := time.Since(failedStart)
	if failErr == nil {
		t.Fatal("injected index failure did not fail the write")
	}
	afterFail := s.Snapshot()
	afterClaims, _ := s.FactClaimEntries(f1.ID)
	if afterFail.ContentHash != beforeFail.ContentHash || afterFail.ReadRevision != beforeFail.ReadRevision {
		t.Fatalf("failed write changed the committed ledger: hash %s -> %s rev %d -> %d",
			beforeFail.ContentHash, afterFail.ContentHash, beforeFail.ReadRevision, afterFail.ReadRevision)
	}
	if !jsonEqual(beforeClaims, afterClaims) {
		t.Fatalf("failed write changed the claim chain: %+v vs %+v", beforeClaims, afterClaims)
	}
	if got, _ := s.FactByID(f1.ID); got.ClaimVersion != f1.ClaimVersion || got.Summary != f1.Summary {
		t.Fatalf("failed write left a partial row: version=%d summary=%q", got.ClaimVersion, got.Summary)
	}
	if _, err := s.sqlite.db.Exec("DROP TRIGGER batch7_block_search"); err != nil {
		t.Fatal(err)
	}
	retried, err := s.UpdateFact(f1.ID, func(f *model.Fact) { f.Summary = "文档甲负责人为赵六" })
	if err != nil {
		t.Fatalf("retry after failed write: %v", err)
	}
	if retried.ClaimVersion != f1.ClaimVersion+1 {
		t.Fatalf("retry versioned twice: %d -> %d", f1.ClaimVersion, retried.ClaimVersion)
	}
	finalSnapshot := s.Snapshot()
	finalClaims, _ := s.FactClaimEntries(f1.ID)
	finalSearch := batch7SearchIDs(s.SearchFacts("负责人", "", 100))
	finalFTS, used, err := s.FullTextCandidates("负责人")
	if err != nil || !used || len(finalFTS) == 0 {
		t.Fatalf("final FTS: matches=%d used=%t err=%v", len(finalFTS), used, err)
	}

	// Restart: reopen the same file and compare the durable ledger to the final
	// in-memory state.
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	closed = true
	start = time.Now()
	reopened, err := OpenSQLitePooled(path)
	if err != nil {
		t.Fatal(err)
	}
	reopenTook := time.Since(start)
	t.Cleanup(func() { _ = reopened.Close() })
	reopenedSnapshot := reopened.Snapshot()
	if reopenedSnapshot.ContentHash != finalSnapshot.ContentHash {
		t.Fatalf("reopened content hash differs: %s vs %s", reopenedSnapshot.ContentHash, finalSnapshot.ContentHash)
	}
	reopenedClaims, _ := reopened.FactClaimEntries(f1.ID)
	if !jsonEqual(reopenedClaims, finalClaims) {
		t.Fatalf("reopened claim chain differs: %+v vs %+v", reopenedClaims, finalClaims)
	}
	if got := batch7SearchIDs(reopened.SearchFacts("负责人", "", 100)); !reflect.DeepEqual(got, finalSearch) {
		t.Fatalf("reopened lexical search differs: %v vs %v", got, finalSearch)
	}
	if got, used, err := reopened.FullTextCandidates("负责人"); err != nil || !used || !reflect.DeepEqual(got, finalFTS) {
		t.Fatalf("reopened FTS differs: %v vs %v used=%t err=%v", got, finalFTS, used, err)
	}
	reopenedGoal := reopenedSnapshot.Goals[0]
	if !jsonEqual(reopenedGoal, finalSnapshot.Goals[0]) {
		t.Fatalf("reopened stored receipt differs: %+v vs %+v", reopenedGoal, finalSnapshot.Goals[0])
	}

	fmt.Printf("batch7 recovery: versions=%d backup=%s read_snapshot=%s reopen=%s injected_failure=%s\n",
		len(finalClaims), batch7Millis(backupTook), batch7Millis(readTook), batch7Millis(reopenTook), batch7Millis(failedTook))
	fmt.Printf("batch7 recovery checks: claim_chain=ok originals=ok receipt_stale=%t lexical_search=%d fts=%d injected_write_restored=ok reopen=ok\n",
		reopenedGoal.ReceiptStale, len(finalSearch), len(finalFTS))
}

func containsString(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

func jsonEqual(a, b any) bool {
	left, err := json.Marshal(a)
	if err != nil {
		return false
	}
	right, err := json.Marshal(b)
	if err != nil {
		return false
	}
	return string(left) == string(right)
}

// ---- benchmarks: allocation and throughput detail for the same paths ----

func BenchmarkBatch7StorageSnapshot(b *testing.B) {
	s, _, _ := batch7SeedStorageLedger(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = s.Snapshot()
	}
}

func BenchmarkBatch7StorageSearchLexical(b *testing.B) {
	s, _, _ := batch7SeedStorageLedger(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = s.SearchFacts("负责人", "", 50)
	}
}

func BenchmarkBatch7StorageSearchFTS(b *testing.B) {
	s, _, _ := batch7SeedStorageLedger(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if matches, used, err := s.FullTextCandidates("文档甲负责人"); err != nil || !used || len(matches) == 0 {
			b.Fatalf("FTS: matches=%d used=%t err=%v", len(matches), used, err)
		}
	}
}

func BenchmarkBatch7StorageClaimChain(b *testing.B) {
	s, _, factIDs := batch7SeedStorageLedger(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = s.FactClaimEntries(factIDs[0])
	}
}

func BenchmarkBatch7StorageWrite(b *testing.B) {
	s, intentID, _ := batch7SeedWorkloadLedger(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := s.AddFact(model.Fact{
			IntentID: intentID, Kind: "host",
			Title:   fmt.Sprintf("基准写入-%04d", i),
			Summary: "合成基准写入：文档丙负责人为某乙",
		}); err != nil {
			b.Fatal(err)
		}
	}
}
