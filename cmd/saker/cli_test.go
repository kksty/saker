package main

// Tests for the native read verbs (cli.go). A local httptest server stands in
// for the project API; assertions cover formatting, field clipping, ANSI/
// newline cleanup, cursor passthrough, byte caps, exit codes, unknown verbs and
// the one-round wake contract.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"github.com/kksty/saker/internal/testutil"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/kksty/saker/internal/api"
	"github.com/kksty/saker/internal/board"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/retrieval"
	"github.com/kksty/saker/internal/store"
)

const (
	cliTestPathPrefix = "/p/p1/api"
	cliTestToken      = "tok-123"
)

func cliTestPath(p string) string { return cliTestPathPrefix + p }

type cliTestRequest struct {
	path  string
	query string
	auth  string
}

// cliTestServer serves fixed bodies per path and records every request, so a
// test can assert both the output and the number of network reads.
type cliTestServer struct {
	mu       sync.Mutex
	routes   map[string]string
	status   map[string]int
	requests []cliTestRequest
}

func newCLITestServer(t *testing.T, routes map[string]string) (*cliTestServer, *httptest.Server) {
	t.Helper()
	ts := &cliTestServer{routes: routes, status: map[string]int{}}
	srv := testutil.NewServer(t, ts)
	t.Cleanup(srv.Close)
	return ts, srv
}

func (s *cliTestServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.requests = append(s.requests, cliTestRequest{
		path: r.URL.Path, query: r.URL.RawQuery, auth: r.Header.Get("Authorization"),
	})
	body, ok := s.routes[r.URL.Path]
	code := s.status[r.URL.Path]
	s.mu.Unlock()
	if !ok {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if code == 0 {
		code = http.StatusOK
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	fmt.Fprint(w, body)
}

func (s *cliTestServer) snapshot() []cliTestRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]cliTestRequest(nil), s.requests...)
}

func (s *cliTestServer) setStatus(path string, code int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.status[path] = code
}

// cliTestEnv is the injected environment: the real session shell exports these
// three, and SAKER_AUTH is the ready-made Authorization line from .saker/auth.
func cliTestEnv(base string) func(string) string {
	return func(key string) string {
		switch key {
		case "SAKER_BATTLE":
			return base
		case "SAKER_AUTH":
			return "Authorization: Bearer " + cliTestToken
		case "SAKER_PROJECT":
			return "p1"
		case "SAKER_SELF":
			return "in_1"
		}
		return ""
	}
}

func runCLITest(t *testing.T, srv *httptest.Server, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	return runCLITestEnv(t, srv, cliTestEnv(srv.URL+cliTestPathPrefix), args...)
}

func runCLITestEnv(t *testing.T, srv *httptest.Server, env func(string) string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	var out, errOut bytes.Buffer
	code = runCLIWithEnv(args, &out, &errOut, env)
	return out.String(), errOut.String(), code
}

// cliFieldValue returns one key=value field from a tab-separated record line.
func cliFieldValue(line, key string) string {
	for _, field := range strings.Split(line, "\t") {
		if v, ok := strings.CutPrefix(field, key+"="); ok {
			return v
		}
	}
	return ""
}

func cliLines(out string) []string { return strings.Split(strings.TrimSuffix(out, "\n"), "\n") }

func cliFindLine(t *testing.T, out, prefix string) string {
	t.Helper()
	for _, line := range cliLines(out) {
		if strings.HasPrefix(line, prefix) {
			return line
		}
	}
	t.Fatalf("no line starts with %q in:\n%s", prefix, out)
	return ""
}

// cliFindLines returns every line that starts with prefix, in output order.
func cliFindLines(out, prefix string) []string {
	var rows []string
	for _, line := range cliLines(out) {
		if strings.HasPrefix(line, prefix) {
			rows = append(rows, line)
		}
	}
	return rows
}

// cliHasField reports whether a record carries key=... at all, so a test can
// tell an omitted optional field (claim_version when unknown, eval_pass when no
// verdict exists) from one that is present with an empty value.
func cliHasField(line, key string) bool {
	for _, field := range strings.Split(line, "\t") {
		if strings.HasPrefix(field, key+"=") {
			return true
		}
	}
	return false
}

// cliLineIndex returns the output line index of the first line with prefix.
func cliLineIndex(t *testing.T, out, prefix string) int {
	t.Helper()
	for i, line := range cliLines(out) {
		if strings.HasPrefix(line, prefix) {
			return i
		}
	}
	t.Fatalf("no line starts with %q in:\n%s", prefix, out)
	return -1
}

// cliTrailer splits the four-line trailer every read verb ends with: display
// truncation (truncated/dropped) and server pagination (has_more/next_cursor).
// Reading it by position keeps a body row that mentions one of those keys from
// satisfying a trailer assertion.
func cliTrailer(t *testing.T, out string) (truncated bool, dropped int, hasMore bool, cursor string) {
	t.Helper()
	lines := cliLines(out)
	if len(lines) < 4 {
		t.Fatalf("output has %d lines, want at least 4 trailer lines:\n%s", len(lines), out)
	}
	tail := lines[len(lines)-4:]
	for i, key := range []string{"truncated=", "dropped=", "has_more=", "next_cursor="} {
		if !strings.HasPrefix(tail[i], key) {
			t.Fatalf("trailer line %d = %q, want prefix %q:\n%s", i+1, tail[i], key, out)
		}
	}
	var err error
	if truncated, err = strconv.ParseBool(strings.TrimPrefix(tail[0], "truncated=")); err != nil {
		t.Fatalf("truncated trailer = %q: %v", tail[0], err)
	}
	if dropped, err = strconv.Atoi(strings.TrimPrefix(tail[1], "dropped=")); err != nil {
		t.Fatalf("dropped trailer = %q: %v", tail[1], err)
	}
	if hasMore, err = strconv.ParseBool(strings.TrimPrefix(tail[2], "has_more=")); err != nil {
		t.Fatalf("has_more trailer = %q: %v", tail[2], err)
	}
	cursor = strings.TrimPrefix(tail[3], "next_cursor=")
	return truncated, dropped, hasMore, cursor
}

// cliAssertTrailer asserts a complete page's server pagination trailer. A
// complete page is never display-truncated; clipped cases use cliAssertClipped.
func cliAssertTrailer(t *testing.T, out string, hasMore bool, cursor string) {
	t.Helper()
	truncated, _, gotHasMore, gotCursor := cliTrailer(t, out)
	if truncated || gotHasMore != hasMore || gotCursor != cursor {
		t.Fatalf("trailer = truncated=%t has_more=%t next_cursor=%q, want truncated=false has_more=%t next_cursor=%q:\n%s",
			truncated, gotHasMore, gotCursor, hasMore, cursor, out)
	}
}

// cliAssertClipped asserts the display-truncation half of the contract apart
// from the server's pagination: truncated=true with dropped>0, has_more equal to
// the server's answer, next_cursor empty (a server cursor would skip the dropped
// rows), and no body row still advertising wantCursor.
func cliAssertClipped(t *testing.T, out string, wantHasMore bool, wantCursor string) {
	t.Helper()
	truncated, dropped, hasMore, cursor := cliTrailer(t, out)
	if !truncated || dropped <= 0 || hasMore != wantHasMore || cursor != "" {
		t.Fatalf("trailer = truncated=%t dropped=%d has_more=%t next_cursor=%q, want truncated=true dropped>0 has_more=%t next_cursor empty:\n%s",
			truncated, dropped, hasMore, cursor, wantHasMore, out)
	}
	if wantCursor != "" && strings.Contains(out, "next_cursor="+wantCursor) {
		t.Fatalf("clipped body still advertises the server cursor %q:\n%s", wantCursor, out)
	}
}

// cliAssertModelReadable asserts the output contract: no ANSI, no raw JSON
// punctuation (one line per record), and no credential echo.
func cliAssertModelReadable(t *testing.T, out string) {
	t.Helper()
	if strings.Contains(out, "\x1b") {
		t.Fatalf("output contains ANSI escapes: %q", out)
	}
	if strings.Contains(out, "{") || strings.Contains(out, "}") {
		t.Fatalf("output looks like raw JSON: %q", out)
	}
	if strings.Contains(out, cliTestToken) {
		t.Fatalf("output leaked the token: %q", out)
	}
}

// ---- fixtures ----

func cliTestTime() time.Time {
	return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
}

func cliBoardFixture(t *testing.T) string {
	t.Helper()
	longTitle := strings.Repeat("A", 100)
	free := 3
	pass := true
	progressAt := cliTestTime().Add(2 * time.Minute)
	fixture := struct {
		board.View
		ProjectPaused    bool   `json:"project_paused"`
		ProjectPauseKind string `json:"project_pause_kind,omitempty"`
	}{
		View: board.View{
			GeneratedAt: cliTestTime(),
			// Counts are deliberately larger than the top-N lists so every
			// bounded list produces a limits row (open/stopped/done/frontier/
			// findings/notes), while waiting and running are not cut.
			Intents:  board.Counts{Total: 30, Pending: 12, Stopped: 2, Running: 1, Done: 17},
			Facts:    board.FactStats{Total: 5, WithEvidence: 2, Withdrawn: 1, Notes: 2},
			Evidence: 2,
			Runs:     board.RunCounts{Total: 2, Running: 1, Done: 1},
			Goals:    board.GoalStats{Total: 1, Open: []board.GoalItem{{ID: "g_1", Statement: "拿下管理员"}}},
			Capacity: &board.Capacity{Limit: 4, Running: 1, Free: &free},
			Coordination: &board.Coordination{
				Entities: []board.EntityOccupancy{{
					EntityRef: "host:10.0.0.5", Running: 1, RunningIntents: []string{"in_3"}, Facts: 2,
				}},
				EntityTotal:               2,
				Unreconciled:              []board.ActionReconcile{{ActionID: "a_1", IntentID: "in_1", Name: "probe", Status: board.ActionNoStateFact}},
				UnreconciledTotal:         1,
				RunningWithoutEntity:      []string{"in_0"},
				RunningWithoutEntityCount: 1,
			},
			RunAttention: []board.RunAttention{{
				Run: "r_1", IntentID: "in_3", Reasons: []string{"compactions"},
				Detail: "本会话已压缩 2 次（记忆有损）。可考虑换执行者接手或收口；不自动停止。",
			}},
			Progress: &board.ProgressStats{Activity: 4, Knowledge: 1, Acceptance: 1, At: &progressAt},
			Open: []board.Item{
				{ID: "in_1", Title: longTitle, Status: "pending", Attempts: 1, CreatedBy: "pt_in_peer", CreatedAt: cliTestTime()},
				{ID: "in_4", Title: "第二条开放意图", Status: "pending", Attempts: 1, CreatedAt: cliTestTime()},
			},
			Stopped: []board.Item{{ID: "in_2", Title: "\x1b[31m停止\x1b[0m意图", Status: "pending", Attempts: 2, CreatedAt: cliTestTime()}},
			Running: []board.Item{{
				ID: "in_3", Title: "在跑意图", Status: "running", Attempts: 1, CreatedAt: cliTestTime(),
				Pulse: &board.RunPulse{Run: "r_1", IdleSeconds: 42, Events: 17, DeclaredFacts: 1, LastKind: "tool_call", LastTool: "bash", LastText: "nmap -sV 10.0.0.5", OpenTools: 1, SessionActivity: "active"},
			}},
			Frontier: []board.FrontierItem{
				{
					ID: "in_1", Title: "开放意图", Status: "pending", Ready: true, Prerequisites: 1,
					CreatedBy: "pt_in_peer",
					Blocked:   []string{"f_9"}, PremiseChanged: []string{"f_8"},
					PremiseOutOfScope: []string{"f_7"}, LastStop: "completed", Declared: 2,
					EvalPass: &pass, EvalReason: "验收标准已满足", EvalRounds: 1,
				},
				// No evaluator verdict: eval_pass must be absent, not false.
				{ID: "in_4", Title: "未评估意图", Status: "pending", Ready: false, LastStop: "error"},
			},
			Done: []string{"已完成的旧意图"},
			RecentFindings: []board.Item{{
				ID: "f_1", Title: "ThinkPHP RCE", Summary: "命令执行",
				Kind: "vuln", Origin: "declared", Evidence: 2, IntentID: "in_1", CreatedAt: cliTestTime(),
			}},
			RecentNotes: []board.Item{{ID: "f_n", Title: "一条笔记", IntentID: "in_1", Tags: []string{"note"}}},
			Playbooks:   board.PlaybookStats{},
		},
		ProjectPaused: false,
	}
	b, err := json.Marshal(fixture)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func cliFocusFixture(t *testing.T) string {
	t.Helper()
	observedAt := cliTestTime()
	effectiveAt := cliTestTime().Add(24 * time.Hour)
	recordVersion := uint64(5)
	fixture := retrieval.FocusPage{
		Intent: "in_1",
		Layer:  "hot",
		Hot:    1,
		Cold:   2,
		Facts: []retrieval.FocusFact{{
			ID: "f_1", Kind: "vuln", Title: "ThinkPHP RCE", Summary: "入口已确认",
			Temperature: "hot", Reasons: []string{"required", "pinned"},
			ClaimVersion: 2, RecordVersion: &recordVersion, Query: "/api/facts/f_1",
			AppliesTo:  &model.FactScope{Kind: model.ScopeEndpoint, Value: "/admin"},
			ObservedAt: &observedAt, EffectiveAt: &effectiveAt,
		}},
		PageInfo: retrieval.PageInfo{
			HasMore: true, NextCursor: "cur-focus-1", Total: 3,
			Version: store.ReadVersion{Epoch: "ep", Seq: 7},
		},
	}
	b, err := json.Marshal(fixture)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func cliFactsFixture(t *testing.T) string {
	t.Helper()
	fixture := retrieval.FactPage{
		Facts: []model.Fact{{
			ID: "f_1", Kind: "vuln", IntentID: "in_1", Title: "ThinkPHP RCE",
			Summary: "命令执行", ClaimVersion: 2, DeclaredConfidence: "observed", Origin: "declared",
			EvidenceIDs: []string{"e_1"}, CreatedAt: cliTestTime(),
		}},
		PageInfo: retrieval.PageInfo{
			HasMore: true, NextCursor: "cur-facts-1", Total: 7,
			Version: store.ReadVersion{Epoch: "ep", Seq: 9},
		},
	}
	b, err := json.Marshal(fixture)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func cliFactFixture(id, title string) string {
	return fmt.Sprintf(`{"fact":{"id":%q,"kind":"vuln","intent_id":"in_1","title":%q,"summary":"s","declared_confidence":"observed","origin":"declared","evidence_ids":["e_1"],"withdrawn":false},"version":7,"reviews":[{"id":"rv_1","fact_id":%q,"verdict":"pass","claim_version":2,"verifier_run":"r_9","notes":"重跑一致","created_at":"2026-01-02T03:04:05Z"}]}`, id, title, id)
}

func cliChangesFixture(t *testing.T) string {
	t.Helper()
	fixture := retrieval.ChangePage{
		Changes: []store.Change{
			{
				Seq: 3, Transaction: "tx", Kind: "fact", ID: "f_1", Version: 2,
				Operation: "update", Fields: []string{"summary", "title"},
				Reason: "premise_lost:f_9", At: cliTestTime(),
			},
			// A create row with no transaction/fields/reason: those fields are
			// omitted rather than printed empty.
			{Seq: 4, Kind: "fact", ID: "f_2", Version: 1, Operation: "create", At: cliTestTime()},
		},
		NextCursor:    "cur-chg-1",
		HasMore:       true,
		HighWatermark: store.ReadVersion{Epoch: "ep", Seq: 5},
		Pending:       2,
	}
	b, err := json.Marshal(fixture)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// cliReadinessFixture covers the three premise shapes the CLI must render
// faithfully: a recorded premise with every optional field, a missing premise
// (claim_version is unknown and must be omitted, never printed as 0), and an
// out-of-scope premise (premise_out_of_scope=true, no review record).
const cliReadinessFixture = `{"intent_id":"in_1","target_entity_refs":["host:10.0.0.5"],` +
	`"premises":[` +
	`{"id":"f_1","title":"前提：入口可达","claim_version":3,"status":"recorded",` +
	`"observed_at":"2026-11-30 12:58","effective_at":"2026-11-30 13:00","integrity":"not_checked","evidence":1,` +
	`"entity_ref":"host:10.0.0.5","scope":"own","review_id":"rv_1","verifier_run":"r_9",` +
	`"notice":"来源 in_9 还没收口，按当前断言 v3 冻结；来源之后更正时会出现 premise_changed，按 id 重读"},` +
	`{"id":"f_missing","status":"missing","integrity":"unknown","reason":"挂载记录不存在"},` +
	`{"id":"f_other","title":"跨目标前提","claim_version":1,"status":"recorded","integrity":"none","evidence":0,` +
	`"observed_at":"2026-11-30 13:05","effective_at":"","entity_ref":"host:10.0.0.9","scope":"other",` +
	`"premise_out_of_scope":true}]}`

func cliReviewsFixture(t *testing.T) string {
	t.Helper()
	fixture := struct {
		Reviews []model.Review `json:"reviews"`
	}{Reviews: []model.Review{{
		ID: "rv_1", FactID: "f_1", Verdict: "pass", Notes: "重跑一致",
		ClaimVersion: 2, ClaimHash: "h", VerifierRun: "r_9", CreatedAt: cliTestTime(),
	}}}
	b, err := json.Marshal(fixture)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func cliFullRoutes(t *testing.T) map[string]string {
	t.Helper()
	return map[string]string{
		cliTestPath("/board"):                  cliBoardFixture(t),
		cliTestPath("/focus"):                  cliFocusFixture(t),
		cliTestPath("/facts"):                  cliFactsFixture(t),
		cliTestPath("/facts/f_1"):              cliFactFixture("f_1", "单个事实一"),
		cliTestPath("/facts/f_2"):              cliFactFixture("f_2", "单个事实二"),
		cliTestPath("/changes"):                cliChangesFixture(t),
		cliTestPath("/reviews"):                cliReviewsFixture(t),
		cliTestPath("/intents/in_1/readiness"): cliReadinessFixture,
	}
}

// The big fixtures below are one server page far larger than cliMaxBytes, so it
// is the CLI's display budget, not the server's page size, that cuts the body.
func cliBigFocusFixture(t *testing.T, hasMore bool, cursor string) string {
	t.Helper()
	facts := make([]retrieval.FocusFact, 0, 80)
	for i := 0; i < 80; i++ {
		facts = append(facts, retrieval.FocusFact{
			ID: fmt.Sprintf("f_%d", i), Kind: "vuln", Title: "大页焦点事实",
			Summary: strings.Repeat("焦", 300), Temperature: "cold",
			Reasons: []string{"required"}, ClaimVersion: 2,
		})
	}
	fixture := retrieval.FocusPage{
		Intent: "in_1", Layer: "cold", Cold: len(facts),
		Facts: facts,
		PageInfo: retrieval.PageInfo{
			HasMore: hasMore, NextCursor: cursor, Total: len(facts),
		},
	}
	b, err := json.Marshal(fixture)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func cliBigFactsFixture(t *testing.T, hasMore bool, cursor string) string {
	t.Helper()
	facts := make([]model.Fact, 0, 80)
	for i := 0; i < 80; i++ {
		facts = append(facts, model.Fact{
			ID: fmt.Sprintf("f_%d", i), Kind: "vuln", IntentID: "in_1",
			Title: strings.Repeat("题", 60), Summary: strings.Repeat("摘", 300),
			DeclaredConfidence: "observed", Origin: "declared",
			EvidenceIDs: []string{"e_1"}, CreatedAt: cliTestTime(),
		})
	}
	fixture := retrieval.FactPage{
		Facts: facts,
		PageInfo: retrieval.PageInfo{
			HasMore: hasMore, NextCursor: cursor, Total: len(facts),
		},
	}
	b, err := json.Marshal(fixture)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func cliBigChangesFixture(t *testing.T, hasMore bool, cursor string) string {
	t.Helper()
	changes := make([]store.Change, 0, 400)
	for i := 0; i < 400; i++ {
		changes = append(changes, store.Change{
			Seq: uint64(i + 1), Transaction: "tx", Kind: "fact",
			ID: fmt.Sprintf("f_%d", i), Version: uint64(i + 1),
			Operation: "update", At: cliTestTime(),
		})
	}
	fixture := retrieval.ChangePage{
		Changes: changes, NextCursor: cursor, HasMore: hasMore,
		HighWatermark: store.ReadVersion{Epoch: "ep", Seq: 500}, Pending: 400,
	}
	b, err := json.Marshal(fixture)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// ---- board ----

func TestCLIBoardFormatting(t *testing.T) {
	ts, srv := newCLITestServer(t, cliFullRoutes(t))
	out, errOut, code := runCLITest(t, srv, "board")
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, errOut)
	}
	cliAssertTrailer(t, out, false, "")
	cliAssertModelReadable(t, out)
	for _, want := range []string{
		"type=project\tpaused=false\tpause_kind=\tgenerated_at=2026-01-02T03:04:05Z",
		"type=counts\tscope=intents\ttotal=30\tpending=12\tstopped=2\trunning=1\twaiting=0\tdone=17\tparked=0",
		"type=counts\tscope=facts\ttotal=5\twithdrawn=1\twith_evidence=2\tnotes=2",
		"type=counts\tscope=runs\ttotal=2\trunning=1",
		"type=counts\tscope=goals\ttotal=1\tmet=0\tclosed=0\topen=1\tneeds_review=0",
		// Bounded readings come before the lists.
		"type=capacity\tlimit=4\trunning=1\tfree=3",
		"type=coordination\tentities=1\tentity_total=2\tunreconciled=1\tunreconciled_total=1\trunning_without_entity=1",
		"type=coordination_entity\tentity=host:10.0.0.5\trunning=1\tintents=in_3\tfacts=2",
		"type=run_attention\trun=r_1\tintent=in_3\treasons=compactions\tdetail=本会话已压缩 2 次（记忆有损）。可考虑换执行者接手或收口；不自动停止。",
		"type=progress\tactivity=4\tknowledge=1\tacceptance=1\tat=2026-01-02T03:06:05Z",
		// Only cut lists get a limits row: waiting (0/0) and running (1/1)
		// are complete, so they are absent; the rest name their ledger total.
		"type=limits\tlist=open\tshown=2\ttotal=10\tcut=true",
		"type=limits\tlist=stopped\tshown=1\ttotal=2\tcut=true",
		"type=limits\tlist=done\tshown=1\ttotal=17\tcut=true",
		"type=limits\tlist=frontier\tshown=2\ttotal=12\tcut=true",
		"type=limits\tlist=findings\tshown=1\ttotal=3\tcut=true",
		"type=limits\tlist=notes\tshown=1\ttotal=2\tcut=true",
		"type=intent\tstatus=open\tid=in_1",
		"type=intent\tstatus=open\tid=in_4",
		"type=intent\tstatus=stopped\tid=in_2",
		"type=intent\tstatus=running\tid=in_3",
		"type=pulse\tintent=in_3\tidle_seconds=42\tevents=17",
		"open_tools=1",
		// The child-session state rides the pulse: a reader of the CLI board
		// sees that the run has a subagent turn open, not only that it waits.
		"session_activity=active",
		"type=fact\tid=f_1\tkind=vuln\torigin=declared",
		"type=note\tid=f_n\tintent=in_1\ttitle=一条笔记\ttags=note",
		// Frontier: the cross-target premise, the evaluator verdict, the last
		// stop and the declared-fact count all ride the row.
		"type=frontier\tid=in_1\ttitle=开放意图\tstatus=pending\tready=true\tprerequisites=1\tno_premise=false\tblocked=f_9\tpremise_changed=f_8\tpremise_out_of_scope=f_7\teval_pass=true\teval_reason=验收标准已满足\tlast_stop=completed\tdeclared=2",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("board output missing %q:\n%s", want, out)
		}
	}
	// A frontier row with no evaluator verdict omits eval_pass instead of
	// claiming "not passed"; last_stop and declared still print.
	unjudged := cliFindLine(t, out, "type=frontier\tid=in_4")
	if cliHasField(unjudged, "eval_pass") {
		t.Fatalf("unjudged frontier row invented eval_pass: %q", unjudged)
	}
	if !strings.Contains(unjudged, "last_stop=error") || !strings.Contains(unjudged, "declared=0") {
		t.Fatalf("unjudged frontier row lost last_stop/declared: %q", unjudged)
	}
	// Uncut lists never get a limits row.
	for _, uncut := range []string{"list=waiting", "list=running"} {
		if strings.Contains(out, "type=limits\t"+uncut) {
			t.Fatalf("uncut list %q got a limits row:\n%s", uncut, out)
		}
	}
	// The cut sentences are ordered by list, and the readings/limits precede
	// the first list row (a goal here).
	var limits []string
	for _, line := range cliFindLines(out, "type=limits\t") {
		limits = append(limits, cliFieldValue(line, "list"))
	}
	if got, want := strings.Join(limits, ","), "open,stopped,done,frontier,findings,notes"; got != want {
		t.Fatalf("limits order = %q, want %q", got, want)
	}
	firstList := cliLineIndex(t, out, "type=goal\t")
	for _, prefix := range []string{"type=capacity\t", "type=coordination\t", "type=coordination_entity\t", "type=run_attention\t", "type=progress\t", "type=limits\t"} {
		if idx := cliLineIndex(t, out, prefix); idx > firstList {
			t.Fatalf("%s row at line %d came after the first list row at line %d:\n%s", prefix, idx, firstList, out)
		}
	}
	// limits is the server's top-N bound; it must not be confused with the
	// writer's display truncation.
	if truncated, dropped, _, _ := cliTrailer(t, out); truncated || dropped != 0 {
		t.Fatalf("limits rows set display truncation: truncated=%t dropped=%d:\n%s", truncated, dropped, out)
	}
	// Every field is clipped to 80 runes inclusive of the ellipsis.
	openLine := cliFindLine(t, out, "type=intent\tstatus=open")
	if got := cliFieldValue(openLine, "title"); utf8.RuneCountInString(got) > cliFieldRunes {
		t.Fatalf("title field = %d runes, want <= %d: %q", utf8.RuneCountInString(got), cliFieldRunes, got)
	}
	if got := cliFieldValue(openLine, "created_by_participant_id"); got != "pt_in_peer" {
		t.Fatalf("open intent creator = %q, want pt_in_peer: %q", got, openLine)
	}
	frontierLine := cliFindLine(t, out, "type=frontier\tid=in_1")
	if got := cliFieldValue(frontierLine, "created_by_participant_id"); got != "pt_in_peer" {
		t.Fatalf("frontier creator = %q, want pt_in_peer: %q", got, frontierLine)
	}
	// The ANSI sequence copied into a title is stripped but the text stays.
	heldLine := cliFindLine(t, out, "type=intent\tstatus=stopped")
	if !strings.Contains(heldLine, "停止意图") {
		t.Fatalf("cleaned title lost its text: %q", heldLine)
	}
	requests := ts.snapshot()
	if len(requests) != 1 || requests[0].path != cliTestPath("/board") {
		t.Fatalf("requests = %+v, want exactly one board read", requests)
	}
	if requests[0].auth != "Bearer "+cliTestToken {
		t.Fatalf("Authorization = %q", requests[0].auth)
	}
}

// A minimal board fixture for tests that only need one reading or frontier
// shape. It lets a test leave Capacity/Coordination/Progress nil and prove the
// omitted readings stay absent.
func cliBoardJSON(t *testing.T, view board.View) string {
	t.Helper()
	b, err := json.Marshal(struct {
		board.View
		ProjectPaused bool `json:"project_paused"`
	}{View: view})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestCLIBoardCapacityWithoutFreeAndUnjudgedFrontier pins the honest absent
// cases: an uncapped project omits capacity.free (it must not print 0 or an
// empty free= that reads like no slot), absent readings print no rows, and a
// long evaluator reason is clipped to the 80-rune label budget while an
// unjudged direction still omits eval_pass.
func TestCLIBoardCapacityWithoutFreeAndUnjudgedFrontier(t *testing.T) {
	longReason := strings.Repeat("评", 100)
	view := board.View{
		GeneratedAt: cliTestTime(),
		Capacity:    &board.Capacity{Limit: 0, Running: 2},
		Frontier: []board.FrontierItem{{
			ID: "in_1", Title: "未评估意图", Status: "pending", Ready: true,
			LastStop: "error", EvalReason: longReason,
		}},
	}
	_, srv := newCLITestServer(t, map[string]string{cliTestPath("/board"): cliBoardJSON(t, view)})
	out, errOut, code := runCLITest(t, srv, "board")
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, errOut)
	}
	capLine := cliFindLine(t, out, "type=capacity\t")
	if capLine != "type=capacity\tlimit=0\trunning=2" {
		t.Fatalf("uncapped capacity row = %q, want limit/running only (free omitted)", capLine)
	}
	for _, absent := range []string{"type=coordination\t", "type=coordination_entity\t", "type=run_attention\t", "type=progress\t", "type=limits\t"} {
		if strings.Contains(out, absent) {
			t.Fatalf("absent reading %q printed a row:\n%s", absent, out)
		}
	}
	line := cliFindLine(t, out, "type=frontier\tid=in_1")
	if cliHasField(line, "eval_pass") {
		t.Fatalf("frontier without a verdict printed eval_pass: %q", line)
	}
	if got := cliFieldValue(line, "eval_reason"); utf8.RuneCountInString(got) > cliFieldRunes {
		t.Fatalf("eval_reason = %d runes, want <= %d: %q", utf8.RuneCountInString(got), cliFieldRunes, got)
	}
	if !strings.Contains(line, "declared=0") {
		t.Fatalf("frontier row lost declared: %q", line)
	}
}

// cliGoalItems builds a compact bounded goal list for board fixtures.
func cliGoalItems(prefix string, n int) []board.GoalItem {
	items := make([]board.GoalItem, 0, n)
	for i := 0; i < n; i++ {
		items = append(items, board.GoalItem{ID: fmt.Sprintf("%s_%02d", prefix, i), Statement: fmt.Sprintf("目标 %02d", i)})
	}
	return items
}

// The goal lists are capped at the server's top-N (20), so their lengths are
// not the ledger counts. Before this fix the CLI printed open=len(Open) and
// needs_review=len(NeedsReview), hiding a 25-goal backlog as 20 with no
// limits row, and never printed closed. The counts must come from the true
// ledger totals (open = total - met - closed, needs_review = the real stale
// receipt count) while the lists keep their bounded rows; both cut lists then
// report shown/total/cut under the digest's list names.
func TestCLIBoardGoalCountsReportTrueTotalsAndLimits(t *testing.T) {
	view := board.View{
		GeneratedAt: cliTestTime(),
		Goals: board.GoalStats{
			Total: 56, Met: 29, Closed: 2, NeedsReviewTotal: 25,
			Open:        cliGoalItems("g_open", 20),
			NeedsReview: cliGoalItems("g_review", 20),
		},
	}
	_, srv := newCLITestServer(t, map[string]string{cliTestPath("/board"): cliBoardJSON(t, view)})
	out, errOut, code := runCLITest(t, srv, "board")
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, errOut)
	}
	// The fixture fits under the display budget: limits is the server's top-N,
	// never a display clip.
	cliAssertTrailer(t, out, false, "")
	cliAssertModelReadable(t, out)
	goals := cliFindLine(t, out, "type=counts\tscope=goals")
	want := "type=counts\tscope=goals\ttotal=56\tmet=29\tclosed=2\topen=25\tneeds_review=25"
	if goals != want {
		t.Fatalf("goal counts row = %q, want %q", goals, want)
	}
	// Both goal lists are still the bounded 20 rows; the limits rows carry the
	// ledger totals and the true open count derived from total-met-closed.
	openLimit := cliFindLine(t, out, "type=limits\tlist=goals.open")
	if openLimit != "type=limits\tlist=goals.open\tshown=20\ttotal=25\tcut=true" {
		t.Fatalf("goals.open limit = %q, want shown=20 total=25 cut=true", openLimit)
	}
	reviewLimit := cliFindLine(t, out, "type=limits\tlist=goals.needs_review")
	if reviewLimit != "type=limits\tlist=goals.needs_review\tshown=20\ttotal=25\tcut=true" {
		t.Fatalf("goals.needs_review limit = %q, want shown=20 total=25 cut=true", reviewLimit)
	}
	if strings.Contains(out, "type=limits\tlist=open\tshown=20\ttotal=25") {
		t.Fatalf("goal limit reused the intent list name open:\n%s", out)
	}
	// The limit rows are in the same order as the goal lists and each list
	// still renders its bounded rows (20 + 20), not the ledger total.
	if got := len(cliFindLines(out, "type=goal\t")); got != 40 {
		t.Fatalf("goal rows = %d, want 20 open + 20 needs_review", got)
	}
	if openIdx, reviewIdx := cliLineIndex(t, out, "type=limits\tlist=goals.open"), cliLineIndex(t, out, "type=limits\tlist=goals.needs_review"); openIdx > reviewIdx {
		t.Fatalf("goals.open limit at line %d came after goals.needs_review at %d", openIdx, reviewIdx)
	}

	// Boundary: exactly at the cap (shown == total) is not a cut and gets no
	// limits row; the true counts are still printed.
	t.Run("exactly at cap", func(t *testing.T) {
		atCap := board.View{
			GeneratedAt: cliTestTime(),
			Goals: board.GoalStats{
				Total: 42, Met: 20, Closed: 2, NeedsReviewTotal: 20,
				Open:        cliGoalItems("g_open", 20),
				NeedsReview: cliGoalItems("g_review", 20),
			},
		}
		_, srv := newCLITestServer(t, map[string]string{cliTestPath("/board"): cliBoardJSON(t, atCap)})
		out, errOut, code := runCLITest(t, srv, "board")
		if code != 0 {
			t.Fatalf("exit = %d, stderr = %s", code, errOut)
		}
		cliAssertTrailer(t, out, false, "")
		if strings.Contains(out, "type=limits\t") {
			t.Fatalf("a list exactly at the cap was marked cut:\n%s", out)
		}
		if got, want := cliFindLine(t, out, "type=counts\tscope=goals"), "type=counts\tscope=goals\ttotal=42\tmet=20\tclosed=2\topen=20\tneeds_review=20"; got != want {
			t.Fatalf("at-cap goal counts = %q, want %q", got, want)
		}
	})
}

// ---- focus ----

func TestCLIFocusLayerAndCursor(t *testing.T) {
	ts, srv := newCLITestServer(t, cliFullRoutes(t))
	out, errOut, code := runCLITest(t, srv, "focus", "--intent", "in_1", "--layer", "hot")
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, errOut)
	}
	cliAssertTrailer(t, out, true, "cur-focus-1")
	cliAssertModelReadable(t, out)
	for _, want := range []string{
		"type=counts\tscope=focus\tintent=in_1\tlayer=hot\thot=1\twarm=0\tcold=2\ttotal=3\tepoch=ep\tseq=7",
		"type=fact\tscope=focus\tid=f_1\tkind=vuln\twithdrawn=false\tmissing=false\ttemperature=hot\treasons=required,pinned\tclaim_version=2\trecord_version=5\ttitle=ThinkPHP RCE\tsummary=入口已确认\tapplies_to=endpoint:/admin\tobserved_at=2026-01-02T03:04:05Z\teffective_at=2026-01-03T03:04:05Z",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("focus output missing %q:\n%s", want, out)
		}
	}
	req := ts.snapshot()[0]
	if !strings.Contains(req.query, "intent=in_1") || !strings.Contains(req.query, "layer=hot") || !strings.Contains(req.query, "limit=10") {
		t.Fatalf("query = %q", req.query)
	}
	// SAKER_SELF fills in the intent when --intent is omitted, and an omitted
	// layer sends no layer parameter (server default = focus layer).
	out, _, code = runCLITest(t, srv, "focus")
	if code != 0 || !strings.Contains(out, "intent=in_1") {
		t.Fatalf("SAKER_SELF fallback broken: code=%d out=%q", code, out)
	}
	if got := ts.snapshot()[1].query; strings.Contains(got, "layer=") {
		t.Fatalf("omitted --layer sent a layer parameter: %q", got)
	}
	// --layer focus is accepted and forwarded; it is the same bounded layer as
	// the omitted default (hot + warm), with cold as the explicit continuation.
	out, errOut, code = runCLITest(t, srv, "focus", "--intent", "in_1", "--layer", "focus")
	if code != 0 {
		t.Fatalf("--layer focus exit = %d, stderr = %s", code, errOut)
	}
	if got := ts.snapshot()[2].query; !strings.Contains(got, "layer=focus") {
		t.Fatalf("--layer focus query = %q, want layer=focus", got)
	}
	// An unknown layer is a usage error, never a silent "all".
	_, errOut, code = runCLITest(t, srv, "focus", "--intent", "in_1", "--layer", "warmm")
	if code != 2 || !strings.Contains(errOut, "error=invalid_args") {
		t.Fatalf("bad layer: code=%d stderr=%q", code, errOut)
	}
}

// TestCLIFocusWithheldAndSummaryRows pins the focus row contract: a withheld
// row carries only identity/state/heat/reasons plus why the content is absent
// (no title, summary, claim_version, scope or times), missing and withheld can
// appear together, a visible row omits claim_version when unknown and marks
// summary_truncated only when the summary was really clipped, and times/scope
// are emitted only when present.
func TestCLIFocusWithheldAndSummaryRows(t *testing.T) {
	observedAt := cliTestTime()
	effectiveAt := cliTestTime().Add(24 * time.Hour)
	plainRecord, longRecord, projRecord := uint64(2), uint64(9), uint64(5)
	page := retrieval.FocusPage{
		Intent: "in_1", Layer: "focus", Hot: 3, Warm: 1, Cold: 1,
		Facts: []retrieval.FocusFact{
			{
				ID: "f_plain", Kind: "vuln", Title: "可见行", Summary: "短摘要…",
				Temperature: "hot", Reasons: []string{"required"},
				RecordVersion: &plainRecord, Query: "/api/facts/f_plain",
			},
			{
				ID: "f_long", Kind: "vuln", Title: "长摘要行", Summary: strings.Repeat("长", 450),
				Temperature: "warm", Reasons: []string{"same_recorded_entity"},
				ClaimVersion: 3, RecordVersion: &longRecord, SummaryTruncated: true, Query: "/api/facts/f_long",
				AppliesTo:  &model.FactScope{Kind: model.ScopeHost, Value: "10.0.0.5"},
				ObservedAt: &observedAt, EffectiveAt: &effectiveAt,
			},
			{
				// The projection clipped the summary to its 240-rune index
				// budget even though the row itself is short for the CLI.
				ID: "f_proj", Kind: "vuln", Title: "投影已裁", Summary: "投影摘要…",
				Temperature: "warm", Reasons: []string{"reference"},
				ClaimVersion: 0, RecordVersion: &projRecord, SummaryTruncated: true, Query: "/api/facts/f_proj",
			},
			{
				ID: "f_missing", Kind: "host", Missing: true,
				Temperature: "hot", Reasons: []string{"required"},
				Withheld: &model.FactWithheld{Reason: model.WithheldMissing, Note: retrieval.FocusWithheldNoteMissing},
				Query:    "/api/facts/f_missing",
			},
			{
				ID: "f_withdrawn", Kind: "vuln", Withdrawn: true,
				Temperature: "cold", Reasons: []string{},
				Withheld: &model.FactWithheld{Reason: model.WithheldWithdrawn, Note: retrieval.FocusWithheldNoteWithdrawn},
				Query:    "/api/facts/f_withdrawn",
			},
		},
		PageInfo: retrieval.PageInfo{Total: 5, Version: store.ReadVersion{Epoch: "ep", Seq: 11}},
	}
	b, err := json.Marshal(page)
	if err != nil {
		t.Fatal(err)
	}
	_, srv := newCLITestServer(t, map[string]string{cliTestPath("/focus"): string(b)})
	out, errOut, code := runCLITest(t, srv, "focus", "--intent", "in_1", "--layer", "focus")
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, errOut)
	}
	cliAssertTrailer(t, out, false, "")
	cliAssertModelReadable(t, out)
	if !strings.Contains(out, "type=counts\tscope=focus\tintent=in_1\tlayer=focus\thot=3\twarm=1\tcold=1\ttotal=5\tepoch=ep\tseq=11") {
		t.Fatalf("focus counts line:\n%s", out)
	}

	// Visible row with unknown claim version: no claim_version=0, no
	// summary_truncated (a short summary ending in "…" was not clipped here),
	// no applies_to/times.
	plain := cliFindLine(t, out, "type=fact\tscope=focus\tid=f_plain")
	if cliHasField(plain, "claim_version") {
		t.Fatalf("visible row with unknown claim version printed claim_version: %q", plain)
	}
	if cliHasField(plain, "summary_truncated") {
		t.Fatalf("unclipped summary was marked truncated: %q", plain)
	}
	for _, absent := range []string{"applies_to", "observed_at", "effective_at", "withheld"} {
		if cliHasField(plain, absent) {
			t.Fatalf("visible row invented %s: %q", absent, plain)
		}
	}
	if got := cliFieldValue(plain, "record_version"); got != "2" {
		t.Fatalf("plain row record_version = %q, want 2: %q", got, plain)
	}

	// The fixture bypasses the 240-rune Focus projection to pin the CLI's
	// defensive 400-rune prose cap; claim/record versions (two separate
	// counters), scope and RFC3339 times are present. The real projection's
	// 240-rune cap is covered end-to-end by
	// TestCLIFocusRealProjectionClipsSummaryAt240 and the API focus test.
	long := cliFindLine(t, out, "type=fact\tscope=focus\tid=f_long")
	if got := cliFieldValue(long, "summary"); utf8.RuneCountInString(got) != cliTextRunes {
		t.Fatalf("long summary = %d runes, want %d: %q", utf8.RuneCountInString(got), cliTextRunes, got)
	}
	for _, want := range []string{
		"claim_version=3", "record_version=9", "summary_truncated=true", "applies_to=host:10.0.0.5",
		"observed_at=2026-01-02T03:04:05Z", "effective_at=2026-01-03T03:04:05Z",
	} {
		if !strings.Contains(long, want) {
			t.Fatalf("long row missing %q: %q", want, long)
		}
	}

	// The projection's own truncation flag is carried even for a short summary,
	// and claim_version stays omitted when 0.
	proj := cliFindLine(t, out, "type=fact\tscope=focus\tid=f_proj")
	if !strings.Contains(proj, "summary_truncated=true") {
		t.Fatalf("projection-truncated summary lost its flag: %q", proj)
	}
	if cliHasField(proj, "claim_version") {
		t.Fatalf("unknown claim version printed on f_proj: %q", proj)
	}
	if got := cliFieldValue(proj, "record_version"); got != "5" {
		t.Fatalf("projection-truncated row lost record_version: %q", proj)
	}

	// Withheld rows: identity/state/heat/reasons + withheld reason/note only.
	missing := cliFindLine(t, out, "type=fact\tscope=focus\tid=f_missing")
	for _, want := range []string{
		"withdrawn=false", "missing=true", "temperature=hot", "reasons=required",
		"withheld=true", "withheld_reason=missing", "withheld_note=" + retrieval.FocusWithheldNoteMissing,
	} {
		if !strings.Contains(missing, want) {
			t.Fatalf("missing row missing %q: %q", want, missing)
		}
	}
	withdrawn := cliFindLine(t, out, "type=fact\tscope=focus\tid=f_withdrawn")
	for _, want := range []string{
		"withdrawn=true", "missing=false", "temperature=cold", "withheld=true",
		"withheld_reason=withdrawn", "withheld_note=" + retrieval.FocusWithheldNoteWithdrawn,
	} {
		if !strings.Contains(withdrawn, want) {
			t.Fatalf("withdrawn row missing %q: %q", want, withdrawn)
		}
	}
	for name, line := range map[string]string{"missing": missing, "withdrawn": withdrawn} {
		for _, absent := range []string{"title", "summary", "claim_version", "record_version", "summary_truncated", "applies_to", "observed_at", "effective_at"} {
			if cliHasField(line, absent) {
				t.Fatalf("withheld row %s leaked %s: %q", name, absent, line)
			}
		}
	}
}

// The focus cursor is not decoration: without this flag the cursor printed by
// saker focus could not be consumed at all. wake carries the focus page's
// pagination in its trailer instead of a focus_page row.
func TestCLIFocusCursorAndLimit(t *testing.T) {
	ts, srv := newCLITestServer(t, cliFullRoutes(t))
	out, errOut, code := runCLITest(t, srv, "focus", "--intent", "in_1", "--cursor", "cur-focus-1", "--limit", "3")
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, errOut)
	}
	if !strings.Contains(out, "type=focus_page	intent=in_1	has_more=true	next_cursor=cur-focus-1") {
		t.Fatalf("focus page line missing:\n%s", out)
	}
	q := ts.snapshot()[0].query
	for _, want := range []string{"intent=in_1", "cursor=cur-focus-1", "limit=3"} {
		if !strings.Contains(q, want) {
			t.Fatalf("query %q missing %q", q, want)
		}
	}
}

// An executor reads its own mailbox, not the operator's whole-project message
// view; the after/box cursor is what makes an inbox read incremental.

// ---- facts ----

func TestCLIFactsQuery(t *testing.T) {
	ts, srv := newCLITestServer(t, cliFullRoutes(t))
	out, errOut, code := runCLITest(t, srv, "facts",
		"--q", "thinkphp", "--kind", "vuln", "--intent", "in_1", "--limit", "5")
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, errOut)
	}
	cliAssertTrailer(t, out, true, "cur-facts-1")
	cliAssertModelReadable(t, out)
	// The page row is the first line and echoes the filters and the snapshot
	// the rows were read at.
	lines := cliLines(out)
	if lines[0] != "type=page\tscope=facts\tq=thinkphp\tkind=vuln\tintent=in_1\ttotal=7\tepoch=ep\tseq=9" {
		t.Fatalf("first line = %q, want the facts page row:\n%s", lines[0], out)
	}
	if !strings.Contains(out, "type=fact\tid=f_1\tkind=vuln\twithdrawn=false\tintent=in_1\torigin=declared\tdeclared_confidence=observed\tconfidence_state=legacy_unrecorded\tproof=\tproof_state=not_recorded\tevidence=1\tclaim_version=2\ttitle=ThinkPHP RCE\tsummary=命令执行") {
		t.Fatalf("facts output:\n%s", out)
	}
	req := ts.snapshot()[0]
	for _, want := range []string{"q=thinkphp", "kind=vuln", "intent=in_1", "limit=5"} {
		if !strings.Contains(req.query, want) {
			t.Fatalf("query %q missing %q", req.query, want)
		}
	}
}

// A zero-result list read still prints its page row: "read, matched nothing" is
// a different statement from "the read failed", and the model needs to tell
// them apart. The trailer stays complete and non-truncated.
func TestCLIFactsZeroResultStillPrintsPage(t *testing.T) {
	page := retrieval.FactPage{
		Facts: []model.Fact{},
		PageInfo: retrieval.PageInfo{
			HasMore: false, Total: 0,
			Version: store.ReadVersion{Epoch: "ep", Seq: 3},
		},
	}
	b, err := json.Marshal(page)
	if err != nil {
		t.Fatal(err)
	}
	_, srv := newCLITestServer(t, map[string]string{cliTestPath("/facts"): string(b)})
	out, errOut, code := runCLITest(t, srv, "facts", "--q", "nope", "--kind", "host", "--intent", "in_9")
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, errOut)
	}
	cliAssertTrailer(t, out, false, "")
	cliAssertModelReadable(t, out)
	lines := cliLines(out)
	if lines[0] != "type=page\tscope=facts\tq=nope\tkind=host\tintent=in_9\ttotal=0\tepoch=ep\tseq=3" {
		t.Fatalf("first line = %q, want the zero-result page row:\n%s", lines[0], out)
	}
	if strings.Contains(out, "type=fact\t") {
		t.Fatalf("zero-result page printed fact rows:\n%s", out)
	}
}

// summary_truncated is an actual-clip signal, not an "ends with …" heuristic:
// a summary of exactly 80 runes is not clipped, 81 runes is, an author's own
// ellipsis is not, and a withheld row keeps its withheld identity record with
// no summary fields. Boundary: the clip is on the cleaned summary and the
// flag appears only when the printed summary lost content.
func TestCLIFactsSummaryTruncated(t *testing.T) {
	retractedAt := cliTestTime()
	page := retrieval.FactPage{
		Facts: []model.Fact{
			{ID: "f_exact80", Kind: "vuln", Summary: strings.Repeat("甲", 80), ClaimVersion: 1},
			{ID: "f_long81", Kind: "vuln", Summary: strings.Repeat("乙", 81), ClaimVersion: 1},
			{ID: "f_author_ellipsis", Kind: "vuln", Summary: "作者自带…", ClaimVersion: 1},
			{ID: "f_withdrawn", Kind: "vuln", RetractedAt: &retractedAt, ClaimVersion: 1,
				Withheld: &model.FactWithheld{Reason: model.WithheldWithdrawn, Note: "本次读取未展示正文：该记录已撤回"}},
		},
		PageInfo: retrieval.PageInfo{Total: 4, Version: store.ReadVersion{Epoch: "ep", Seq: 4}},
	}
	b, err := json.Marshal(page)
	if err != nil {
		t.Fatal(err)
	}
	_, srv := newCLITestServer(t, map[string]string{cliTestPath("/facts"): string(b)})
	out, errOut, code := runCLITest(t, srv, "facts")
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, errOut)
	}
	cliAssertTrailer(t, out, false, "")
	cliAssertModelReadable(t, out)

	exact := cliFindLine(t, out, "type=fact\tid=f_exact80")
	if cliHasField(exact, "summary_truncated") {
		t.Fatalf("exactly-80-rune summary was marked truncated: %q", exact)
	}
	if got := cliFieldValue(exact, "summary"); utf8.RuneCountInString(got) != cliFieldRunes {
		t.Fatalf("exact summary = %d runes, want %d: %q", utf8.RuneCountInString(got), cliFieldRunes, got)
	}
	long := cliFindLine(t, out, "type=fact\tid=f_long81")
	if !strings.Contains(long, "summary_truncated=true") {
		t.Fatalf("81-rune summary lost summary_truncated: %q", long)
	}
	if got := cliFieldValue(long, "summary"); utf8.RuneCountInString(got) != cliFieldRunes {
		t.Fatalf("clipped summary = %d runes, want %d: %q", utf8.RuneCountInString(got), cliFieldRunes, got)
	}
	ellipsis := cliFindLine(t, out, "type=fact\tid=f_author_ellipsis")
	if cliHasField(ellipsis, "summary_truncated") {
		t.Fatalf("author ellipsis was marked truncated: %q", ellipsis)
	}
	withheld := cliFindLine(t, out, "type=fact\tid=f_withdrawn")
	for _, want := range []string{"withheld=true", "withheld_reason=withdrawn", "withdrawn=true"} {
		if !strings.Contains(withheld, want) {
			t.Fatalf("withheld facts row missing %q: %q", want, withheld)
		}
	}
	for _, absent := range []string{"claim_version", "summary", "summary_truncated", "title", "evidence", "pending_evidence"} {
		if cliHasField(withheld, absent) {
			t.Fatalf("withheld facts row leaked %s: %q", absent, withheld)
		}
	}
}

// PendingEvidence is the whole declared path set, not the unregistered subset.
// The CLI reads current projections (evidence/declared_evidence/
// evidence_incomplete/evidence_note, no pending_evidence) and still decodes the
// old raw pending_evidence wire shape. It prints the registered count, the
// declared original count, the incomplete marker/note, and never the declared
// paths or a pending count. A withheld row stays a placeholder even when the
// wire row carries old body fields or a declared path set.
func TestCLIFactsDeclaredEvidenceVisibility(t *testing.T) {
	pending := map[string]any{
		"id": "f_pending", "kind": "vuln", "intent_id": "in_1", "claim_version": 1,
		"evidence": 0, "declared_evidence": 2,
		"declared_evidence_paths": []string{"raw/secret-proof.txt", "raw/second.txt"},
		"evidence_incomplete":     true,
		"evidence_note":           "已登记 0 份；声明原件 2 份，可能尚未收口或保全未成功；具体未登记项账本未记录，无法确定。",
	}
	mixed := map[string]any{
		"id": "f_mixed", "kind": "vuln", "intent_id": "in_1", "claim_version": 2,
		"evidence": 2, "declared_evidence": 3,
		"declared_evidence_paths": []string{"raw/more.txt", "raw/a.txt", "raw/b.txt"},
		"evidence_incomplete":     true,
		"evidence_note":           "已登记 2 份；声明原件 3 份，未完整保全；声明路径（其中可能已有登记项）；具体未登记项账本未记录，无法确定。",
		"evidence_ids":            []string{"e_1", "e_2"},
	}
	settled := map[string]any{
		"id": "f_settled", "kind": "vuln", "intent_id": "in_1", "claim_version": 3,
		"evidence": 1, "evidence_ids": []string{"e_1"},
	}
	plain := map[string]any{
		"id": "f_plain", "kind": "vuln", "intent_id": "in_1", "claim_version": 4,
		"evidence": 0,
	}
	// Old wire shape: only the raw stored pending_evidence path set. It must
	// still decode, with the same declared-evidence readout and no old sentence.
	legacy := map[string]any{
		"id": "f_legacy", "kind": "vuln", "intent_id": "in_1", "claim_version": 5,
		"pending_evidence": []string{"raw/legacy.txt"},
	}
	withheld := map[string]any{
		"id": "f_withdrawn", "kind": "vuln",
		"title": "OLD-TITLE", "summary": "OLD-SUMMARY", "doc": "OLD-DOC",
		"evidence_ids":     []string{"e_old"},
		"pending_evidence": []string{"raw/old.txt"},
		"retracted_at":     "2026-01-02T03:04:05Z",
		"withheld":         map[string]any{"reason": model.WithheldWithdrawn, "note": "本次读取未展示正文：该记录已撤回"},
	}
	payload, err := json.Marshal(map[string]any{
		"facts":            []any{pending, mixed, settled, plain, legacy, withheld},
		"total":            6,
		"snapshot_version": map[string]any{"epoch": "ep", "seq": 6},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, srv := newCLITestServer(t, map[string]string{cliTestPath("/facts"): string(payload)})
	out, errOut, code := runCLITest(t, srv, "facts")
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, errOut)
	}
	cliAssertTrailer(t, out, false, "")
	cliAssertModelReadable(t, out)

	pendingRow := cliFindLine(t, out, "type=fact\tid=f_pending")
	if got := cliFieldValue(pendingRow, "evidence"); got != "0" {
		t.Fatalf("pending-only fact evidence = %q, want 0 (pending is not evidence)", got)
	}
	if got := cliFieldValue(pendingRow, "declared_evidence"); got != "2" {
		t.Fatalf("pending-only fact declared_evidence = %q, want 2: %q", got, pendingRow)
	}
	if cliFieldValue(pendingRow, "evidence_incomplete") != "true" ||
		!strings.Contains(cliFieldValue(pendingRow, "evidence_note"), "可能尚未收口或保全未成功") ||
		cliHasField(pendingRow, "pending_evidence") {
		t.Fatalf("pending-only fact readout wrong: %q", pendingRow)
	}
	mixedRow := cliFindLine(t, out, "type=fact\tid=f_mixed")
	if cliFieldValue(mixedRow, "evidence") != "2" || cliFieldValue(mixedRow, "declared_evidence") != "3" ||
		cliFieldValue(mixedRow, "evidence_incomplete") != "true" ||
		!strings.Contains(cliFieldValue(mixedRow, "evidence_note"), "未完整保全") ||
		cliHasField(mixedRow, "pending_evidence") {
		t.Fatalf("partially preserved row = %q, want evidence=2 declared_evidence=3 + incomplete", mixedRow)
	}
	settledRow := cliFindLine(t, out, "type=fact\tid=f_settled")
	if cliFieldValue(settledRow, "evidence") != "1" || cliHasField(settledRow, "pending_evidence") ||
		cliHasField(settledRow, "declared_evidence") || cliHasField(settledRow, "evidence_incomplete") ||
		cliHasField(settledRow, "evidence_note") {
		t.Fatalf("settled row = %q, want evidence=1 and no declared/incomplete fields", settledRow)
	}
	plainRow := cliFindLine(t, out, "type=fact\tid=f_plain")
	if cliFieldValue(plainRow, "evidence") != "0" || cliHasField(plainRow, "declared_evidence") ||
		cliHasField(plainRow, "evidence_incomplete") {
		t.Fatalf("no-evidence row = %q", plainRow)
	}
	legacyRow := cliFindLine(t, out, "type=fact\tid=f_legacy")
	if cliFieldValue(legacyRow, "evidence") != "0" || cliFieldValue(legacyRow, "declared_evidence") != "1" ||
		cliFieldValue(legacyRow, "evidence_incomplete") != "true" ||
		!strings.Contains(cliFieldValue(legacyRow, "evidence_note"), "可能尚未收口或保全未成功") {
		t.Fatalf("legacy pending wire row = %q", legacyRow)
	}
	withheldRow := cliFindLine(t, out, "type=fact\tid=f_withdrawn")
	if !strings.Contains(withheldRow, "withheld=true") || !strings.Contains(withheldRow, "withdrawn=true") {
		t.Fatalf("withheld row lost its placeholder state: %q", withheldRow)
	}
	for _, absent := range []string{"evidence", "pending_evidence", "declared_evidence", "evidence_incomplete", "evidence_note", "title", "summary"} {
		if cliHasField(withheldRow, absent) {
			t.Fatalf("withheld row leaked %s: %q", absent, withheldRow)
		}
	}
	for _, leaked := range []string{
		"raw/secret-proof.txt", "raw/second.txt", "raw/more.txt", "raw/a.txt", "raw/b.txt", "raw/legacy.txt", "raw/old.txt",
		"OLD-TITLE", "OLD-SUMMARY", "OLD-DOC", "e_old",
	} {
		if strings.Contains(out, leaked) {
			t.Fatalf("facts list leaked old content or pending path %q:\n%s", leaked, out)
		}
	}
}

// Refs are citations the ledger has no bytes for: a file the writer named that
// is gone, a URL only a human can open, or a tool artifact. The real factView
// row carries refs, but the list row dropped them, so a URL-only fact looked
// like "no support declared" and a fact with evidence=1 hid that another
// declared file was never preserved. When refs are present the list row appends
// refs_count and a compact refs=file:...,url:...,artifact:... list after the
// summary fields; a long list is clipped to the shared refs budget and marked
// refs_truncated=true. A row without refs keeps the exact previous fields and
// order. Withheld rows never print refs, and pending/declared paths are never
// printed as refs.
func TestCLIFactsListRefsVisibility(t *testing.T) {
	longRefs := make([]string, 0, 8)
	for i := 0; i < 8; i++ {
		longRefs = append(longRefs, fmt.Sprintf(`{"scheme":"url","locator":"https://target.example/very/long/path/%d?token=abcdefghijklmnopqrstuvwxyz"}`, i))
	}
	page := `{"facts":[` +
		// Real factView shape: file + URL + artifact citations, no registered
		// evidence, explicit observed/dynamic provenance.
		`{"id":"f_refs","kind":"vuln","intent_id":"in_1","title":"带引用的结论","summary":"缺文件、外部链接与工具产物","declared_confidence":"observed","origin":"declared","proof":"dynamic","confidence_state":"declared","proof_state":"declared","withdrawn":false,"evidence":0,"claim_version":1,"refs":[{"scheme":"file","locator":"raw/missing.txt"},{"scheme":"url","locator":"https://target.example/admin"},{"scheme":"artifact","locator":"tool-artifact-7"}]},` +
		// A row whose declared-path set is not confirmed complete AND which has
		// refs: both readouts appear and the declared paths never leak.
		`{"id":"f_mixed","kind":"vuln","intent_id":"in_1","title":"部分保全并缺文件","summary":"已登记一份，另缺一份","declared_confidence":"observed","origin":"declared","proof":"dynamic","confidence_state":"declared","proof_state":"declared","withdrawn":false,"evidence_ids":["e_1"],"evidence":1,"declared_evidence":2,"declared_evidence_paths":["raw/secret-proof.txt","raw/ok.txt"],"evidence_incomplete":true,"evidence_note":"已登记 1 份；声明原件 2 份，未完整保全；声明路径（其中可能已有登记项）；具体未登记项账本未记录，无法确定。","claim_version":1,"refs":[{"scheme":"file","locator":"raw/missing.txt"}]},` +
		// No refs: the list row keeps its exact previous fields/order.
		`{"id":"f_plain","kind":"vuln","intent_id":"in_1","title":"无引用","summary":"无引用摘要","declared_confidence":"observed","origin":"declared","proof":"dynamic","confidence_state":"declared","proof_state":"declared","withdrawn":false,"evidence":1,"evidence_ids":["e_1"],"claim_version":1},` +
		// Long refs: clipped to the refs budget and marked.
		`{"id":"f_long","kind":"vuln","intent_id":"in_1","title":"长引用","summary":"很多引用","declared_confidence":"observed","origin":"declared","proof":"dynamic","confidence_state":"declared","proof_state":"declared","withdrawn":false,"evidence":0,"claim_version":1,"refs":[` + strings.Join(longRefs, ",") + `]},` +
		// A withheld row whose wire still carries refs must not print them.
		`{"id":"f_withheld","kind":"vuln","withdrawn":true,"withheld":{"reason":"withdrawn","note":"本次读取未展示正文：该记录已撤回"},"refs":[{"scheme":"file","locator":"raw/withheld-secret.txt"}]},` +
		// A withdrawn row that is NOT withheld (an explicit historical/operator
		// read) still carries its stored refs: the rule is "withheld rows omit
		// refs", not "withdrawn rows are hidden".
		`{"id":"f_withdrawn_open","kind":"vuln","intent_id":"in_1","title":"已撤回未遮罩","summary":"旧结论仍可读版本","declared_confidence":"observed","origin":"declared","proof":"dynamic","confidence_state":"declared","proof_state":"declared","withdrawn":true,"evidence":0,"claim_version":1,"refs":[{"scheme":"url","locator":"https://target.example/withdrawn-link"}]}` +
		`],"has_more":false,"next_cursor":"","snapshot_version":{"epoch":"ep","seq":1},"total":6}`
	_, srv := newCLITestServer(t, map[string]string{cliTestPath("/facts"): page})
	out, errOut, code := runCLITest(t, srv, "facts", "--limit", "10")
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, errOut)
	}
	cliAssertTrailer(t, out, false, "")
	cliAssertModelReadable(t, out)

	refsRow := cliFindLine(t, out, "type=fact\tid=f_refs")
	wantRefs := "type=fact\tid=f_refs\tkind=vuln\twithdrawn=false\tintent=in_1\torigin=declared" +
		"\tdeclared_confidence=observed\tconfidence_state=declared\tproof=dynamic\tproof_state=declared" +
		"\tevidence=0\tclaim_version=1\ttitle=带引用的结论\tsummary=缺文件、外部链接与工具产物" +
		"\trefs_count=3\trefs=file:raw/missing.txt,url:https://target.example/admin,artifact:tool-artifact-7"
	if refsRow != wantRefs {
		t.Fatalf("refs list row =\n%s\nwant\n%s", refsRow, wantRefs)
	}
	if cliHasField(refsRow, "refs_truncated") {
		t.Fatalf("fitting refs list was marked truncated: %q", refsRow)
	}

	mixedRow := cliFindLine(t, out, "type=fact\tid=f_mixed")
	for _, want := range []string{
		"evidence=1", "declared_evidence=2", "evidence_incomplete=true",
		"refs_count=1", "refs=file:raw/missing.txt",
	} {
		if !strings.Contains(mixedRow, want) {
			t.Fatalf("mixed refs row missing %q: %q", want, mixedRow)
		}
	}
	// Order: evidence -> declared-evidence block -> summary -> refs.
	if !(strings.Index(mixedRow, "evidence_note=") < strings.Index(mixedRow, "claim_version=") &&
		strings.Index(mixedRow, "claim_version=") < strings.Index(mixedRow, "summary=") &&
		strings.Index(mixedRow, "summary=") < strings.Index(mixedRow, "\trefs_count=1\trefs=")) {
		t.Fatalf("mixed refs field order is wrong: %q", mixedRow)
	}

	plainRow := cliFindLine(t, out, "type=fact\tid=f_plain")
	wantPlain := "type=fact\tid=f_plain\tkind=vuln\twithdrawn=false\tintent=in_1\torigin=declared" +
		"\tdeclared_confidence=observed\tconfidence_state=declared\tproof=dynamic\tproof_state=declared" +
		"\tevidence=1\tclaim_version=1\ttitle=无引用\tsummary=无引用摘要"
	if plainRow != wantPlain {
		t.Fatalf("no-ref list row =\n%s\nwant\n%s", plainRow, wantPlain)
	}

	longRow := cliFindLine(t, out, "type=fact\tid=f_long")
	if got := cliFieldValue(longRow, "refs_count"); got != "8" {
		t.Fatalf("long refs_count = %q, want 8: %q", got, longRow)
	}
	if got := cliFieldValue(longRow, "refs"); cliFieldValue(longRow, "refs_truncated") != "true" ||
		utf8.RuneCountInString(got) != cliRefsRunes || !strings.HasSuffix(got, "…") {
		t.Fatalf("long refs = %d runes (truncated=%q), want %d runes ending in … and refs_truncated=true: %q",
			utf8.RuneCountInString(got), cliFieldValue(longRow, "refs_truncated"), cliRefsRunes, longRow)
	}

	withheldRow := cliFindLine(t, out, "type=fact\tid=f_withheld")
	if !strings.Contains(withheldRow, "withheld=true") || cliFieldValue(withheldRow, "withdrawn") != "true" {
		t.Fatalf("withheld row lost its placeholder state: %q", withheldRow)
	}
	for _, absent := range []string{"refs_count", "refs", "refs_truncated", "pending_evidence", "declared_evidence", "evidence_incomplete", "evidence_note"} {
		if cliHasField(withheldRow, absent) {
			t.Fatalf("withheld row leaked %s: %q", absent, withheldRow)
		}
	}
	openWithdrawn := cliFindLine(t, out, "type=fact\tid=f_withdrawn_open")
	if cliFieldValue(openWithdrawn, "withdrawn") != "true" || cliHasField(openWithdrawn, "withheld") {
		t.Fatalf("non-withheld withdrawn row wrong: %q", openWithdrawn)
	}
	if !strings.HasSuffix(openWithdrawn, "\tsummary=旧结论仍可读版本\trefs_count=1\trefs=url:https://target.example/withdrawn-link") {
		t.Fatalf("non-withheld withdrawn row lost its stored refs: %q", openWithdrawn)
	}
	for _, leaked := range []string{
		"raw/secret-proof.txt", "raw/ok.txt", "raw/withheld-secret.txt", "pending_evidence",
	} {
		if strings.Contains(out, leaked) {
			t.Fatalf("facts list leaked %q:\n%s", leaked, out)
		}
	}
}

func TestCLIFactsByIDs(t *testing.T) {
	ts, srv := newCLITestServer(t, cliFullRoutes(t))
	out, errOut, code := runCLITest(t, srv, "facts", "--ids", "f_1, f_2")
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, errOut)
	}
	cliAssertTrailer(t, out, false, "")
	cliAssertModelReadable(t, out)
	for _, want := range []string{"id=f_1", "id=f_2", "title=单个事实一", "title=单个事实二"} {
		if !strings.Contains(out, want) {
			t.Fatalf("facts --ids output missing %q:\n%s", want, out)
		}
	}
	for _, id := range []string{"f_1", "f_2"} {
		head := cliFindLine(t, out, "type=fact\tid="+id+"\t")
		if got := cliFieldValue(head, "record_version"); got != "7" {
			t.Fatalf("multi-id head %s record_version = %q, want 7: %q", id, got, head)
		}
	}
	// Multi-id stays a bounded preview: metadata and the evidence id list, but
	// no per-evidence rows (those belong to an explicit single-id evidence
	// window).
	for _, want := range []string{"type=fact_meta\tfact=f_1", "type=fact_meta\tfact=f_2"} {
		if !strings.Contains(out, want) {
			t.Fatalf("facts --ids output missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "type=evidence\t") {
		t.Fatalf("multi-id preview printed evidence rows:\n%s", out)
	}
	requests := ts.snapshot()
	if len(requests) != 2 || requests[0].path != cliTestPath("/facts/f_1") || requests[1].path != cliTestPath("/facts/f_2") {
		t.Fatalf("requests = %+v, want one depth read per id", requests)
	}
}

// facts --ids is atomic: one failing id aborts the whole batch, prints no
// partial rows, and names the failed id. Before this the error printed only the
// API status/body, so a batch failure could not say which id failed.
func TestCLIFactsByIDErrorNamesFailedID(t *testing.T) {
	t.Run("api error", func(t *testing.T) {
		ts, srv := newCLITestServer(t, cliFullRoutes(t))
		out, errOut, code := runCLITest(t, srv, "facts", "--ids", "f_2,f_bad")
		if code != 1 {
			t.Fatalf("exit = %d, want 1 (stderr=%q out=%q)", code, errOut, out)
		}
		if out != "" {
			t.Fatalf("failed batch printed partial rows: %q", out)
		}
		if !strings.Contains(errOut, "error=读取事实 f_bad 失败：404") {
			t.Fatalf("stderr = %q, want the wrapped error naming f_bad", errOut)
		}
		if strings.Contains(errOut, cliTestToken) {
			t.Fatalf("error leaked the token: %q", errOut)
		}
		requests := ts.snapshot()
		if len(requests) != 2 || requests[0].path != cliTestPath("/facts/f_2") || requests[1].path != cliTestPath("/facts/f_bad") {
			t.Fatalf("requests = %+v, want f_2 then the failing f_bad", requests)
		}
	})
	t.Run("decode error", func(t *testing.T) {
		routes := cliFullRoutes(t)
		routes[cliTestPath("/facts/f_bad")] = "not-json"
		_, srv := newCLITestServer(t, routes)
		out, errOut, code := runCLITest(t, srv, "facts", "--ids", "f_1,f_bad")
		if code != 1 {
			t.Fatalf("exit = %d, want 1 (stderr=%q out=%q)", code, errOut, out)
		}
		if out != "" {
			t.Fatalf("failed batch printed partial rows: %q", out)
		}
		if !strings.Contains(errOut, "读取事实 f_bad 失败") || !strings.Contains(errOut, "解析响应失败") {
			t.Fatalf("stderr = %q, want the failed id and decode reason", errOut)
		}
	})
	t.Run("first id fails and later ids are not read", func(t *testing.T) {
		ts, srv := newCLITestServer(t, cliFullRoutes(t))
		_, errOut, code := runCLITest(t, srv, "facts", "--ids", "f_bad,f_1")
		if code != 1 || !strings.Contains(errOut, "读取事实 f_bad 失败") {
			t.Fatalf("exit = %d, stderr = %q", code, errOut)
		}
		if requests := ts.snapshot(); len(requests) != 1 {
			t.Fatalf("requests = %+v, want only the first (failing) id read", requests)
		}
	})
}

// A single-id explicit evidence window reaches the evidence map: the response's
// evidence rows are decoded and passed to the detail renderer by evidence id, so
// a visible row prints its original metadata and an id the session cannot see
// prints unavailable=true without inventing a row.
func TestCLIFactsEvidenceRowsDecodedByID(t *testing.T) {
	fixture := `{"fact":{"id":"f_ev","kind":"vuln","intent_id":"in_1","title":"带原件的事实","summary":"s","claim_version":2,"declared_confidence":"observed","origin":"declared","evidence_ids":["e_1","e_hidden"],"withdrawn":false},` +
		`"evidence":[{"id":"e_1","intent_id":"in_1","name":"resp.txt","size":12,"uri":".evidence/objects/abc","digest":"abc"}],` +
		`"version":7}`
	_, srv := newCLITestServer(t, map[string]string{cliTestPath("/facts/f_ev"): fixture})
	out, errOut, code := runCLITest(t, srv, "facts", "--ids", "f_ev", "--evidence-offset", "0", "--evidence-limit", "2")
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, errOut)
	}
	cliAssertTrailer(t, out, false, "")
	cliAssertModelReadable(t, out)
	visible := cliFindLine(t, out, "type=evidence\tfact=f_ev\tid=e_1\t")
	for _, want := range []string{"name=resp.txt", "size=12", "uri=.evidence/objects/abc", "digest=abc"} {
		if !strings.Contains(visible, want) {
			t.Fatalf("evidence row missing %q: %q", want, visible)
		}
	}
	hidden := cliFindLine(t, out, "type=evidence\tfact=f_ev\tid=e_hidden")
	if !strings.Contains(hidden, "unavailable=true") {
		t.Fatalf("evidence id without a session-visible row = %q, want unavailable=true", hidden)
	}
}

// ---- changes ----

func TestCLIChangesCursor(t *testing.T) {
	ts, srv := newCLITestServer(t, cliFullRoutes(t))
	out, errOut, code := runCLITest(t, srv, "changes", "--since", "4", "--limit", "10")
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, errOut)
	}
	cliAssertTrailer(t, out, true, "cur-chg-1")
	cliAssertModelReadable(t, out)
	for _, want := range []string{
		"type=window\tepoch=ep\tseq=5\tpending=2",
		// fields/tx/reason ride the row only when recorded; the field names are
		// printed, never the values or titles.
		"type=change\tseq=3\tkind=fact\toperation=update\tid=f_1\tversion=2\tat=2026-01-02T03:04:05Z\tfields=summary,title\ttx=tx\treason=premise_lost:f_9",
		"type=change\tseq=4\tkind=fact\toperation=create\tid=f_2\tversion=1\tat=2026-01-02T03:04:05Z",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("changes output missing %q:\n%s", want, out)
		}
	}
	// A change without fields/transaction/reason omits those fields entirely.
	bare := cliFindLine(t, out, "type=change\tseq=4\t")
	for _, absent := range []string{"fields", "fields_truncated", "tx", "reason"} {
		if cliHasField(bare, absent) {
			t.Fatalf("bare change row printed %s: %q", absent, bare)
		}
	}
	req := ts.snapshot()[0]
	if !strings.Contains(req.query, "since=4") || !strings.Contains(req.query, "limit=10") {
		t.Fatalf("query = %q", req.query)
	}
	// The cursor is opaque: it is forwarded verbatim, never parsed.
	out, _, code = runCLITest(t, srv, "changes", "--cursor", "cur-chg-1")
	if code != 0 {
		t.Fatalf("cursor passthrough exit = %d", code)
	}
	if got := ts.snapshot()[1].query; !strings.Contains(got, "cursor=cur-chg-1") || !strings.Contains(got, "limit=10") {
		t.Fatalf("cursor query = %q", got)
	}
}

// A fields list clipped to the 80-rune label budget says so; a list that fits
// is not marked. Without the flag a cut list would read as the complete set of
// changed columns.
func TestCLIChangesFieldsTruncated(t *testing.T) {
	page := retrieval.ChangePage{
		Changes: []store.Change{
			{Seq: 1, Kind: "fact", ID: "f_fit", Version: 2, Operation: "update",
				Fields: []string{"summary", "title"}, At: cliTestTime()},
			{Seq: 2, Kind: "fact", ID: "f_cut", Version: 2, Operation: "update",
				Fields: []string{strings.Repeat("f", 40), strings.Repeat("g", 40)}, At: cliTestTime()},
		},
		HighWatermark: store.ReadVersion{Epoch: "ep", Seq: 2},
	}
	b, err := json.Marshal(page)
	if err != nil {
		t.Fatal(err)
	}
	_, srv := newCLITestServer(t, map[string]string{cliTestPath("/changes"): string(b)})
	out, errOut, code := runCLITest(t, srv, "changes")
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, errOut)
	}
	cliAssertTrailer(t, out, false, "")
	fit := cliFindLine(t, out, "type=change\tseq=1\t")
	if !strings.Contains(fit, "fields=summary,title") || cliHasField(fit, "fields_truncated") {
		t.Fatalf("fitted fields row = %q", fit)
	}
	cut := cliFindLine(t, out, "type=change\tseq=2\t")
	if !strings.Contains(cut, "fields_truncated=true") {
		t.Fatalf("cut fields row lost fields_truncated: %q", cut)
	}
	if got := cliFieldValue(cut, "fields"); utf8.RuneCountInString(got) != cliFieldRunes {
		t.Fatalf("cut fields = %d runes, want %d: %q", utf8.RuneCountInString(got), cliFieldRunes, got)
	}
}

// ---- readiness / reviews ----

func TestCLIReadiness(t *testing.T) {
	_, srv := newCLITestServer(t, cliFullRoutes(t))
	out, errOut, code := runCLITest(t, srv, "readiness", "--intent", "in_1")
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, errOut)
	}
	cliAssertTrailer(t, out, false, "")
	cliAssertModelReadable(t, out)
	for _, want := range []string{
		"type=readiness\tintent=in_1\ttarget_entity_refs=host:10.0.0.5\tpremises=3",
		// Top notice: no pagination, the complete HTTP read, native not_checked
		// and the verify_bytes opt-in. It sits after the header, before rows.
		"type=notice\tintent=in_1\ttext=readiness 不分页（无 limit/cursor）；若本次输出 truncated=true 或 dropped>0，未展示的前提仍然存在，完整读取用 GET $SAKER_BATTLE/intents/in_1/readiness；native 工具返回的 integrity=not_checked 表示未校验原件字节，需要字节校验时经 HTTP 请求同地址加 ?verify_bytes=1。",
		"type=premise\tid=f_1\tstatus=recorded\tintegrity=not_checked\tevidence=1\tclaim_version=3\tobserved_at=2026-11-30 12:58\teffective_at=2026-11-30 13:00\tentity_ref=host:10.0.0.5\tscope=own\treview_id=rv_1\tverifier_run=r_9\tnotice=来源 in_9 还没收口，按当前断言 v3 冻结；来源之后更正时会出现 premise_changed，按 id 重读\ttitle=前提：入口可达\treason=",
		// Out-of-scope premise: flagged, no review record.
		"type=premise\tid=f_other\tstatus=recorded\tintegrity=none\tevidence=0\tclaim_version=1\tobserved_at=2026-11-30 13:05\teffective_at=\tentity_ref=host:10.0.0.9\tscope=other\tpremise_out_of_scope=true\tnotice=\ttitle=跨目标前提\treason=",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("readiness output missing %q:\n%s", want, out)
		}
	}
	// A missing premise has no claim version: it must be omitted, never printed
	// as claim_version=0, and it carries no review/out-of-scope marker.
	missing := cliFindLine(t, out, "type=premise\tid=f_missing")
	for _, absent := range []string{"claim_version", "premise_out_of_scope", "review_id", "verifier_run", "pending_evidence", "declared_evidence", "evidence_incomplete", "evidence_note"} {
		if cliHasField(missing, absent) {
			t.Fatalf("missing premise printed %s: %q", absent, missing)
		}
	}
	if !strings.Contains(missing, "status=missing") || !strings.Contains(missing, "reason=挂载记录不存在") {
		t.Fatalf("missing premise row = %q", missing)
	}
	// The top notice is the second line, before any premise row; every premise
	// is still printed.
	lines := cliLines(out)
	if !strings.HasPrefix(lines[1], "type=notice\tintent=in_1\ttext=") {
		t.Fatalf("line 2 = %q, want the readiness notice after the header", lines[1])
	}
	if got := len(cliFindLines(out, "type=premise\t")); got != 3 {
		t.Fatalf("premise rows = %d, want 3", got)
	}
	if noticeIdx, premiseIdx := cliLineIndex(t, out, "type=notice\t"), cliLineIndex(t, out, "type=premise\t"); noticeIdx > premiseIdx {
		t.Fatalf("readiness notice at line %d came after the first premise at %d", noticeIdx, premiseIdx)
	}
}

// The readiness fixture above has no incomplete declared path set, so its
// exact premise rows are also the "no declared/incomplete fields" control. This
// fixture carries a declared-only premise (0 registered / 3 declared), a
// partially preserved premise (2 registered / 3 declared), and a settled one:
// the count fields and the uncertainty note are printed, and the declared paths
// never leak.
const cliReadinessPendingFixture = `{"intent_id":"in_1","target_entity_refs":["host:10.0.0.5"],` +
	`"premises":[` +
	`{"id":"f_pending","title":"待登记证据的前提","claim_version":2,"status":"recorded","integrity":"none",` +
	`"evidence":0,"declared_evidence":3,"evidence_incomplete":true,` +
	`"evidence_note":"已登记 0 份；声明原件 3 份，可能尚未收口或保全未成功；具体未登记项账本未记录，无法确定。",` +
	`"observed_at":"2026-11-30 12:58","effective_at":"","entity_ref":"host:10.0.0.5","scope":"own"},` +
	`{"id":"f_partial","title":"部分保全的前提","claim_version":2,"status":"recorded","integrity":"not_checked",` +
	`"evidence":2,"declared_evidence":3,"evidence_incomplete":true,` +
	`"evidence_note":"已登记 2 份；声明原件 3 份，未完整保全；声明路径（其中可能已有登记项）；具体未登记项账本未记录，无法确定。",` +
	`"observed_at":"2026-11-30 12:59","effective_at":"","entity_ref":"host:10.0.0.5","scope":"own"},` +
	`{"id":"f_plain","title":"完整登记的前提","claim_version":1,"status":"recorded","integrity":"none","evidence":1,` +
	`"observed_at":"","effective_at":"","entity_ref":"","scope":"unknown"}]}`

func TestCLIReadinessDeclaredEvidence(t *testing.T) {
	_, srv := newCLITestServer(t, map[string]string{
		cliTestPath("/intents/in_1/readiness"): cliReadinessPendingFixture,
	})
	out, errOut, code := runCLITest(t, srv, "readiness", "--intent", "in_1")
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, errOut)
	}
	cliAssertTrailer(t, out, false, "")
	cliAssertModelReadable(t, out)
	pending := cliFindLine(t, out, "type=premise\tid=f_pending")
	if got := cliFieldValue(pending, "declared_evidence"); got != "3" {
		t.Fatalf("declared-only premise declared_evidence = %q, want 3: %q", got, pending)
	}
	if cliFieldValue(pending, "evidence") != "0" || cliFieldValue(pending, "evidence_incomplete") != "true" ||
		!strings.Contains(cliFieldValue(pending, "evidence_note"), "可能尚未收口或保全未成功") ||
		strings.Contains(cliFieldValue(pending, "evidence_note"), "收口时才登记") ||
		cliHasField(pending, "pending_evidence") {
		t.Fatalf("declared-only premise fields = %q", pending)
	}
	// The counts ride after evidence/integrity and before the always-present
	// times/scope, so they cannot be confused with an evidence-integrity verdict.
	if !strings.Contains(pending, "\tintegrity=none\tevidence=0\tclaim_version=2\tdeclared_evidence=3\tevidence_incomplete=true\tevidence_note=") {
		t.Fatalf("declared-only premise field order = %q", pending)
	}
	partial := cliFindLine(t, out, "type=premise\tid=f_partial")
	if cliFieldValue(partial, "evidence") != "2" || cliFieldValue(partial, "declared_evidence") != "3" ||
		cliFieldValue(partial, "evidence_incomplete") != "true" ||
		!strings.Contains(cliFieldValue(partial, "evidence_note"), "未完整保全") ||
		cliHasField(partial, "pending_evidence") {
		t.Fatalf("partial premise fields = %q", partial)
	}
	plain := cliFindLine(t, out, "type=premise\tid=f_plain")
	if cliFieldValue(plain, "evidence") != "1" || cliHasField(plain, "pending_evidence") ||
		cliHasField(plain, "declared_evidence") || cliHasField(plain, "evidence_incomplete") ||
		cliHasField(plain, "evidence_note") {
		t.Fatalf("complete premise printed declared/incomplete fields: %q", plain)
	}
	for _, leaked := range []string{"raw/a.txt", "raw/b.txt", "raw/c.txt"} {
		if strings.Contains(out, leaked) {
			t.Fatalf("readiness leaked declared path %q:\n%s", leaked, out)
		}
	}
}

// Readiness carries refs only on recorded premises (the API omits them on
// withdrawn/missing rows, and the CLI never derives them from declared paths).
// A URL-only or missing-file premise used to look like evidence=0 with no
// citation at all. When the wire carries refs the premise row appends
// refs_count and a compact refs=file:...,url:...,artifact:... list after the
// evidence block and before observed_at, with refs_truncated=true when clipped;
// a premise without refs keeps the exact previous field order, and missing or
// withdrawn rows still print no refs fields.
func TestCLIReadinessRefs(t *testing.T) {
	longRefs := make([]string, 0, 8)
	for i := 0; i < 8; i++ {
		longRefs = append(longRefs, fmt.Sprintf(`{"scheme":"url","locator":"https://target.example/very/long/path/%d?token=abcdefghijklmnopqrstuvwxyz"}`, i))
	}
	ready := `{"intent_id":"in_1","target_entity_refs":["host:10.0.0.5"],` +
		`"premises":[` +
		// Recorded premise with file + URL citations and no registered evidence.
		`{"id":"f_refs","title":"带引用的前提","claim_version":3,"status":"recorded","observed_at":"2026-11-30 12:58","effective_at":"","integrity":"none","evidence":0,"entity_ref":"host:10.0.0.5","scope":"own","notice":"","refs":[{"scheme":"file","locator":"raw/missing.txt"},{"scheme":"url","locator":"https://target.example/admin"}]},` +
		// Recorded premise that also retains an incomplete declared path set:
		// both readouts appear and the declared paths never leak.
		`{"id":"f_mixed","title":"有声明集也有引用","claim_version":2,"status":"recorded","integrity":"none","evidence":0,"declared_evidence":2,"evidence_incomplete":true,"evidence_note":"已登记 0 份；声明原件 2 份，可能尚未收口或保全未成功；具体未登记项账本未记录，无法确定。","entity_ref":"","scope":"unknown","refs":[{"scheme":"artifact","locator":"tool-artifact-7"}]},` +
		// Long refs: clipped to the refs budget and marked.
		`{"id":"f_long","title":"长引用前提","claim_version":1,"status":"recorded","integrity":"none","evidence":0,"entity_ref":"","scope":"unknown","refs":[` + strings.Join(longRefs, ",") + `]},` +
		// No refs: the premise row keeps its exact previous fields and order.
		`{"id":"f_plain","title":"无引用前提","claim_version":1,"status":"recorded","integrity":"none","evidence":1,"entity_ref":"","scope":"unknown"},` +
		// Missing and withdrawn rows carry no refs on the wire and gain none.
		`{"id":"f_missing","status":"missing","integrity":"unknown","reason":"挂载记录不存在"},` +
		`{"id":"f_withdrawn","title":"","claim_version":1,"status":"withdrawn","integrity":"none","evidence":1}` +
		`]}`
	routes := cliFullRoutes(t)
	routes[cliTestPath("/intents/in_1/readiness")] = ready
	_, srv := newCLITestServer(t, routes)

	out, errOut, code := runCLITest(t, srv, "readiness", "--intent", "in_1")
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, errOut)
	}
	cliAssertTrailer(t, out, false, "")
	cliAssertModelReadable(t, out)

	refsRow := cliFindLine(t, out, "type=premise\tid=f_refs")
	wantRefs := "type=premise\tid=f_refs\tstatus=recorded\tintegrity=none\tevidence=0\tclaim_version=3" +
		"\trefs_count=2\trefs=file:raw/missing.txt,url:https://target.example/admin" +
		"\tobserved_at=2026-11-30 12:58\teffective_at=\tentity_ref=host:10.0.0.5\tscope=own" +
		"\tnotice=\ttitle=带引用的前提\treason="
	if refsRow != wantRefs {
		t.Fatalf("refs premise =\n%s\nwant\n%s", refsRow, wantRefs)
	}
	if cliHasField(refsRow, "refs_truncated") {
		t.Fatalf("fitting readiness refs were marked truncated: %q", refsRow)
	}

	mixedRow := cliFindLine(t, out, "type=premise\tid=f_mixed")
	for _, want := range []string{
		"declared_evidence=2", "evidence_incomplete=true",
		"refs_count=1", "refs=artifact:tool-artifact-7",
	} {
		if !strings.Contains(mixedRow, want) {
			t.Fatalf("mixed premise missing %q: %q", want, mixedRow)
		}
	}
	if !(strings.Index(mixedRow, "evidence_note=") < strings.Index(mixedRow, "\trefs_count=1\t") &&
		strings.Index(mixedRow, "\trefs_count=1\t") < strings.Index(mixedRow, "\tobserved_at=")) {
		t.Fatalf("readiness refs order is wrong: %q", mixedRow)
	}

	longRow := cliFindLine(t, out, "type=premise\tid=f_long")
	if got := cliFieldValue(longRow, "refs_count"); got != "8" {
		t.Fatalf("long readiness refs_count = %q, want 8: %q", got, longRow)
	}
	if got := cliFieldValue(longRow, "refs"); cliFieldValue(longRow, "refs_truncated") != "true" ||
		utf8.RuneCountInString(got) != cliRefsRunes || !strings.HasSuffix(got, "…") {
		t.Fatalf("long readiness refs = %d runes (truncated=%q), want %d runes ending in … and refs_truncated=true: %q",
			utf8.RuneCountInString(got), cliFieldValue(longRow, "refs_truncated"), cliRefsRunes, longRow)
	}
	if !strings.Contains(longRow, "\trefs_truncated=true\tobserved_at=") {
		t.Fatalf("readiness refs_truncated is not before observed_at: %q", longRow)
	}

	plainRow := cliFindLine(t, out, "type=premise\tid=f_plain")
	wantPlain := "type=premise\tid=f_plain\tstatus=recorded\tintegrity=none\tevidence=1\tclaim_version=1" +
		"\tobserved_at=\teffective_at=\tentity_ref=\tscope=unknown\tnotice=\ttitle=无引用前提\treason="
	if plainRow != wantPlain {
		t.Fatalf("no-ref premise =\n%s\nwant\n%s", plainRow, wantPlain)
	}
	for _, id := range []string{"f_missing", "f_withdrawn"} {
		row := cliFindLine(t, out, "type=premise\tid="+id)
		for _, absent := range []string{"refs_count", "refs", "refs_truncated", "pending_evidence"} {
			if cliHasField(row, absent) {
				t.Fatalf("premise %s printed %s: %q", id, absent, row)
			}
		}
	}
	if strings.Contains(out, "raw/secret-proof.txt") || strings.Contains(out, "raw/ok.txt") {
		t.Fatalf("readiness leaked a declared path:\n%s", out)
	}

	// The wake readiness section shares renderReadiness, so refs appear there
	// too without a separate code path.
	wakeOut, errOut, code := runCLITest(t, srv, "wake", "--intent", "in_1")
	if code != 0 {
		t.Fatalf("wake exit = %d, stderr = %s", code, errOut)
	}
	if !strings.Contains(wakeOut, "type=premise\tid=f_refs\tstatus=recorded\tintegrity=none\tevidence=0\tclaim_version=3\trefs_count=2\trefs=file:raw/missing.txt,url:https://target.example/admin\tobserved_at=") {
		t.Fatalf("wake readiness section lost refs:\n%s", wakeOut)
	}
}

// The CLI reads the real session projections (the agent mux: /api/facts,
// /api/facts/{id}, /api/intents/{id}/readiness), not a hand-built guess at
// their shape. This pins the API -> CLI contract across the boundary:
//   - a recorded premise / list row / fact_meta whose fact carries refs prints
//     them, so a URL-only or missing-file fact no longer looks like evidence=0
//     with no citation;
//   - a withdrawn fact that is withheld prints withdrawn=true in the list even
//     though the factView row omits retracted_at, and its old refs/title/body
//     never leak; the list and detail head agree on confidence_state/proof_state
//     and withdrawn;
//   - a withdrawn premise and a missing mount print no refs, and no declared
//     path leaks.
func TestCLIFactsAndReadinessFromRealAPI(t *testing.T) {
	dir := t.TempDir()
	st, err := store.OpenSQLite(filepath.Join(dir, "ledger.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	s := api.New(st, nil, dir, dir)
	agent := s.AgentHandler()
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Model the harness session surface: the real gate marks the request;
		// this fixture talks to the participant mux without the auth middleware.
		r = r.WithContext(api.WithAgentSurface(r.Context()))
		if strings.HasPrefix(r.URL.Path, "/p/p1/") {
			scoped := r.Clone(r.Context())
			scoped.URL.Path = strings.TrimPrefix(r.URL.Path, "/p/p1")
			agent.ServeHTTP(w, scoped)
			return
		}
		agent.ServeHTTP(w, r)
	})
	srv := testutil.NewServer(t, handler)
	t.Cleanup(srv.Close)

	ev, err := st.AddEvidence(model.Evidence{URI: "in_1/raw/ok.txt", Name: "ok.txt"})
	if err != nil {
		t.Fatal(err)
	}
	mixed, err := st.AddFact(model.Fact{
		Kind: "vuln", Title: "部分缺失的结论", Summary: "两份声明，其中一份不可读",
		Doc: "正文", EvidenceIDs: []string{ev.ID},
		DeclaredConfidence: "observed", ConfidenceSource: model.ValueSourceDeclared,
		Proof: "dynamic", ProofSource: model.ValueSourceDeclared,
		Refs: []model.Ref{{Scheme: model.RefFile, Locator: "raw/missing.txt"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	urlOnly, err := st.AddFact(model.Fact{
		Kind: "vuln", Title: "只有外部链接的结论", Summary: "只留外部链接",
		Refs: []model.Ref{
			{Scheme: model.RefURL, Locator: "https://target.example/admin"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	withdrawn, err := st.AddFact(model.Fact{
		Kind: "vuln", Title: "已撤回的引用", Summary: "旧摘要",
		Refs: []model.Ref{{Scheme: model.RefFile, Locator: "raw/old.txt"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.WithdrawFact(withdrawn.ID, "operator", "", "测试撤回：不再作为当前前提"); err != nil {
		t.Fatal(err)
	}
	in, err := st.CreateIntent(model.Intent{
		Title:       "挂载引用前提",
		FromFactIDs: []string{mixed.ID, urlOnly.ID, withdrawn.ID, "f_missing"},
	})
	if err != nil {
		t.Fatal(err)
	}

	env := cliTestEnv(srv.URL + "/p/p1/api")

	// 1) List: real factView rows. The explicit observed/dynamic fact renders
	// declared (it has no source on the wire to recompute from), refs appear,
	// and the withdrawn withheld row prints withdrawn=true with no refs/body.
	listOut, errOut, code := runCLITestEnv(t, srv, env, "facts", "--limit", "10")
	if code != 0 {
		t.Fatalf("list exit = %d, stderr = %s", code, errOut)
	}
	cliAssertTrailer(t, listOut, false, "")
	cliAssertModelReadable(t, listOut)
	mixedRow := cliFindLine(t, listOut, "type=fact\tid="+mixed.ID)
	for key, want := range map[string]string{
		"withdrawn": "false", "declared_confidence": "observed", "confidence_state": "declared",
		"proof": "dynamic", "proof_state": "declared", "evidence": "1",
		"refs_count": "1", "refs": "file:raw/missing.txt",
	} {
		if got := cliFieldValue(mixedRow, key); got != want {
			t.Fatalf("real list row %s = %q, want %q: %q", key, got, want, mixedRow)
		}
	}
	if !strings.HasSuffix(mixedRow, "\tsummary=两份声明，其中一份不可读\trefs_count=1\trefs=file:raw/missing.txt") {
		t.Fatalf("real list row does not append refs after the summary fields: %q", mixedRow)
	}
	urlRow := cliFindLine(t, listOut, "type=fact\tid="+urlOnly.ID)
	if cliFieldValue(urlRow, "refs_count") != "1" || cliFieldValue(urlRow, "refs") != "url:https://target.example/admin" {
		t.Fatalf("real url-only list row lost refs: %q", urlRow)
	}
	withdrawnRow := cliFindLine(t, listOut, "type=fact\tid="+withdrawn.ID)
	if cliFieldValue(withdrawnRow, "withdrawn") != "true" || cliFieldValue(withdrawnRow, "withdrawn_at") != "" ||
		cliFieldValue(withdrawnRow, "withheld_reason") != "withdrawn" {
		t.Fatalf("real withdrawn list row wrong: %q", withdrawnRow)
	}
	for _, absent := range []string{"refs_count", "refs", "refs_truncated", "claim_version", "title", "summary", "evidence"} {
		if cliHasField(withdrawnRow, absent) {
			t.Fatalf("real withdrawn list row leaked %s: %q", absent, withdrawnRow)
		}
	}
	for _, leaked := range []string{"raw/old.txt", "已撤回的引用", "旧摘要"} {
		if strings.Contains(listOut, leaked) {
			t.Fatalf("real facts list leaked withdrawn content %q:\n%s", leaked, listOut)
		}
	}

	// 2) Detail: real factJSON. List and detail agree on the derived state; the
	// fact_meta appends refs; the withheld detail prints the real retracted_at
	// (which the factView list omits) and no refs/body.
	detailOut, errOut, code := runCLITestEnv(t, srv, env, "facts", "--ids", mixed.ID)
	if code != 0 {
		t.Fatalf("detail exit = %d, stderr = %s", code, errOut)
	}
	cliAssertTrailer(t, detailOut, false, "")
	cliAssertModelReadable(t, detailOut)
	mixedHead := cliFindLine(t, detailOut, "type=fact\tid="+mixed.ID)
	for _, key := range []string{"withdrawn", "confidence_state", "proof_state"} {
		if l, d := cliFieldValue(mixedRow, key), cliFieldValue(mixedHead, key); l != d {
			t.Fatalf("list/detail disagree on %s: list=%q detail=%q\nlist: %q\ndetail: %q", key, l, d, mixedRow, mixedHead)
		}
	}
	if cliFieldValue(mixedHead, "confidence_state") != "declared" || cliFieldValue(mixedHead, "proof_state") != "declared" {
		t.Fatalf("real detail head wrong provenance: %q", mixedHead)
	}
	mixedMeta := cliFindLine(t, detailOut, "type=fact_meta\tfact="+mixed.ID)
	if !strings.HasSuffix(mixedMeta, "\tsource_ref=\tseverity=\ttags=\trefs_count=1\trefs=file:raw/missing.txt") {
		t.Fatalf("real fact_meta does not append refs after its existing fields: %q", mixedMeta)
	}

	detailWithdrawn, errOut, code := runCLITestEnv(t, srv, env, "facts", "--ids", withdrawn.ID)
	if code != 0 {
		t.Fatalf("withdrawn detail exit = %d, stderr = %s", code, errOut)
	}
	withdrawnHead := cliFindLine(t, detailWithdrawn, "type=fact\tid="+withdrawn.ID)
	if cliFieldValue(withdrawnHead, "withdrawn") != "true" || cliFieldValue(withdrawnHead, "withheld_reason") != "withdrawn" {
		t.Fatalf("real withdrawn detail row wrong: %q", withdrawnHead)
	}
	if cliFieldValue(withdrawnHead, "withdrawn_at") == "" {
		t.Fatalf("real withdrawn detail dropped the retracted_at the detail wire carries: %q", withdrawnHead)
	}
	for _, contentRow := range []string{"type=fact_meta", "refs_count", "refs=", "refs_truncated"} {
		if strings.Contains(detailWithdrawn, contentRow) {
			t.Fatalf("real withheld detail rendered %q:\n%s", contentRow, detailWithdrawn)
		}
	}
	for _, leaked := range []string{"raw/old.txt", "已撤回的引用", "旧摘要"} {
		if strings.Contains(detailWithdrawn, leaked) {
			t.Fatalf("real withheld detail leaked %q:\n%s", leaked, detailWithdrawn)
		}
	}

	// 3) Readiness: recorded premises carry the refs the API exposes; the
	// withdrawn premise and missing mount carry none, and no old ref leaks.
	readyOut, errOut, code := runCLITestEnv(t, srv, env, "readiness", "--intent", in.ID)
	if code != 0 {
		t.Fatalf("readiness exit = %d, stderr = %s", code, errOut)
	}
	cliAssertTrailer(t, readyOut, false, "")
	cliAssertModelReadable(t, readyOut)
	for id, wantRefs := range map[string]string{
		mixed.ID:   "file:raw/missing.txt",
		urlOnly.ID: "url:https://target.example/admin",
	} {
		row := cliFindLine(t, readyOut, "type=premise\tid="+id)
		if !strings.Contains(row, "\trefs_count=1\trefs="+wantRefs+"\tobserved_at=") {
			t.Fatalf("real readiness premise %s refs wrong: %q", id, row)
		}
	}
	for _, id := range []string{withdrawn.ID, "f_missing"} {
		other := cliFindLine(t, readyOut, "type=premise\tid="+id)
		for _, absent := range []string{"refs_count", "refs", "refs_truncated"} {
			if cliHasField(other, absent) {
				t.Fatalf("real premise %s printed %s: %q", id, absent, other)
			}
		}
	}
	if strings.Contains(readyOut, "raw/old.txt") {
		t.Fatalf("real readiness exposed the withdrawn premise's old refs:\n%s", readyOut)
	}
}

func TestCLIReviews(t *testing.T) {
	ts, srv := newCLITestServer(t, cliFullRoutes(t))
	out, errOut, code := runCLITest(t, srv, "reviews", "--fact", "f_1")
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, errOut)
	}
	cliAssertTrailer(t, out, false, "")
	cliAssertModelReadable(t, out)
	if !strings.Contains(out, "type=review\tid=rv_1\tfact=f_1\tverdict=pass\tclaim_version=2\tverifier_run=r_9") {
		t.Fatalf("reviews output:\n%s", out)
	}
	if got := ts.snapshot()[0].query; got != "fact=f_1" {
		t.Fatalf("query = %q", got)
	}
}

// A harness session's per-round credential cannot see the operator's
// /api/reviews surface (the gate answers 404), but the same verdict rows ride
// the fact depth read. A per-fact query must still answer from that surface.
func TestCLIReviewsFallsBackToFactDepth(t *testing.T) {
	ts, srv := newCLITestServer(t, cliFullRoutes(t))
	ts.setStatus(cliTestPath("/reviews"), http.StatusNotFound)
	out, errOut, code := runCLITest(t, srv, "reviews", "--fact", "f_1")
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, errOut)
	}
	if !strings.Contains(out, "type=review\tid=rv_1\tfact=f_1\tverdict=pass") {
		t.Fatalf("fallback reviews output:\n%s", out)
	}
	requests := ts.snapshot()
	if len(requests) != 2 || requests[0].path != cliTestPath("/reviews") || requests[1].path != cliTestPath("/facts/f_1") {
		t.Fatalf("requests = %+v, want reviews then fact depth", requests)
	}
}

// ---- errors ----

func TestCLIAPIError(t *testing.T) {
	ts, srv := newCLITestServer(t, cliFullRoutes(t))
	ts.setStatus(cliTestPath("/board"), http.StatusInternalServerError)
	out, errOut, code := runCLITest(t, srv, "board")
	if code != 1 {
		t.Fatalf("exit = %d, want 1 (stderr=%q out=%q)", code, errOut, out)
	}
	if !strings.Contains(errOut, "error=500") {
		t.Fatalf("stderr = %q, want error=500 line", errOut)
	}
	// A direct API error keeps the `<status> <body>` shape: the wrapper text is
	// only for callers that add context (facts --ids names the failed id).
	if !strings.HasPrefix(errOut, "error=500 ") || strings.HasPrefix(errOut, "error=request") {
		t.Fatalf("direct API error shape changed: %q", errOut)
	}
	if strings.Contains(errOut, cliTestToken) {
		t.Fatalf("error leaked the token: %q", errOut)
	}
}

func TestCLIConfigMissing(t *testing.T) {
	var out, errOut bytes.Buffer
	code := runCLIWithEnv([]string{"board"}, &out, &errOut, func(string) string { return "" })
	if code != 2 {
		t.Fatalf("exit = %d, want 2", code)
	}
	if !strings.Contains(errOut.String(), "error=config") {
		t.Fatalf("stderr = %q, want error=config", errOut.String())
	}
	if out.Len() != 0 {
		t.Fatalf("stdout = %q, want empty", out.String())
	}
}

func TestCLIUnknownVerbReturnsFalse(t *testing.T) {
	for _, args := range [][]string{
		nil,
		{"--addr", "127.0.0.1:0"},
		{"serve"},
		{"BOARD"},
		{"boardx"},
	} {
		if maybeRunCLI(args) {
			t.Fatalf("maybeRunCLI(%v) = true, want false", args)
		}
	}
}

func TestCLIInvalidArguments(t *testing.T) {
	_, srv := newCLITestServer(t, cliFullRoutes(t))
	for _, args := range [][]string{
		{"board", "--nope"},
		{"board", "extra"},
		{"facts", "--limit", "-1"},
		{"changes", "--since", "abc"},
	} {
		_, errOut, code := runCLITest(t, srv, args...)
		if code != 2 || !strings.Contains(errOut, "error=invalid_args") {
			t.Fatalf("%v: code=%d stderr=%q", args, code, errOut)
		}
	}
}

// ---- wake ----

func TestCLIWakeSingleRoundOfRequests(t *testing.T) {
	ts, srv := newCLITestServer(t, cliFullRoutes(t))
	out, errOut, code := runCLITest(t, srv, "wake", "--intent", "in_1")
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, errOut)
	}
	if len(out) > cliWakeMaxBytes {
		t.Fatalf("wake output = %d bytes, want <= %d", len(out), cliWakeMaxBytes)
	}
	cliAssertTrailer(t, out, true, "cur-focus-1")
	cliAssertModelReadable(t, out)
	for _, section := range []string{"## board", "## focus", "## readiness"} {
		if !strings.Contains(out, section+"\n") {
			t.Fatalf("wake output missing section %q:\n%s", section, out)
		}
	}
	// A digest that lost no rows prints no section-drop notice.
	if strings.Contains(out, "type=notice\tsection=") {
		t.Fatalf("complete wake digest printed a section drop notice:\n%s", out)
	}
	requests := ts.snapshot()
	if len(requests) != 3 {
		t.Fatalf("wake made %d requests (%+v), want exactly one round of 3", len(requests), requests)
	}
	seen := map[string]int{}
	for _, r := range requests {
		seen[r.path]++
	}
	for _, path := range []string{
		cliTestPath("/board"), cliTestPath("/focus"),
		cliTestPath("/intents/in_1/readiness"),
	} {
		if seen[path] != 1 {
			t.Fatalf("wake read %s %d times, want 1 (%+v)", path, seen[path], requests)
		}
	}

	// Without an intent, only board is readable: one request, and the
	// two direction sections say why they are skipped instead of failing.
	ts2, srv2 := newCLITestServer(t, cliFullRoutes(t))
	base := srv2.URL + cliTestPathPrefix
	noSelf := func(key string) string {
		if key == "SAKER_SELF" {
			return ""
		}
		return cliTestEnv(base)(key)
	}
	out, _, code = runCLITestEnv(t, srv2, noSelf, "wake")
	if code != 0 {
		t.Fatalf("wake without intent exit = %d", code)
	}
	if n := len(ts2.snapshot()); n != 1 {
		t.Fatalf("wake without intent made %d requests, want 1", n)
	}
	if !strings.Contains(out, "跳过焦点") || !strings.Contains(out, "跳过 readiness") {
		t.Fatalf("wake without intent should explain skipped sections:\n%s", out)
	}
}

// cliSectionNotice finds the section-drop notice for one wake section. It
// returns dropped=0 and index -1 when the section lost no rows.
func cliSectionNotice(t *testing.T, out, section string) (line string, dropped, idx int) {
	t.Helper()
	prefix := "type=notice\tsection=" + section + "\t"
	for i, l := range cliLines(out) {
		if !strings.HasPrefix(l, prefix) {
			continue
		}
		n, err := strconv.Atoi(cliFieldValue(l, "dropped"))
		if err != nil {
			t.Fatalf("section notice dropped = %q: %v", l, err)
		}
		return l, n, i
	}
	return "", 0, -1
}

// A wake section that loses rows says so right after that section, so the cut is
// attributed to the section that lost rows instead of leaving the reader to
// guess which of board/focus/readiness was incomplete. The notice is written
// with the spare total budget after the section cap is restored (a notice must
// never be dropped by the cap it reports), and the trailer cursor rule is
// unchanged: a display cut empties next_cursor while has_more keeps the focus
// page's answer. Each subtest makes exactly one section too large.
func TestCLIWakeSectionDropNotices(t *testing.T) {
	t.Run("board", func(t *testing.T) {
		view := board.View{
			Intents: board.Counts{Total: 300, Pending: 300},
			RecentFindings: func() []board.Item {
				items := make([]board.Item, 0, 200)
				for i := 0; i < 200; i++ {
					items = append(items, board.Item{
						ID: fmt.Sprintf("f_%d", i), Kind: "vuln",
						Origin: "declared", Title: strings.Repeat("B", 120),
					})
				}
				return items
			}(),
		}
		routes := cliFullRoutes(t)
		routes[cliTestPath("/board")] = cliBoardJSON(t, view)
		_, srv := newCLITestServer(t, routes)
		out, errOut, code := runCLITest(t, srv, "wake", "--intent", "in_1")
		if code != 0 {
			t.Fatalf("exit = %d, stderr = %s", code, errOut)
		}
		cliAssertClipped(t, out, true, "cur-focus-1")
		_, dropped, idx := cliSectionNotice(t, out, "board")
		if dropped <= 0 {
			t.Fatalf("board section dropped no rows, test fixture too small:\n%s", out)
		}
		boardIdx := cliLineIndex(t, out, "## board")
		focusIdx := cliLineIndex(t, out, "## focus")
		if idx <= boardIdx || idx >= focusIdx {
			t.Fatalf("board notice at line %d, want between ## board (%d) and ## focus (%d):\n%s", idx, boardIdx, focusIdx, out)
		}
		if _, _, i := cliSectionNotice(t, out, "focus"); i >= 0 {
			t.Fatalf("focus section fit but printed a drop notice:\n%s", out)
		}
		if _, _, i := cliSectionNotice(t, out, "readiness"); i >= 0 {
			t.Fatalf("readiness section fit but printed a drop notice:\n%s", out)
		}
		truncated, total, hasMore, cursor := cliTrailer(t, out)
		if !truncated || !hasMore || cursor != "" {
			t.Fatalf("trailer = truncated=%t has_more=%t next_cursor=%q, want cut with focus has_more kept and cursor empty", truncated, hasMore, cursor)
		}
		if total != dropped {
			t.Fatalf("trailer dropped=%d, section notices sum to %d; every dropped row must be attributed", total, dropped)
		}
	})

	t.Run("focus", func(t *testing.T) {
		facts := make([]retrieval.FocusFact, 0, 10)
		for i := 0; i < 10; i++ {
			facts = append(facts, retrieval.FocusFact{
				ID: fmt.Sprintf("f_%d", i), Kind: "vuln", Title: "焦点事实",
				Summary: strings.Repeat("焦", 300), Temperature: "hot",
				Reasons: []string{"required"}, ClaimVersion: 2,
				Query: fmt.Sprintf("/api/facts/f_%d", i),
			})
		}
		focus := retrieval.FocusPage{
			Intent: "in_1", Layer: "focus", Hot: len(facts),
			Facts: facts,
			PageInfo: retrieval.PageInfo{
				HasMore: true, NextCursor: "cur-wake-focus", Total: len(facts),
				Version: store.ReadVersion{Epoch: "ep", Seq: 5},
			},
		}
		raw, err := json.Marshal(focus)
		if err != nil {
			t.Fatal(err)
		}
		routes := cliFullRoutes(t)
		routes[cliTestPath("/focus")] = string(raw)
		_, srv := newCLITestServer(t, routes)
		out, errOut, code := runCLITest(t, srv, "wake", "--intent", "in_1")
		if code != 0 {
			t.Fatalf("exit = %d, stderr = %s", code, errOut)
		}
		_, dropped, idx := cliSectionNotice(t, out, "focus")
		if dropped <= 0 {
			t.Fatalf("focus section dropped no rows, test fixture too small:\n%s", out)
		}
		focusIdx := cliLineIndex(t, out, "## focus")
		readyIdx := cliLineIndex(t, out, "## readiness")
		if idx <= focusIdx || idx >= readyIdx {
			t.Fatalf("focus notice at line %d, want between ## focus (%d) and ## readiness (%d):\n%s", idx, focusIdx, readyIdx, out)
		}
		for _, fit := range []string{"board", "readiness"} {
			if _, _, i := cliSectionNotice(t, out, fit); i >= 0 {
				t.Fatalf("%s section fit but printed a drop notice:\n%s", fit, out)
			}
		}
		truncated, total, hasMore, cursor := cliTrailer(t, out)
		if !truncated || !hasMore || cursor != "" {
			t.Fatalf("trailer = truncated=%t has_more=%t next_cursor=%q, want cut with focus has_more kept and cursor empty", truncated, hasMore, cursor)
		}
		if total != dropped {
			t.Fatalf("trailer dropped=%d, section notices sum to %d; every dropped row must be attributed", total, dropped)
		}
	})

	t.Run("readiness", func(t *testing.T) {
		premises := make([]map[string]any, 0, 120)
		for i := 0; i < 120; i++ {
			premises = append(premises, map[string]any{
				"id": fmt.Sprintf("f_%d", i), "title": "前提", "claim_version": 1,
				"status": "recorded", "integrity": "none",
			})
		}
		raw, err := json.Marshal(map[string]any{"intent_id": "in_1", "premises": premises})
		if err != nil {
			t.Fatal(err)
		}
		routes := cliFullRoutes(t)
		routes[cliTestPath("/intents/in_1/readiness")] = string(raw)
		_, srv := newCLITestServer(t, routes)
		out, errOut, code := runCLITest(t, srv, "wake", "--intent", "in_1")
		if code != 0 {
			t.Fatalf("exit = %d, stderr = %s", code, errOut)
		}
		_, dropped, idx := cliSectionNotice(t, out, "readiness")
		if dropped <= 0 {
			t.Fatalf("readiness section dropped no rows, test fixture too small:\n%s", out)
		}
		readyIdx := cliLineIndex(t, out, "## readiness")
		trailerIdx := len(cliLines(out)) - 4
		if idx <= readyIdx || idx >= trailerIdx {
			t.Fatalf("readiness notice at line %d, want after ## readiness (%d) and before the trailer (%d):\n%s", idx, readyIdx, trailerIdx, out)
		}
		for _, fit := range []string{"board", "focus"} {
			if _, _, i := cliSectionNotice(t, out, fit); i >= 0 {
				t.Fatalf("%s section fit but printed a drop notice:\n%s", fit, out)
			}
		}
		truncated, total, hasMore, cursor := cliTrailer(t, out)
		if !truncated || !hasMore || cursor != "" {
			t.Fatalf("trailer = truncated=%t has_more=%t next_cursor=%q, want cut with focus has_more kept and cursor empty", truncated, hasMore, cursor)
		}
		if total != dropped {
			t.Fatalf("trailer dropped=%d, section notices sum to %d; every dropped row must be attributed", total, dropped)
		}
		// The readiness top notice (no pagination / HTTP read path) still
		// rides the section even when rows were dropped.
		if !strings.Contains(out, "type=notice\tintent=in_1\ttext=readiness 不分页") {
			t.Fatalf("readiness section lost its top notice:\n%s", out)
		}
	})
}

// ---- byte caps ----

func TestCLIOutputByteCaps(t *testing.T) {
	// A board with far more rows than cliMaxBytes can hold must be clipped, not
	// dumped: the model reads every byte of this output.
	view := board.View{
		Intents: board.Counts{Total: 300, Pending: 300},
		RecentFindings: func() []board.Item {
			items := make([]board.Item, 0, 200)
			for i := 0; i < 200; i++ {
				items = append(items, board.Item{
					ID: fmt.Sprintf("f_%d", i), Kind: "vuln",
					Origin: "declared", Title: strings.Repeat("B", 120),
				})
			}
			return items
		}(),
	}
	b, err := json.Marshal(struct {
		board.View
		ProjectPaused bool `json:"project_paused"`
	}{View: view})
	if err != nil {
		t.Fatal(err)
	}
	_, srv := newCLITestServer(t, map[string]string{cliTestPath("/board"): string(b)})
	out, errOut, code := runCLITest(t, srv, "board")
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, errOut)
	}
	if len(out) > cliMaxBytes {
		t.Fatalf("board output = %d bytes, want <= %d", len(out), cliMaxBytes)
	}
	// The board has no server pagination; a display cut must not turn that into
	// has_more=true. The trailer reports truncated/dropped separately.
	cliAssertClipped(t, out, false, "")

	// The wake digest has its own, larger cap.
	_, wakeSrv := newCLITestServer(t, map[string]string{
		cliTestPath("/board"):                  string(b),
		cliTestPath("/focus"):                  cliFocusFixture(t),
		cliTestPath("/intents/in_1/readiness"): cliReadinessFixture,
	})
	out, errOut, code = runCLITest(t, wakeSrv, "wake", "--intent", "in_1")
	if code != 0 {
		t.Fatalf("wake exit = %d, stderr = %s", code, errOut)
	}
	if len(out) > cliWakeMaxBytes {
		t.Fatalf("wake output = %d bytes, want <= %d", len(out), cliWakeMaxBytes)
	}
	// wake has no pagination of its own; has_more/next_cursor come from the focus
	// section (the fixture's server page has_more=true). The board cut still
	// empties next_cursor, so the focus cursor it would skip rows with is gone.
	cliAssertClipped(t, out, true, "cur-focus-1")
}

// A clipped page must keep display truncation apart from server pagination.
// Before this fix finish rewrote has_more to true whenever the body was cut, so
// a server page with has_more=false that did not fit the display budget looked
// like "there is another page"; the server's cursor was also still advertised
// in the focus_page body row even though the trailer had dropped it.
func TestCLIPaginatedTruncationSeparatesPagination(t *testing.T) {
	cases := []struct {
		name   string
		args   []string
		path   string
		make   func(*testing.T, bool, string) string
		cursor string
	}{
		{"focus", []string{"focus", "--intent", "in_1", "--limit", "80"}, cliTestPath("/focus"), cliBigFocusFixture, "cur-big-focus"},
		{"facts", []string{"facts", "--limit", "80"}, cliTestPath("/facts"), cliBigFactsFixture, "cur-big-facts"},
		{"changes", []string{"changes", "--limit", "400"}, cliTestPath("/changes"), cliBigChangesFixture, "cur-big-chg"},
	}
	for _, tc := range cases {
		for _, hasMore := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/has_more_%t", tc.name, hasMore), func(t *testing.T) {
				cursor := ""
				if hasMore || tc.name == "changes" {
					// The changes API returns a cursor even when has_more=false
					// (it points at the watermark). A display cut must still not
					// advertise it.
					cursor = tc.cursor
				}
				_, srv := newCLITestServer(t, map[string]string{
					tc.path: tc.make(t, hasMore, cursor),
				})
				out, errOut, code := runCLITest(t, srv, tc.args...)
				if code != 0 {
					t.Fatalf("exit = %d, stderr = %s", code, errOut)
				}
				if len(out) > cliMaxBytes {
					t.Fatalf("output = %d bytes, want <= %d", len(out), cliMaxBytes)
				}
				cliAssertClipped(t, out, hasMore, tc.cursor)
			})
		}
	}
}

// The changes API returns a watermark cursor even when has_more=false. A complete
// body must forward that cursor verbatim: only a display cut empties next_cursor.
func TestCLICompleteChangesPageKeepsWatermarkCursor(t *testing.T) {
	page := retrieval.ChangePage{
		Changes: []store.Change{{
			Seq: 3, Transaction: "tx", Kind: "fact", ID: "f_1", Version: 2,
			Operation: "update", At: cliTestTime(),
		}},
		NextCursor: "cur-chg-end", HasMore: false,
		HighWatermark: store.ReadVersion{Epoch: "ep", Seq: 5}, Pending: 0,
	}
	b, err := json.Marshal(page)
	if err != nil {
		t.Fatal(err)
	}
	_, srv := newCLITestServer(t, map[string]string{cliTestPath("/changes"): string(b)})
	out, errOut, code := runCLITest(t, srv, "changes")
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, errOut)
	}
	cliAssertTrailer(t, out, false, "cur-chg-end")
}

// ---- field cleanup ----

// The session shell exports SAKER_BIN so a model can call the read verbs without
// guessing where the binary is; the script is regenerated when the path changes
// and carries no credential.
func TestCLISessionEnvExportsSakerBin(t *testing.T) {
	content := sessionEnvContent()
	if strings.Contains(content, sakerBinPlaceholder) {
		t.Fatalf("session env still carries the placeholder:\n%s", content)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Skipf("os.Executable: %v", err)
	}
	if abs, absErr := filepath.Abs(exe); absErr == nil {
		exe = abs
	}
	want := "SAKER_BIN=" + shellSingleQuote(filepath.ToSlash(exe)) + "\n"
	if !strings.Contains(content, want) {
		t.Fatalf("session env missing %q:\n%s", want, content)
	}
	if !strings.Contains(content, "export SAKER_BIN") {
		t.Fatalf("session env does not export SAKER_BIN:\n%s", content)
	}
	if strings.Contains(content, cliTestToken) {
		t.Fatalf("session env script embeds a credential")
	}
}

func TestCLIFieldCleanup(t *testing.T) {
	out := cliRecord("x", "a", "line1\nline2\tcol\r\n\x1b[31mred\x1b[0m", "b", strings.Repeat("界", 100))
	if strings.ContainsAny(out, "\n\r\x1b") {
		t.Fatalf("record still carries line/ANSI bytes: %q", out)
	}
	if !strings.Contains(out, "line1 line2 col") || !strings.Contains(out, "red") {
		t.Fatalf("record did not flatten/clean values: %q", out)
	}
	fields := strings.Split(out, "\t")
	last := fields[len(fields)-1]
	if !strings.HasPrefix(last, "b=") {
		t.Fatalf("last field = %q", last)
	}
	if got := utf8.RuneCountInString(strings.TrimPrefix(last, "b=")); got > cliFieldRunes {
		t.Fatalf("clipped field = %d runes, want <= %d", got, cliFieldRunes)
	}
	if cliParseToken("Authorization: Bearer abc") != "abc" || cliParseToken("Bearer abc") != "abc" || cliParseToken(" raw ") != "raw" {
		t.Fatal("cliParseToken shapes mismatch")
	}
}
