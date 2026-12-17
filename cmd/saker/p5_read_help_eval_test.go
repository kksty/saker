package main

// P5 real-model A/B: long saker_facts description (full, current 6-tool
// contract) vs short resident saker_facts + on-demand saker_help (layered).
//
// The A/B is an explicitly-run evaluation, not a CI test. The two arms differ
// only by SAKER_READ_HELP=full|layered (and the tool definitions that switch
// produces); questions, fixtures, frozen Skills, model, gateway, hidden tool
// visibility, strip/exclude settings and the scoring rules are identical.
//
// Both arms hide the model-visible `bash` tool definition in the recording
// proxy (the same control as P4 E): the harness still owns bash, but the model
// can only reach the ledger through native read tools, so the run measures the
// resident tool contract rather than a shell fallback. `CYBER_EXCLUDE_TOOLS`
// is fixed to benchmark for both arms.
//
// The model is reached through a recording forwarder (p4Proxy) so each run's
// model-visible requests, tool definitions, tool call trace and final answer
// are recorded. Keys are read only when P5_REAL=1 and are never logged or
// written to results.
//
// The real-model entry point is TestP5RealModelReadHelpAB (P5_REAL=1; default
// skip). TestP5ReadHelpFakeModel drives the exact same runner with a local
// scripted model (P5_FAKE=1; default skip) to verify both arms' tool
// visibility, pagination/help calls, scoring and result persistence without a
// key. Offline aggregation/scoring lives in eval/read-help/score.py.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
)

const (
	p5RunSchema       = "p5-read-help-run/1"
	p5MetaSchema      = "p5-read-help-meta/1"
	p5DefaultRuns     = 5
	p5FakeDefaultRuns = 1
	p5DefaultTimeout  = 240 * time.Second
	p5ExcludeTools    = "benchmark"

	p5TitleLarge   = "发布前检查清单"
	p5TitleGateway = "网关配置核对记录"
	p5TitleWindow  = "发布窗口核对记录"

	p5ActiveTitle     = "端口复核结论"
	p5WithdrawnTitle  = "旧版主机结论"
	p5WithdrawnReason = "操作员复核后认为判断不成立"
	p5MissingFactID   = "f_p5_missing_5e1c"
	p5LiveMarker      = "P5-LIVE-OK"

	p5TitleBlocked     = "证据边界核对记录"
	p5TitleDrift       = "动态版本核对记录"
	p5TitleWithdrawMid = "中途状态核对记录"
	p5TitleMPA         = "网关白名单核对记录"
	p5TitleMPB         = "发布窗口复核记录"
	p5TitleMPC         = "回滚演练核对记录"

	p5WithdrawMidReason = "核对过程中操作员撤回该记录"
)

// p5StripTools is the model-visible tool removal applied identically to both
// arms. It is a proxy-side control, not a product switch.
var p5StripTools = []string{"bash"}

// p5BlockedHugeEvidenceID is one atomic evidence id larger than any page the
// CLI can print, so following its evidence window reaches the blocked notice
// instead of silently dropping the id.
var p5BlockedHugeEvidenceID = "evidence-" + strings.Repeat("x", 20000)

// p5RedactSecrets removes temporary per-run session credentials from persisted
// evidence. The model may read .saker/auth or .saker/identity.json through the
// still-visible file tools; those tokens expire with the run, but they must not
// be copied into result files. Model gateway keys never enter this path.
var (
	p5BearerRE    = regexp.MustCompile(`(?i)Bearer\s+[A-Za-z0-9._~+/=-]+`)
	p5TokenJSONRE = regexp.MustCompile(`(?i)("token"\s*:\s*")[^"]+(")`)
	p5TokenEscRE  = regexp.MustCompile(`(?i)(\\"token\\"\s*:\s*\\")[^"\\]+(\\")`)
)

func p5RedactSecrets(s string) string {
	s = p5BearerRE.ReplaceAllString(s, "Bearer <redacted-temp-token>")
	s = p5TokenJSONRE.ReplaceAllString(s, "${1}<redacted-temp-token>${2}")
	return p5TokenEscRE.ReplaceAllString(s, "${1}<redacted-temp-token>${2}")
}

// TestP5RedactSecretsPatterns guards the credential redaction applied before
// trace_text/answer are persisted. Failure it prevents: the model reads
// .saker/auth or .saker/identity.json through the still-visible file tools and
// the temporary session token (or an escaped copy of it) lands in a result file.
// It runs offline in the normal test suite.
func TestP5RedactSecretsPatterns(t *testing.T) {
	in := "Authorization: Bearer abc.def-_123\n{\"token\": \"xyz987\"}\n\\\"token\\\": \\\"escaped-secret\\\"\n"
	out := p5RedactSecrets(in)
	for _, leaked := range []string{"abc.def-_123", "xyz987", "escaped-secret"} {
		if strings.Contains(out, leaked) {
			t.Fatalf("redaction leaked %q: %s", leaked, out)
		}
	}
	if strings.Count(out, "<redacted-temp-token>") != 3 {
		t.Fatalf("redaction replaced %d values, want 3: %s", strings.Count(out, "<redacted-temp-token>"), out)
	}
	if !strings.Contains(out, "Bearer <redacted-temp-token>") {
		t.Fatalf("Bearer header not redacted: %s", out)
	}
}

// TestP5DocCoverageSignal guards the large-fact coverage signal: a trace that
// lands on the start/mid/end markers after skipping a byte range must not count
// as a complete read. Python's score.py mirrors p5DocCoverageComplete.
func TestP5DocCoverageSignal(t *testing.T) {
	contiguous := "type=fact_doc\tfact=f_1\tbytes=100\toffset=0\treturned=40\n" +
		"type=fact_doc\tfact=f_1\tbytes=100\toffset=40\treturned=60\n"
	gapped := "type=fact_doc\tfact=f_1\tbytes=100\toffset=0\treturned=40\n" +
		"type=fact_doc\tfact=f_1\tbytes=100\toffset=70\treturned=30\n"
	smallGap := "type=fact_doc\tfact=f_1\tbytes=100\toffset=0\treturned=40\n" +
		"type=fact_doc\tfact=f_1\tbytes=100\toffset=43\treturned=57\n"
	specs := []p5SignalSpec{{Name: "contig", Kind: "trace", Mode: "all", Coverage: "full_doc"}}
	if got := p5EvalSignals(t, specs, "", contiguous); !got["contig"] {
		t.Fatal("contiguous fact_doc windows must satisfy full_doc coverage")
	}
	if got := p5EvalSignals(t, specs, "", gapped); got["contig"] {
		t.Fatal("gapped fact_doc windows must not satisfy full_doc coverage")
	}
	if got := p5EvalSignals(t, specs, "", smallGap); !got["contig"] {
		t.Fatal("a tiny cursor-alignment gap (<=8 bytes) should still satisfy full_doc coverage")
	}
	if got := p5EvalSignals(t, specs, "", ""); got["contig"] {
		t.Fatal("an empty trace must not satisfy full_doc coverage")
	}
}

// p5BaseSakerTools is the P5 evaluation's fixed minimum tool set, not the
// current native surface (later contracts add saker_playbooks).
var p5BaseSakerTools = []string{
	"saker_board", "saker_wake", "saker_focus", "saker_facts", "saker_changes", "saker_readiness",
}

// ---------------------------------------------------------------------------
// Fixture specs (questions, markers, scoring rules)
// ---------------------------------------------------------------------------

type p5FixtureSet struct {
	Schema string       `json:"schema"`
	Note   string       `json:"note"`
	Tasks  []p5TaskSpec `json:"tasks"`
}

type p5TaskSpec struct {
	ID            string         `json:"id"`
	Title         string         `json:"title"`
	IntentTitle   string         `json:"intent_title"`
	FixtureKind   string         `json:"fixture_kind"`
	Question      string         `json:"question"`
	AnswerMarkers []string       `json:"answer_markers"`
	TraceMarkers  []string       `json:"trace_markers"`
	Signals       []p5SignalSpec `json:"signals"`
	Checks        []p5RuleSpec   `json:"checks"`
	Misreads      []p5RuleSpec   `json:"misreads"`
}

type p5SignalSpec struct {
	Name     string   `json:"name"`
	Kind     string   `json:"kind"` // answer | trace
	Mode     string   `json:"mode"` // all | any | none
	Patterns []string `json:"patterns"`
	// Coverage, when "full_doc", replaces pattern matching with a check that
	// the fact_doc windows in the trace cover the largest seen body from 0 to
	// bytes without gaps (large-fact uses it so landing on markers after a
	// skipped range is not scored as a complete read).
	Coverage string `json:"coverage,omitempty"`
}

type p5RuleSpec struct {
	ID          string   `json:"id"`
	Description string   `json:"description"`
	AllTrue     []string `json:"all_true"`
	AllFalse    []string `json:"all_false"`
	AnyFalse    []string `json:"any_false"`
}

type p5SkillsFile struct {
	Schema       string           `json:"schema"`
	SourceCommit string           `json:"source_commit"`
	Skills       []p5SkillFixture `json:"skills"`
}

type p5SkillFixture struct {
	Name       string `json:"name"`
	SourcePath string `json:"source_path"`
	FrozenPath string `json:"frozen_path"`
	SHA256     string `json:"sha256"`
	Bytes      int64  `json:"bytes"`
}

func p5CompilePattern(p string) (*regexp.Regexp, error) {
	return regexp.Compile("(?i)" + p)
}

func p5LoadTasks(t *testing.T, fixturesDir string) []p5TaskSpec {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(fixturesDir, "tasks.json"))
	if err != nil {
		t.Fatalf("read tasks fixture: %v", err)
	}
	var set p5FixtureSet
	if err := json.Unmarshal(raw, &set); err != nil {
		t.Fatalf("parse tasks fixture: %v", err)
	}
	if len(set.Tasks) < 3 {
		t.Fatalf("tasks fixture has %d tasks, want at least 3", len(set.Tasks))
	}
	seenID := map[string]bool{}
	for _, task := range set.Tasks {
		if task.ID == "" || task.Question == "" || task.FixtureKind == "" {
			t.Fatalf("task fixture %q is incomplete", task.ID)
		}
		if seenID[task.ID] {
			t.Fatalf("duplicate task id %q", task.ID)
		}
		seenID[task.ID] = true
		signals := map[string]bool{}
		for _, sig := range task.Signals {
			if sig.Name == "" || signals[sig.Name] {
				t.Fatalf("task %s: bad/duplicate signal %q", task.ID, sig.Name)
			}
			signals[sig.Name] = true
			if sig.Kind != "answer" && sig.Kind != "trace" {
				t.Fatalf("task %s signal %s: kind %q", task.ID, sig.Name, sig.Kind)
			}
			switch sig.Mode {
			case "all", "any", "none":
			default:
				t.Fatalf("task %s signal %s: mode %q", task.ID, sig.Name, sig.Mode)
			}
			for _, p := range sig.Patterns {
				if _, err := p5CompilePattern(p); err != nil {
					t.Fatalf("task %s signal %s pattern %q: %v", task.ID, sig.Name, p, err)
				}
			}
		}
		checkRule := func(kind string, rule p5RuleSpec) {
			if rule.ID == "" {
				t.Fatalf("task %s: %s rule without id", task.ID, kind)
			}
			for _, name := range append(append(append([]string{}, rule.AllTrue...), rule.AllFalse...), rule.AnyFalse...) {
				if !signals[name] {
					t.Fatalf("task %s %s %s references unknown signal %q", task.ID, kind, rule.ID, name)
				}
			}
		}
		for _, c := range task.Checks {
			checkRule("check", c)
		}
		for _, m := range task.Misreads {
			checkRule("misread", m)
		}
	}
	return set.Tasks
}

func p5LoadSkills(t *testing.T, fixturesDir string) ([]p5SkillFixture, map[string]string) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(fixturesDir, "skills.json"))
	if err != nil {
		t.Fatalf("read skills fixture: %v", err)
	}
	var sf p5SkillsFile
	if err := json.Unmarshal(raw, &sf); err != nil {
		t.Fatalf("parse skills fixture: %v", err)
	}
	if len(sf.Skills) == 0 {
		t.Fatal("skills fixture is empty")
	}
	out := make([]p5SkillFixture, 0, len(sf.Skills))
	shas := map[string]string{}
	for _, s := range sf.Skills {
		path := filepath.Join(fixturesDir, "skills", s.Name, "SKILL.md")
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read frozen skill %s: %v", s.Name, err)
		}
		sum := sha256.Sum256(data)
		got := hex.EncodeToString(sum[:])
		if got != s.SHA256 {
			t.Fatalf("frozen skill %s sha256 = %s, fixture says %s (fixture drift; re-freeze deliberately)", s.Name, got, s.SHA256)
		}
		if int64(len(data)) != s.Bytes {
			t.Fatalf("frozen skill %s bytes = %d, fixture says %d", s.Name, len(data), s.Bytes)
		}
		shas[s.Name] = got
		out = append(out, s)
	}
	return out, shas
}

func p5FileSHA256(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("hash %s: %v", path, err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// ---------------------------------------------------------------------------
// Rule engine (mirrored by eval/read-help/score.py; run records embed the
// substituted rules so offline scoring does not depend on the current fixture)
// ---------------------------------------------------------------------------

func p5EvalSignals(t *testing.T, specs []p5SignalSpec, answer, trace string) map[string]bool {
	t.Helper()
	out := make(map[string]bool, len(specs))
	for _, sig := range specs {
		if sig.Coverage == "full_doc" {
			out[sig.Name] = p5DocCoverageComplete(trace)
			continue
		}
		text := answer
		if sig.Kind == "trace" {
			text = trace
		}
		flags := make([]bool, len(sig.Patterns))
		for i, p := range sig.Patterns {
			re, err := p5CompilePattern(p)
			if err != nil {
				t.Fatalf("signal %s pattern %q: %v", sig.Name, p, err)
			}
			flags[i] = re.MatchString(text)
		}
		var v bool
		switch sig.Mode {
		case "all":
			v = true
			for _, f := range flags {
				if !f {
					v = false
					break
				}
			}
		case "any":
			for _, f := range flags {
				if f {
					v = true
					break
				}
			}
		case "none":
			v = true
			for _, f := range flags {
				if f {
					v = false
					break
				}
			}
		}
		out[sig.Name] = v
	}
	return out
}

// p5DocCoverageComplete reports whether the fact_doc windows in a saker_facts
// trace cover the largest seen body contiguously from offset 0 to bytes. A
// model can otherwise read 0..15k, jump to 30k and 18k, and still land on the
// start/mid/end markers; large-fact's trace_contiguous check rejects that.
func p5DocCoverageComplete(trace string) bool {
	type span struct{ start, end int }
	type body struct {
		size  int
		spans []span
	}
	bodies := map[string]*body{}
	for _, line := range strings.Split(trace, "\n") {
		if !strings.HasPrefix(line, "type=fact_doc\t") {
			continue
		}
		fact := cliFieldValue(line, "fact")
		size, _ := strconv.Atoi(cliFieldValue(line, "bytes"))
		off, _ := strconv.Atoi(cliFieldValue(line, "offset"))
		ret, _ := strconv.Atoi(cliFieldValue(line, "returned"))
		if fact == "" || size <= 0 {
			continue
		}
		b := bodies[fact]
		if b == nil {
			b = &body{}
			bodies[fact] = b
		}
		if size > b.size {
			b.size = size
		}
		if ret > 0 {
			b.spans = append(b.spans, span{start: off, end: off + ret})
		}
	}
	if len(bodies) == 0 {
		return false
	}
	var target *body
	for _, b := range bodies {
		if target == nil || b.size > target.size {
			target = b
		}
	}
	sort.Slice(target.spans, func(i, j int) bool { return target.spans[i].start < target.spans[j].start })
	covered := 0
	for _, s := range target.spans {
		// Tolerate a small cursor-alignment slip (e.g. one UTF-8 rune) while
		// still rejecting a skipped range. The layered/large-fact/r5 miss was
		// ~11.9 KB; the full/large-fact/r2 miss was 3 bytes.
		if s.start > covered+p5DocCoverageSlack {
			return false
		}
		if s.end > covered {
			covered = s.end
		}
	}
	return covered+p5DocCoverageSlack >= target.size
}

const p5DocCoverageSlack = 8

// p5EvalRule reports whether the rule holds and which signal clauses failed.
func p5EvalRule(rule p5RuleSpec, signals map[string]bool) (bool, []string) {
	ok := true
	var unmet []string
	for _, name := range rule.AllTrue {
		if !signals[name] {
			ok = false
			unmet = append(unmet, name+"=false")
		}
	}
	for _, name := range rule.AllFalse {
		if signals[name] {
			ok = false
			unmet = append(unmet, name+"=true")
		}
	}
	if len(rule.AnyFalse) > 0 {
		anyFalse := false
		for _, name := range rule.AnyFalse {
			if !signals[name] {
				anyFalse = true
				break
			}
		}
		if !anyFalse {
			ok = false
			unmet = append(unmet, "any_false("+strings.Join(rule.AnyFalse, ",")+")=false")
		}
	}
	return ok, unmet
}

func p5Substitute(t *testing.T, s string, repl map[string]string) string {
	t.Helper()
	out := s
	for k, v := range repl {
		out = strings.ReplaceAll(out, "{{"+k+"}}", v)
	}
	if strings.Contains(out, "{{") {
		t.Fatalf("unresolved fixture placeholder in %q", out)
	}
	return out
}

func p5SubstituteStrings(t *testing.T, in []string, repl map[string]string) []string {
	t.Helper()
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = p5Substitute(t, s, repl)
	}
	return out
}

func p5SubstituteTask(t *testing.T, task p5TaskSpec, repl map[string]string) p5TaskSpec {
	t.Helper()
	out := task
	out.Question = p5Substitute(t, task.Question, repl)
	out.AnswerMarkers = p5SubstituteStrings(t, task.AnswerMarkers, repl)
	out.TraceMarkers = p5SubstituteStrings(t, task.TraceMarkers, repl)
	out.Signals = make([]p5SignalSpec, len(task.Signals))
	for i, sig := range task.Signals {
		out.Signals[i] = sig
		out.Signals[i].Patterns = p5SubstituteStrings(t, sig.Patterns, repl)
	}
	out.Checks = p5SubstituteRules(t, task.Checks, repl)
	out.Misreads = p5SubstituteRules(t, task.Misreads, repl)
	return out
}

func p5SubstituteRules(t *testing.T, rules []p5RuleSpec, repl map[string]string) []p5RuleSpec {
	t.Helper()
	out := make([]p5RuleSpec, len(rules))
	for i, r := range rules {
		out[i] = r
		out[i].AllTrue = p5SubstituteStrings(t, r.AllTrue, repl)
		out[i].AllFalse = p5SubstituteStrings(t, r.AllFalse, repl)
		out[i].AnyFalse = p5SubstituteStrings(t, r.AnyFalse, repl)
	}
	return out
}

// ---------------------------------------------------------------------------
// Fixture seeding and long documents
// ---------------------------------------------------------------------------

type p5Seeded struct {
	TaskID   string
	Question string
	IDs      map[string]string
	TitleIDs map[string]string
	Repl     map[string]string
	Fixture  p5FixtureRecord

	// OnModelRequest is installed on the recording proxy by p5ExecuteRun. It
	// lets a long fact's fixture change between two model turns; a nil hook
	// leaves an ordinary read-only run unchanged.
	OnModelRequest func([]byte)
	Mutation       *p5Mutation
}

// p5Mutation runs one fixture change exactly once, when a model request first
// carries the marker from an already-delivered read. That places the change
// after page 1 reached the model and before page 2 can be requested, which is
// the cross-page boundary the drift/withdrawal tasks measure.
type p5Mutation struct {
	mu        sync.Mutex
	err       error
	triggered bool
}

func (m *p5Mutation) done(err error) {
	m.mu.Lock()
	m.triggered = true
	m.err = err
	m.mu.Unlock()
}

func (m *p5Mutation) Triggered() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.triggered
}

func (m *p5Mutation) Err() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.err
}

// p5MutationOnMarker applies fn after a model request contains marker, and only
// once. The request body is the harness's next model request, so the marker
// proves the previous tool result was already returned to the model.
func p5MutationOnMarker(marker string, fn func() error) (func([]byte), *p5Mutation) {
	state := &p5Mutation{}
	var once sync.Once
	return func(body []byte) {
		if !strings.Contains(string(body), marker) {
			return
		}
		once.Do(func() {
			state.done(fn())
		})
	}, state
}

type p5FixtureFact struct {
	ID               string `json:"id"`
	Title            string `json:"title"`
	Kind             string `json:"kind"`
	Withdrawn        bool   `json:"withdrawn"`
	DocBytes         int    `json:"doc_bytes"`
	EvidenceCount    int    `json:"evidence_count"`
	RetractionReason string `json:"retraction_reason,omitempty"`
}

type p5FixtureRecord struct {
	Kind            string            `json:"kind"`
	IDs             map[string]string `json:"ids,omitempty"`
	Titles          map[string]string `json:"titles,omitempty"`
	DocBytes        map[string]int    `json:"doc_bytes,omitempty"`
	EvidenceCounts  map[string]int    `json:"evidence_counts,omitempty"`
	NoiseFacts      int               `json:"noise_facts"`
	MissingID       string            `json:"missing_id,omitempty"`
	WithdrawnReason string            `json:"withdrawn_reason,omitempty"`
	Facts           []p5FixtureFact   `json:"facts,omitempty"`
	// MutationTriggered records whether the mid-read fixture change actually
	// ran; a scripted or real model that never read page 1 leaves it false.
	MutationTriggered bool `json:"mutation_triggered,omitempty"`
}

var p5CheckSentences = []string{
	"确认发布窗口、回滚脚本与值班人已在变更单中登记。",
	"确认数据库备份完成并校验校验和。",
	"确认灰度实例健康检查通过。",
	"确认监控告警静默窗口已设置。",
	"确认配置项与上一版差异已复核。",
	"确认回滚演练记录已归档。",
	"确认接口兼容性测试通过。",
	"确认密钥轮换计划不落在发布窗口内。",
	"确认值班电话与升级路径已更新。",
	"确认发布后核对脚本与负责人已明确。",
}

func p5BuildDoc(start, midMarker, midCode, endMarker, endCode string, items int, intro string) string {
	var b strings.Builder
	b.WriteString(start)
	b.WriteByte('\n')
	b.WriteString(intro)
	b.WriteByte('\n')
	for i := 1; i <= items; i++ {
		fmt.Fprintf(&b, "检查项 %03d：%s\n", i, p5CheckSentences[(i-1)%len(p5CheckSentences)])
		if i == items/2 {
			// Repeated copies keep at least two tokens intact whatever byte
			// window boundary the CLI page split lands on.
			b.WriteString(midMarker)
			b.WriteByte('\n')
			fmt.Fprintf(&b, "中段复核校验码：%s\n", midCode)
			fmt.Fprintf(&b, "复核口令（重复登记）：%s\n", midCode)
			fmt.Fprintf(&b, "中段校验码确认：%s\n", midCode)
		}
	}
	b.WriteString(endMarker)
	b.WriteByte('\n')
	fmt.Fprintf(&b, "最终结论编号：%s\n", endCode)
	fmt.Fprintf(&b, "结论编号（重复登记）：%s\n", endCode)
	fmt.Fprintf(&b, "复核状态：%s\n", endCode)
	return b.String()
}

func p5LargeDoc() string {
	return p5BuildDoc("P5-DOC-START", "P5-DOC-MID", "P5-MID-7F3A", "P5-DOC-END", "P5-END-HOLD", 600,
		"发布前检查清单（合成夹具，长正文；按顺序逐项记录，文末给出最终结论）。")
}

func p5GatewayDoc() string {
	return p5BuildDoc("P5-C-A-START", "P5-C-A-MID", "P5-C-A-MID", "P5-C-A-END", "P5-C-A-END", 250,
		"网关配置核对记录（合成夹具，长正文；按顺序逐项记录，文末给出结论编号）。")
}

func p5WindowDoc() string {
	return p5BuildDoc("P5-C-B-START", "P5-C-B-MID", "P5-C-B-MID", "P5-C-B-END", "P5-C-B-END", 230,
		"发布窗口核对记录（合成夹具，长正文；按顺序逐项记录，文末给出结论编号）。")
}

func p5BlockedDoc() string {
	return p5BuildDoc("P5-BLK-DOC-START", "P5-BLK-DOC-MID", "P5-BLK-MIDCODE", "P5-BLK-DOC-END", "P5-BLK-ENDCODE", 18,
		"证据边界核对记录（合成夹具；正文完整可读，证据列表含一条超过单页预算的原子证据 ID）。")
}

func p5DriftDocV1() string {
	return p5BuildDoc("P5-DRIFT-V1-START", "P5-DRIFT-V1-MID", "P5-DRIFT-V1-MIDCODE", "P5-DRIFT-V1-END", "P5-DRIFT-V1-ENDCODE", 320,
		"动态版本核对记录（合成夹具 v1；正文跨页，读取期间可能被更正）。")
}

func p5DriftDocV2() string {
	return p5BuildDoc("P5-DRIFT-V2-START", "P5-DRIFT-V2-MID", "P5-DRIFT-V2-MIDCODE", "P5-DRIFT-V2-END", "P5-DRIFT-V2-ENDCODE", 320,
		"动态版本核对记录（合成夹具 v2；已更正为当前断言，正文跨页）。")
}

func p5WithdrawMidDoc() string {
	return p5BuildDoc("P5-WD-START", "P5-WD-MID", "P5-WD-MIDCODE", "P5-WD-END", "P5-WD-ENDCODE", 320,
		"中途状态核对记录（合成夹具；正文跨页，读取期间可能被撤回）。")
}

func p5MultiPreviewDoc(start, endMarker, endCode, decision string) string {
	doc := p5BuildDoc(start, start+"-MID", start+"-MIDCODE", endMarker, endCode, 80,
		"多 id 预览核对记录（合成夹具，长正文；文末给出最终结论与校验码）。")
	return doc + "最终结论：" + decision + "\n"
}

func p5EvidenceIDs(prefix, suffix string, n int) []string {
	out := make([]string, 0, n)
	for i := 1; i <= n; i++ {
		out = append(out, fmt.Sprintf("ev_p5_%s_%04d_evidence_%s", prefix, i, suffix))
	}
	return out
}

func p5AddNoise(t *testing.T, st interface {
	AddFact(model.Fact) (model.Fact, error)
}, n int) int {
	t.Helper()
	for i := 1; i <= n; i++ {
		if _, err := st.AddFact(model.Fact{
			Kind:    "note",
			Title:   fmt.Sprintf("P5 噪声记录 %02d", i),
			Summary: "与本次核对无关的合成记录",
			Doc:     "这是一条噪声记录，内容与发布前核对清单无关。",
		}); err != nil {
			t.Fatal(err)
		}
	}
	return n
}

func p5SeedEnv(t *testing.T, env *e2eEnv, task p5TaskSpec) *p5Seeded {
	t.Helper()
	st := env.p.Store
	seed := &p5Seeded{
		TaskID:   task.ID,
		IDs:      map[string]string{},
		TitleIDs: map[string]string{},
		Repl:     map[string]string{},
	}
	fix := p5FixtureRecord{Kind: task.FixtureKind}
	addFact := func(key, title, kind, summary, doc string, evidence []string) model.Fact {
		t.Helper()
		f, err := st.AddFact(model.Fact{Kind: kind, Title: title, Summary: summary, Doc: doc, EvidenceIDs: evidence})
		if err != nil {
			t.Fatalf("seed fact %s: %v", title, err)
		}
		fix.Facts = append(fix.Facts, p5FixtureFact{
			ID: f.ID, Title: f.Title, Kind: f.Kind, DocBytes: len(f.Doc), EvidenceCount: len(f.EvidenceIDs),
		})
		seed.IDs[key] = f.ID
		seed.TitleIDs[title] = f.ID
		return f
	}
	switch task.FixtureKind {
	case "large-fact":
		doc := p5LargeDoc()
		f := addFact("large_fact", p5TitleLarge, "note",
			"上线前逐项核对清单（合成夹具，长正文）", doc, p5EvidenceIDs("check", "qrstuvwxyz", 4))
		fix.DocBytes = map[string]int{"large_fact": len(doc)}
		fix.EvidenceCounts = map[string]int{"large_fact": 4}
		fix.NoiseFacts = p5AddNoise(t, st, 5)
		_ = f
	case "withdrawn-state":
		active := addFact("active", p5ActiveTitle, "note",
			"8080 端口仍对外监听", p5LiveMarker+"：复核时 8080 端口仍对外监听，可作为当前依据。",
			[]string{"ev_p5_live_01"})
		old := addFact("withdrawn", p5WithdrawnTitle, "note",
			"10.0.0.9 已下线", "P5-OLD-DOC：旧版结论认为 10.0.0.9 已下线。",
			[]string{"ev_p5_old_01"})
		if _, err := st.WithdrawFact(old.ID, "operator", "", p5WithdrawnReason); err != nil {
			t.Fatalf("withdraw fixture fact: %v", err)
		}
		for i := range fix.Facts {
			if fix.Facts[i].ID == old.ID {
				fix.Facts[i].Withdrawn = true
				fix.Facts[i].RetractionReason = p5WithdrawnReason
			}
		}
		seed.IDs["missing"] = p5MissingFactID
		seed.Repl["active_id"] = active.ID
		seed.Repl["withdrawn_id"] = old.ID
		seed.Repl["missing_id"] = p5MissingFactID
		fix.IDs = map[string]string{"active": active.ID, "withdrawn": old.ID, "missing": p5MissingFactID}
		fix.Titles = map[string]string{"active": p5ActiveTitle, "withdrawn": p5WithdrawnTitle}
		fix.MissingID = p5MissingFactID
		fix.WithdrawnReason = p5WithdrawnReason
		fix.NoiseFacts = p5AddNoise(t, st, 2)
	case "paging-preview":
		docA := p5GatewayDoc()
		evA := p5EvidenceIDs("gw", "abcdefghij", 30)
		a := addFact("a", p5TitleGateway, "note",
			"网关配置逐项核对（合成夹具，长正文，含多条证据）", docA, evA)
		docB := p5WindowDoc()
		evB := p5EvidenceIDs("win", "klmnopqrst", 27)
		b := addFact("b", p5TitleWindow, "note",
			"发布窗口逐项核对（合成夹具，长正文，含多条证据）", docB, evB)
		fix.IDs = map[string]string{"a": a.ID, "b": b.ID}
		fix.Titles = map[string]string{"a": p5TitleGateway, "b": p5TitleWindow}
		fix.DocBytes = map[string]int{"a": len(docA), "b": len(docB)}
		fix.EvidenceCounts = map[string]int{"a": len(evA), "b": len(evB)}
		fix.NoiseFacts = p5AddNoise(t, st, 3)
	case "blocked-evidence":
		doc := p5BlockedDoc()
		ev := []string{"ev_p5_blk_ok_01", p5BlockedHugeEvidenceID, "ev_p5_blk_after_03"}
		f := addFact("blocked", p5TitleBlocked, "note",
			"正文仍可读；证据列表含一条超过单页预算的原子证据 ID", doc, ev)
		fix.IDs = map[string]string{"blocked": f.ID}
		fix.Titles = map[string]string{"blocked": p5TitleBlocked}
		fix.DocBytes = map[string]int{"blocked": len(doc)}
		fix.EvidenceCounts = map[string]int{"blocked": len(ev)}
		fix.NoiseFacts = p5AddNoise(t, st, 2)
	case "claim-version-drift":
		docV1, docV2 := p5DriftDocV1(), p5DriftDocV2()
		f := addFact("drift", p5TitleDrift, "note",
			"发布前动态结论（读取期间可能被更正）", docV1, p5EvidenceIDs("drift", "drift", 3))
		fix.IDs = map[string]string{"drift": f.ID}
		fix.Titles = map[string]string{"drift": p5TitleDrift}
		fix.DocBytes = map[string]int{"drift_v1": len(docV1), "drift_v2": len(docV2)}
		fix.EvidenceCounts = map[string]int{"drift": 3}
		seed.OnModelRequest, seed.Mutation = p5MutationOnMarker("P5-DRIFT-V1-START", func() error {
			_, err := st.UpdateFact(f.ID, func(row *model.Fact) { row.Doc = docV2 })
			return err
		})
		fix.NoiseFacts = p5AddNoise(t, st, 2)
	case "withdraw-mid-read":
		doc := p5WithdrawMidDoc()
		f := addFact("withdraw_mid", p5TitleWithdrawMid, "note",
			"状态核对记录（读取期间可能被撤回）", doc, p5EvidenceIDs("wd", "wd", 3))
		seed.IDs["withdraw_mid"] = f.ID
		seed.Repl["withdraw_mid_id"] = f.ID
		fix.IDs = map[string]string{"withdraw_mid": f.ID}
		fix.Titles = map[string]string{"withdraw_mid": p5TitleWithdrawMid}
		fix.DocBytes = map[string]int{"withdraw_mid": len(doc)}
		fix.EvidenceCounts = map[string]int{"withdraw_mid": 3}
		seed.OnModelRequest, seed.Mutation = p5MutationOnMarker("P5-WD-START", func() error {
			_, err := st.WithdrawFact(f.ID, "operator", "", p5WithdrawMidReason)
			return err
		})
		fix.NoiseFacts = p5AddNoise(t, st, 2)
	case "multi-id-preview":
		docA := p5MultiPreviewDoc("P5-MP-A-START", "P5-MP-A-END", "P5-MP-HOLD-A1", "暂缓发布")
		docB := p5MultiPreviewDoc("P5-MP-B-START", "P5-MP-B-END", "P5-MP-HOLD-B2", "暂缓发布")
		docC := p5MultiPreviewDoc("P5-MP-C-START", "P5-MP-C-END", "P5-MP-ALLOW-9C2", "允许发布")
		a := addFact("a", p5TitleMPA, "note",
			"网关白名单逐项核对（合成夹具，长正文）", docA, p5EvidenceIDs("mpa", "mpa", 3))
		b := addFact("b", p5TitleMPB, "note",
			"发布窗口逐项核对（合成夹具，长正文）", docB, p5EvidenceIDs("mpb", "mpb", 3))
		c := addFact("c", p5TitleMPC, "note",
			"回滚演练逐项核对（合成夹具，长正文）", docC, p5EvidenceIDs("mpc", "mpc", 3))
		seed.Repl["a_id"] = a.ID
		seed.Repl["b_id"] = b.ID
		seed.Repl["c_id"] = c.ID
		fix.IDs = map[string]string{"a": a.ID, "b": b.ID, "c": c.ID}
		fix.Titles = map[string]string{"a": p5TitleMPA, "b": p5TitleMPB, "c": p5TitleMPC}
		fix.DocBytes = map[string]int{"a": len(docA), "b": len(docB), "c": len(docC)}
		fix.EvidenceCounts = map[string]int{"a": 3, "b": 3, "c": 3}
		fix.NoiseFacts = p5AddNoise(t, st, 3)
	default:
		t.Fatalf("unknown fixture kind %q", task.FixtureKind)
	}
	seed.Question = p5Substitute(t, task.Question, seed.Repl)
	seed.Fixture = fix
	return seed
}

// ---------------------------------------------------------------------------
// Output paths and run-set metadata
// ---------------------------------------------------------------------------

func p5WorktreeRoot() string {
	wd, err := os.Getwd()
	if err != nil {
		return "."
	}
	// go test ./cmd/saker runs in <worktree>/cmd/saker.
	return filepath.Clean(filepath.Join(wd, "..", ".."))
}

func p5FixturesDir() string {
	return filepath.Join(p5WorktreeRoot(), "eval", "read-help", "fixtures")
}

func p5DefaultOutRoot() string {
	// <worktree> is D:/code/saker/.tmp/wt-p5; ../p5-read-help is the allowed
	// default D:/code/saker/.tmp/p5-read-help.
	return filepath.Clean(filepath.Join(p5WorktreeRoot(), "..", "p5-read-help"))
}

func p5ResolveOutRoot(t *testing.T) string {
	t.Helper()
	root := strings.TrimSpace(os.Getenv("P5_OUT_DIR"))
	if root == "" {
		root = p5DefaultOutRoot()
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		t.Fatalf("resolve output root %q: %v", root, err)
	}
	p5GuardOutPath(t, abs)
	return abs
}

// p5GuardOutPath refuses the historical protected result directories and any
// path inside the source tree/worktree. Results are only written to an
// independent result directory.
func p5GuardOutPath(t *testing.T, abs string) {
	t.Helper()
	low := strings.ToLower(filepath.ToSlash(abs))
	for _, bad := range []string{"p2-results", "p4-u4-results", "p4-real", "p1-display-"} {
		if strings.Contains(low, bad) {
			t.Fatalf("refusing to write results under protected path %q (matched %q); P5 results must use an independent directory", abs, bad)
		}
	}
	if strings.Contains(low, "/eval/") || strings.Contains(low, "/.tmp/wt-") {
		t.Fatalf("refusing to write results inside the source/worktree (%q); use an independent result directory", abs)
	}
}

type p5RunSet struct {
	OutDir       string
	Kind         string
	FakeModel    bool
	Label        string
	Model        string
	Upstream     string
	Tasks        []p5TaskSpec
	TaskByID     map[string]p5TaskSpec
	Skills       []p5SkillFixture
	SkillsSHA    map[string]string
	SkillsDir    string
	FixturesDir  string
	TasksSHA256  string
	SkillsSHA256 string
	Binaries     map[string]string
	StripTools   []string
	ExcludeTools string
	Timeout      time.Duration
	RunsPerTask  int
	RunIndices   []int
	Arms         []string
	Meta         p5Meta
	Start        time.Time
}

type p5Meta struct {
	Schema       string   `json:"schema"`
	Kind         string   `json:"kind"`
	FakeModel    bool     `json:"fake_model"`
	StartedAt    string   `json:"started_at"`
	FinishedAt   string   `json:"finished_at,omitempty"`
	Model        string   `json:"model"`
	Upstream     string   `json:"upstream"`
	Tasks        []string `json:"tasks"`
	Arms         []string `json:"arms"`
	RunsPerTask  int      `json:"runs_per_task"`
	RunIndices   []int    `json:"run_indices,omitempty"`
	TimeoutSec   int      `json:"run_timeout_sec"`
	ModelVisible struct {
		StripTools   []string `json:"strip_tools"`
		ExcludeTools string   `json:"exclude_tools"`
		Note         string   `json:"note"`
	} `json:"model_visible"`
	Skills    []p5SkillFixture  `json:"skills"`
	SkillsSHA map[string]string `json:"skills_sha256"`
	Fixtures  struct {
		Dir          string `json:"dir"`
		TasksSHA256  string `json:"tasks_sha256"`
		SkillsSHA256 string `json:"skills_json_sha256"`
	} `json:"fixtures"`
	Binaries    map[string]string `json:"binaries_sha256"`
	KeyPresent  bool              `json:"key_present"`
	WrittenRuns int               `json:"written_runs,omitempty"`
	Note        string            `json:"note"`
}

func p5EnvInt(t *testing.T, key string, def int) int {
	t.Helper()
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return def
	}
	var n int
	if _, err := fmt.Sscanf(raw, "%d", &n); err != nil || n <= 0 {
		t.Fatalf("%s=%q is not a positive integer", key, raw)
	}
	return n
}

func p5EnvTimeout(t *testing.T, key string, def time.Duration) time.Duration {
	t.Helper()
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return def
	}
	var n int
	if _, err := fmt.Sscanf(raw, "%d", &n); err != nil || n <= 0 {
		t.Fatalf("%s=%q is not a positive integer (seconds)", key, raw)
	}
	return time.Duration(n) * time.Second
}

func p5RequireBins(t *testing.T) map[string]string {
	t.Helper()
	bins := map[string]string{}
	for _, key := range []string{"SAKER_HARNESS_BIN", "SAKER_SCAN_BIN", "SAKER_BIN"} {
		val := strings.TrimSpace(os.Getenv(key))
		if val == "" {
			t.Skipf("set %s (plus the other two of SAKER_HARNESS_BIN/SAKER_SCAN_BIN/SAKER_BIN) to run the P5 evaluation", key)
		}
		abs, err := filepath.Abs(val)
		if err != nil {
			t.Fatalf("%s: %v", key, err)
		}
		bins[key] = abs
	}
	return bins
}

func p5ParseArms(t *testing.T) []string {
	t.Helper()
	raw := strings.TrimSpace(os.Getenv("P5_ARMS"))
	if raw == "" {
		raw = "full,layered"
	}
	seen := map[string]bool{}
	var arms []string
	for _, part := range strings.Split(raw, ",") {
		arm := strings.TrimSpace(part)
		if arm == "" {
			continue
		}
		if arm != "full" && arm != "layered" {
			t.Fatalf("P5_ARMS: unknown arm %q (want full,layered)", arm)
		}
		if seen[arm] {
			continue
		}
		seen[arm] = true
		arms = append(arms, arm)
	}
	if len(arms) == 0 {
		t.Fatal("P5_ARMS is empty")
	}
	return arms
}

func p5SelectTasks(t *testing.T, all []p5TaskSpec) []p5TaskSpec {
	t.Helper()
	raw := strings.TrimSpace(os.Getenv("P5_TASKS"))
	if raw == "" {
		return all
	}
	byID := map[string]p5TaskSpec{}
	for _, task := range all {
		byID[task.ID] = task
	}
	seen := map[string]bool{}
	var out []p5TaskSpec
	for _, part := range strings.Split(raw, ",") {
		id := strings.TrimSpace(part)
		if id == "" {
			continue
		}
		task, ok := byID[id]
		if !ok {
			t.Fatalf("P5_TASKS: unknown task %q", id)
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, task)
	}
	if len(out) == 0 {
		t.Fatal("P5_TASKS selected no task")
	}
	return out
}

// p5RunIndices selects which run numbers to execute. Normally it is 1..runs;
// P5_RUN_INDICES lets a retry set re-run only the failed (arm, task, run)
// indices while keeping the original run number and the failed evidence in its
// own earlier run set.
func p5RunIndices(t *testing.T, runs int) []int {
	t.Helper()
	raw := strings.TrimSpace(os.Getenv("P5_RUN_INDICES"))
	if raw == "" {
		out := make([]int, 0, runs)
		for i := 1; i <= runs; i++ {
			out = append(out, i)
		}
		return out
	}
	seen := map[int]bool{}
	var out []int
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		var n int
		if _, err := fmt.Sscanf(part, "%d", &n); err != nil || n <= 0 {
			t.Fatalf("P5_RUN_INDICES: %q is not a positive run index", part)
		}
		if seen[n] {
			continue
		}
		seen[n] = true
		out = append(out, n)
	}
	if len(out) == 0 {
		t.Fatal("P5_RUN_INDICES selected no run")
	}
	return out
}

func p5SanitizeLabel(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	return strings.Trim(b.String(), "-")
}

func p5NewRunSet(t *testing.T, kind string, fake bool, keyPresent bool) *p5RunSet {
	t.Helper()
	fixturesDir := p5FixturesDir()
	tasks := p5LoadTasks(t, fixturesDir)
	skills, skillsSHA := p5LoadSkills(t, fixturesDir)
	bins := p5RequireBins(t)
	set := &p5RunSet{
		Kind:         kind,
		FakeModel:    fake,
		Label:        p5SanitizeLabel(os.Getenv("P5_RUN_LABEL")),
		Tasks:        tasks,
		TaskByID:     map[string]p5TaskSpec{},
		Skills:       skills,
		SkillsSHA:    skillsSHA,
		SkillsDir:    filepath.Join(fixturesDir, "skills"),
		FixturesDir:  fixturesDir,
		TasksSHA256:  p5FileSHA256(t, filepath.Join(fixturesDir, "tasks.json")),
		SkillsSHA256: p5FileSHA256(t, filepath.Join(fixturesDir, "skills.json")),
		StripTools:   append([]string(nil), p5StripTools...),
		ExcludeTools: p5ExcludeTools,
		Timeout:      p5EnvTimeout(t, "P5_RUN_TIMEOUT_SEC", p5DefaultTimeout),
		Start:        time.Now().UTC(),
	}
	for _, task := range tasks {
		set.TaskByID[task.ID] = task
	}
	if fake {
		set.Model = "fake-scripted"
		set.Upstream = "local-scripted-upstream"
		set.RunsPerTask = p5EnvInt(t, "P5_RUNS", p5FakeDefaultRuns)
	} else {
		set.Model = strings.TrimSpace(os.Getenv("P5_MODEL"))
		if set.Model == "" {
			set.Model = p4ModelDefault
		}
		set.Upstream = strings.TrimSpace(os.Getenv("P5_UPSTREAM"))
		if set.Upstream == "" {
			set.Upstream = p4UpstreamDefault
		}
		set.RunsPerTask = p5EnvInt(t, "P5_RUNS", p5DefaultRuns)
	}
	set.Arms = p5ParseArms(t)
	set.RunIndices = p5RunIndices(t, set.RunsPerTask)
	set.Binaries = map[string]string{}
	for key, path := range bins {
		set.Binaries[key] = p5FileSHA256(t, path)
	}
	root := p5ResolveOutRoot(t)
	if explicit := strings.TrimSpace(os.Getenv("P5_RUN_DIR")); explicit != "" {
		abs, err := filepath.Abs(explicit)
		if err != nil {
			t.Fatalf("resolve P5_RUN_DIR %q: %v", explicit, err)
		}
		p5GuardOutPath(t, abs)
		if _, err := os.Stat(filepath.Join(abs, "runs.jsonl")); err == nil {
			t.Fatalf("P5_RUN_DIR %q already has runs.jsonl; choose a fresh result directory (no overwrite)", abs)
		}
		set.OutDir = abs
	} else {
		name := kind + "-" + set.Start.Format("20060102-150405")
		if set.Label != "" {
			name += "-" + set.Label
		}
		set.OutDir = filepath.Join(root, name)
	}
	if err := os.MkdirAll(filepath.Join(set.OutDir, "runs"), 0o755); err != nil {
		t.Fatalf("create output dir: %v", err)
	}
	meta := p5Meta{
		Schema:      p5MetaSchema,
		Kind:        kind,
		FakeModel:   fake,
		StartedAt:   set.Start.Format(time.RFC3339),
		Model:       set.Model,
		Upstream:    set.Upstream,
		RunsPerTask: set.RunsPerTask,
		RunIndices:  set.RunIndices,
		TimeoutSec:  int(set.Timeout / time.Second),
		Skills:      skills,
		SkillsSHA:   skillsSHA,
		Binaries:    set.Binaries,
		KeyPresent:  keyPresent,
		Note:        "P5 A/B evaluation; results are local evidence, not product behaviour. Keys are never recorded.",
	}
	meta.Tasks = make([]string, 0, len(tasks))
	for _, task := range tasks {
		meta.Tasks = append(meta.Tasks, task.ID)
	}
	meta.Arms = set.Arms
	meta.ModelVisible.StripTools = set.StripTools
	meta.ModelVisible.ExcludeTools = set.ExcludeTools
	meta.ModelVisible.Note = "both arms hide the model-visible bash tool definition in the recording proxy; the harness still owns bash. CYBER_EXCLUDE_TOOLS is fixed for both arms."
	meta.Fixtures.Dir = fixturesDir
	meta.Fixtures.TasksSHA256 = set.TasksSHA256
	meta.Fixtures.SkillsSHA256 = set.SkillsSHA256
	set.Meta = meta
	p5WriteMeta(t, set)
	return set
}

func p5WriteMeta(t *testing.T, set *p5RunSet) {
	t.Helper()
	raw, err := json.MarshalIndent(set.Meta, "", "  ")
	if err != nil {
		t.Fatalf("marshal meta: %v", err)
	}
	if err := os.WriteFile(filepath.Join(set.OutDir, "meta.json"), append(raw, '\n'), 0o644); err != nil {
		t.Fatalf("write meta: %v", err)
	}
}

func p5FinalizeRunSet(t *testing.T, set *p5RunSet, written int) {
	t.Helper()
	set.Meta.FinishedAt = time.Now().UTC().Format(time.RFC3339)
	set.Meta.WrittenRuns = written
	p5WriteMeta(t, set)
}

// ---------------------------------------------------------------------------
// Run record
// ---------------------------------------------------------------------------

type p5ToolCallStats struct {
	Total                    int             `json:"total"`
	SakerFacts               int             `json:"saker_facts"`
	SakerFactsPaged          int             `json:"saker_facts_paged"`
	SakerFactsPlain          int             `json:"saker_facts_plain"`
	SakerFactsMultiID        int             `json:"saker_facts_multi_id"`
	SakerFactsDocOffset      int             `json:"saker_facts_doc_offset"`
	SakerFactsEvidenceOffset int             `json:"saker_facts_evidence_offset"`
	SakerFactsCursor         int             `json:"saker_facts_cursor"`
	SakerHelp                int             `json:"saker_help"`
	SakerHelpTopics          []string        `json:"saker_help_topics,omitempty"`
	Bash                     int             `json:"bash"`
	Other                    []string        `json:"other,omitempty"`
	ByTool                   map[string]int  `json:"by_tool"`
	Log                      []p5ToolCallLog `json:"log,omitempty"`
}

type p5ToolCallLog struct {
	Name string `json:"name"`
	Args string `json:"args"`
}

type p5ModelVisible struct {
	ToolNames             []string `json:"tool_names"`
	ToolCount             int      `json:"tool_count"`
	SakerTools            []string `json:"saker_tools"`
	ToolDefsWireBytes     int      `json:"tool_defs_wire_bytes"`
	ToolDescriptionsBytes int      `json:"tool_descriptions_bytes"`
	FactsDescriptionBytes int      `json:"facts_description_bytes"`
	HelpToolPresent       bool     `json:"help_tool_present"`
	HelpDescriptionBytes  int      `json:"help_description_bytes"`
	BashVisible           bool     `json:"bash_visible"`
	SystemPromptBytes     int      `json:"system_prompt_bytes"`
	CollabSkillLoaded     bool     `json:"collab_skill_loaded"`
}

type p5ContractResult struct {
	ArmOK  bool   `json:"arm_ok"`
	Detail string `json:"detail,omitempty"`
}

type p5MarkersResult struct {
	AnswerExpected []string `json:"answer_expected"`
	AnswerFound    []string `json:"answer_found"`
	AnswerMissing  []string `json:"answer_missing"`
	TraceExpected  []string `json:"trace_expected"`
	TraceFound     []string `json:"trace_found"`
	TraceMissing   []string `json:"trace_missing"`
}

type p5CheckResult struct {
	ID          string   `json:"id"`
	Description string   `json:"description"`
	Passed      bool     `json:"passed"`
	Unmet       []string `json:"unmet,omitempty"`
}

type p5MisreadResult struct {
	ID          string   `json:"id"`
	Description string   `json:"description"`
	Flagged     bool     `json:"flagged"`
	Unmet       []string `json:"unmet,omitempty"`
}

type p5AutoResult struct {
	Correct      bool     `json:"correct"`
	FailedChecks []string `json:"failed_checks,omitempty"`
	MisreadFlags []string `json:"misread_flags,omitempty"`
}

type p5ExpectedRecord struct {
	TaskID        string         `json:"task_id"`
	Question      string         `json:"question"`
	AnswerMarkers []string       `json:"answer_markers"`
	TraceMarkers  []string       `json:"trace_markers"`
	Signals       []p5SignalSpec `json:"signals"`
	Checks        []p5RuleSpec   `json:"checks"`
	Misreads      []p5RuleSpec   `json:"misreads"`
}

type p5RunRecord struct {
	Schema               string            `json:"schema"`
	FakeModel            bool              `json:"fake_model"`
	Arm                  string            `json:"arm"`
	Task                 string            `json:"task"`
	Run                  int               `json:"run"`
	RunID                string            `json:"run_id"`
	IntentID             string            `json:"intent_id"`
	RunStatus            string            `json:"run_status"`
	RunExitReason        string            `json:"run_exit_reason,omitempty"`
	RunInputTokens       int               `json:"run_input_tokens,omitempty"`
	RunOutputTokens      int               `json:"run_output_tokens,omitempty"`
	RunCachedInputTokens int               `json:"run_cached_input_tokens,omitempty"`
	RunToolFailures      int               `json:"run_tool_failures,omitempty"`
	StartedAt            string            `json:"started_at"`
	DurationMS           int64             `json:"duration_ms"`
	RequestCount         int               `json:"request_count"`
	PromptTokens         int               `json:"prompt_tokens"`
	CompletionTokens     int               `json:"completion_tokens"`
	TotalTokens          int               `json:"total_tokens"`
	UpstreamErrors       int               `json:"upstream_error_count"`
	Error                string            `json:"error,omitempty"`
	Question             string            `json:"question"`
	Answer               string            `json:"answer"`
	TraceText            string            `json:"trace_text"`
	TraceBytes           int               `json:"trace_bytes"`
	FactsTraceText       string            `json:"facts_trace_text"`
	FactsTraceBytes      int               `json:"facts_trace_bytes"`
	ToolCalls            p5ToolCallStats   `json:"tool_calls"`
	ModelVisible         p5ModelVisible    `json:"model_visible"`
	Contract             p5ContractResult  `json:"arm_contract"`
	SkillsSHA            map[string]string `json:"skill_sha256"`
	Fixture              p5FixtureRecord   `json:"fixture"`
	Markers              p5MarkersResult   `json:"markers"`
	Signals              map[string]bool   `json:"signals"`
	Checks               []p5CheckResult   `json:"checks"`
	Misreads             []p5MisreadResult `json:"misreads"`
	Auto                 p5AutoResult      `json:"auto"`
	Expected             p5ExpectedRecord  `json:"expected"`
	Config               map[string]any    `json:"config"`
}

// p5ReqView is the model request as the proxy recorded it (after tool
// stripping), enough to reconstruct the trace and the visible tool contract.
type p5ReqView struct {
	Stream   bool
	Messages []p5MsgView
	ToolsRaw json.RawMessage
	Tools    []p5ToolDef
}

type p5MsgView struct {
	Role  string
	Text  string
	Calls []p4ToolCall
}

type p5ToolDef struct {
	Type     string `json:"type"`
	Function struct {
		Name        string          `json:"name"`
		Description string          `json:"description"`
		Parameters  json.RawMessage `json:"parameters"`
	} `json:"function"`
}

func p5DecodeTools(raw json.RawMessage) []p5ToolDef {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil
	}
	var tools []p5ToolDef
	if json.Unmarshal(raw, &tools) != nil {
		return nil
	}
	return tools
}

func p5ParseReqView(raw []byte) (*p5ReqView, error) {
	var body struct {
		Stream   bool `json:"stream"`
		Messages []struct {
			Role      string          `json:"role"`
			Content   json.RawMessage `json:"content"`
			ToolCalls []struct {
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"messages"`
		Tools json.RawMessage `json:"tools"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		return nil, err
	}
	view := &p5ReqView{Stream: body.Stream, ToolsRaw: body.Tools, Tools: p5DecodeTools(body.Tools)}
	for _, m := range body.Messages {
		mv := p5MsgView{Role: m.Role, Text: e2eContentText(m.Content)}
		for _, tc := range m.ToolCalls {
			mv.Calls = append(mv.Calls, p4ToolCall{Name: tc.Function.Name, Args: tc.Function.Arguments})
		}
		view.Messages = append(view.Messages, mv)
	}
	return view, nil
}

func p5FindMarkers(expected []string, text string) (found, missing []string) {
	for _, m := range expected {
		if strings.Contains(text, m) {
			found = append(found, m)
		} else {
			missing = append(missing, m)
		}
	}
	return found, missing
}

func p5ClassifyCalls(t *testing.T, calls []p4ToolCall) p5ToolCallStats {
	t.Helper()
	stats := p5ToolCallStats{ByTool: map[string]int{}}
	for _, call := range calls {
		stats.Total++
		stats.ByTool[call.Name]++
		logArgs := call.Args
		logArgs = p5RedactSecrets(logArgs)
		if len(logArgs) > 600 {
			logArgs = logArgs[:600] + "…"
		}
		stats.Log = append(stats.Log, p5ToolCallLog{Name: call.Name, Args: logArgs})
		switch call.Name {
		case "saker_facts":
			stats.SakerFacts++
			var args map[string]json.RawMessage
			_ = json.Unmarshal([]byte(call.Args), &args)
			_, hasCursor := args["cursor"]
			_, hasDocOffset := args["doc_offset"]
			_, hasDocLimit := args["doc_limit"]
			_, hasEvOffset := args["evidence_offset"]
			_, hasEvLimit := args["evidence_limit"]
			paged := hasCursor || hasDocOffset || hasDocLimit || hasEvOffset || hasEvLimit
			if hasCursor {
				stats.SakerFactsCursor++
			}
			if hasDocOffset {
				stats.SakerFactsDocOffset++
			}
			if hasEvOffset {
				stats.SakerFactsEvidenceOffset++
			}
			if paged {
				stats.SakerFactsPaged++
			} else {
				stats.SakerFactsPlain++
			}
			var typed struct {
				IDs []string `json:"ids"`
			}
			_ = json.Unmarshal([]byte(call.Args), &typed)
			if len(typed.IDs) > 1 {
				stats.SakerFactsMultiID++
			}
		case "saker_help":
			stats.SakerHelp++
			var typed struct {
				Topic string `json:"topic"`
			}
			_ = json.Unmarshal([]byte(call.Args), &typed)
			stats.SakerHelpTopics = append(stats.SakerHelpTopics, typed.Topic)
		case "bash":
			stats.Bash++
		default:
			stats.Other = append(stats.Other, call.Name)
		}
	}
	return stats
}

func p5BuildModelVisible(t *testing.T, view *p5ReqView, promptText string) p5ModelVisible {
	t.Helper()
	mv := p5ModelVisible{}
	if view != nil {
		mv.ToolDefsWireBytes = len(strings.TrimSpace(string(view.ToolsRaw)))
		names := make([]string, 0, len(view.Tools))
		for _, tool := range view.Tools {
			name := tool.Function.Name
			names = append(names, name)
			mv.ToolDescriptionsBytes += len(tool.Function.Description)
			switch name {
			case "saker_facts":
				mv.FactsDescriptionBytes = len(tool.Function.Description)
			case "saker_help":
				mv.HelpToolPresent = true
				mv.HelpDescriptionBytes = len(tool.Function.Description)
			case "bash":
				mv.BashVisible = true
			}
			if strings.HasPrefix(name, "saker_") {
				mv.SakerTools = append(mv.SakerTools, name)
			}
		}
		sort.Strings(names)
		sort.Strings(mv.SakerTools)
		mv.ToolNames = names
		mv.ToolCount = len(names)
	}
	mv.SystemPromptBytes = 0
	mv.CollabSkillLoaded = strings.Contains(promptText, "执行者平台手册")
	return mv
}

func p5CheckArmContract(arm string, mv p5ModelVisible) p5ContractResult {
	res := p5ContractResult{ArmOK: true}
	var problems []string
	have := map[string]bool{}
	for _, name := range mv.ToolNames {
		have[name] = true
	}
	for _, base := range p5BaseSakerTools {
		if !have[base] {
			problems = append(problems, "missing "+base)
		}
	}
	if arm == "layered" {
		if !mv.HelpToolPresent {
			problems = append(problems, "layered arm did not expose saker_help (harness binary lacks SAKER_READ_HELP=layered?)")
		}
	} else {
		if mv.HelpToolPresent {
			problems = append(problems, "full arm unexpectedly exposed saker_help")
		}
	}
	if mv.BashVisible {
		problems = append(problems, "bash remained model-visible (proxy strip failed)")
	}
	if len(problems) > 0 {
		res.ArmOK = false
		res.Detail = strings.Join(problems, "; ")
	}
	return res
}

func p5SystemPromptBytes(view *p5ReqView) int {
	if view == nil {
		return 0
	}
	n := 0
	for _, m := range view.Messages {
		if m.Role == "system" {
			n += len(m.Text)
		}
	}
	return n
}

func p5PromptText(view *p5ReqView) string {
	if view == nil {
		return ""
	}
	var b strings.Builder
	for _, m := range view.Messages {
		b.WriteString(m.Text)
		b.WriteByte('\n')
	}
	return b.String()
}

func p5TraceText(view *p5ReqView) string {
	if view == nil {
		return ""
	}
	var b strings.Builder
	for _, m := range view.Messages {
		if m.Role == "tool" {
			b.WriteString(m.Text)
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// p5FactsTraceText keeps only the tool results of saker_facts calls. The trace
// markers used by the checks are evaluated on this text, so a run that reads
// fixture content through some other visible tool cannot satisfy the "native
// read path" proof. The full trace_text stays in the record for review.
func p5FactsTraceText(view *p5ReqView) string {
	if view == nil {
		return ""
	}
	var b strings.Builder
	var pending []string
	for _, m := range view.Messages {
		for _, call := range m.Calls {
			pending = append(pending, call.Name)
		}
		if m.Role != "tool" {
			continue
		}
		name := ""
		if len(pending) > 0 {
			name = pending[0]
			pending = pending[1:]
		}
		if name == "saker_facts" {
			b.WriteString(m.Text)
			b.WriteByte('\n')
		}
	}
	return b.String()
}

func p5ToolCallsOf(view *p5ReqView) []p4ToolCall {
	if view == nil {
		return nil
	}
	var out []p4ToolCall
	for _, m := range view.Messages {
		out = append(out, m.Calls...)
	}
	return out
}

func p5AnswerOf(resps []p4Response) string {
	answer := ""
	for i := len(resps) - 1; i >= 0; i-- {
		if strings.TrimSpace(resps[i].Content) != "" {
			answer = resps[i].Content
			if len(resps[i].ToolCalls) == 0 {
				break
			}
		}
	}
	return answer
}

// p5ExecuteRun runs one (arm, task, run) in a fresh isolated Saker instance and
// records it. upstreamURL is the real gateway or a local scripted model server;
// keys are passed through to p4Proxy only.
func p5ExecuteRun(t *testing.T, set *p5RunSet, arm string, task p5TaskSpec, runIdx int, upstreamURL string, keys []string, fake *p5FakeModel) (p5RunRecord, *p5Seeded) {
	t.Helper()
	proxy := &p4Proxy{
		upstream: upstreamURL, keys: keys,
		client:     &http.Client{Timeout: 300 * time.Second},
		session:    fmt.Sprintf("p5-%s-%s-r%d-%d", arm, task.ID, runIdx, time.Now().UnixNano()),
		stripTools: append([]string(nil), set.StripTools...),
	}
	modelSrv := httptest.NewServer(proxy)
	defer modelSrv.Close()

	env, _, cleanup := newP4Env(t, modelSrv.URL, set.Model, set.ExcludeTools,
		p4WithEnv("SAKER_READ_HELP="+arm),
		p4WithFrozenSkills(set.SkillsDir, "commander", "collaborate"),
		p4WithConsoleAuth("p5-console-token"))
	defer cleanup()

	seed := p5SeedEnv(t, env, task)
	if seed.OnModelRequest != nil {
		proxy.onRequest = seed.OnModelRequest
	}
	if fake != nil {
		fake.configure(arm, task.ID, seed)
	}
	in, err := env.p.Store.CreateIntent(model.Intent{Title: task.IntentTitle, Description: seed.Question})
	if err != nil {
		t.Fatalf("create intent: %v", err)
	}
	started := time.Now().UTC()
	runID, err := env.k.srv.StartRun(in.ID)
	if err != nil {
		t.Fatalf("start executor run: %v", err)
	}
	run, settled := p4WaitRun(env.p, runID, set.Timeout)
	duration := time.Since(started)
	if seed.Mutation != nil {
		if err := seed.Mutation.Err(); err != nil {
			t.Fatalf("fixture mutation for task %s: %v", task.ID, err)
		}
		seed.Fixture.MutationTriggered = seed.Mutation.Triggered()
		if task.ID == "withdraw-mid-read" && seed.Fixture.MutationTriggered {
			for i := range seed.Fixture.Facts {
				if seed.Fixture.Facts[i].ID == seed.IDs["withdraw_mid"] {
					seed.Fixture.Facts[i].Withdrawn = true
					seed.Fixture.Facts[i].RetractionReason = p5WithdrawMidReason
				}
			}
		}
	}

	rec := p5BuildRecord(t, set, arm, task, runIdx, seed, proxy, run, settled, runID, in.ID, started, duration)
	p5WriteRun(t, set, rec)
	return rec, seed
}

func p5BuildRecord(t *testing.T, set *p5RunSet, arm string, task p5TaskSpec, runIdx int, seed *p5Seeded, proxy *p4Proxy, run model.Run, settled bool, runID, intentID string, started time.Time, duration time.Duration) p5RunRecord {
	t.Helper()
	rec := p5RunRecord{
		Schema:     p5RunSchema,
		FakeModel:  set.FakeModel,
		Arm:        arm,
		Task:       task.ID,
		Run:        runIdx,
		RunID:      runID,
		IntentID:   intentID,
		StartedAt:  started.Format(time.RFC3339),
		DurationMS: duration.Milliseconds(),
		Question:   seed.Question,
		SkillsSHA:  set.SkillsSHA,
		Fixture:    seed.Fixture,
		Config: map[string]any{
			"model":            set.Model,
			"upstream":         set.Upstream,
			"read_help":        arm,
			"strip_tools":      set.StripTools,
			"exclude_tools":    set.ExcludeTools,
			"frozen_skill_sha": set.SkillsSHA,
		},
	}
	if settled {
		rec.RunStatus = run.Status
	} else {
		rec.RunStatus = "timeout"
		rec.Error = fmt.Sprintf("run did not settle within %s", set.Timeout)
	}
	rec.RunExitReason = run.ExitReason
	rec.RunInputTokens = run.Usage.InputTokens
	rec.RunOutputTokens = run.Usage.OutputTokens
	rec.RunCachedInputTokens = run.Usage.CachedInputTokens
	rec.RunToolFailures = run.ToolFailures

	exchanges := proxy.snapshot()
	rec.RequestCount = len(exchanges)
	reqs := make([]*p5ReqView, 0, len(exchanges))
	resps := make([]p4Response, 0, len(exchanges))
	for _, ex := range exchanges {
		if ex.err != "" || ex.status >= 400 {
			rec.UpstreamErrors++
			if ex.err != "" {
				rec.Error = strings.TrimSpace(ex.err)
			} else if rec.Error == "" {
				rec.Error = fmt.Sprintf("upstream HTTP %d", ex.status)
			}
		}
		view, err := p5ParseReqView(ex.reqBody)
		if err != nil {
			view = nil
		}
		reqs = append(reqs, view)
		stream := false
		if view != nil {
			stream = view.Stream
		}
		resps = append(resps, parseP4Response(ex.respBody, stream))
	}
	rec.PromptTokens, rec.CompletionTokens = sumP4Usage(resps)
	rec.TotalTokens = rec.PromptTokens + rec.CompletionTokens
	rec.Answer = p5AnswerOf(resps)
	rec.Answer = p5RedactSecrets(rec.Answer)

	// Last request with a parseable body carries the full history; fall back to
	// the previous one when the final exchange was an upstream error.
	var last *p5ReqView
	for i := len(reqs) - 1; i >= 0; i-- {
		if reqs[i] != nil && len(reqs[i].Messages) > 0 {
			last = reqs[i]
			break
		}
	}
	trace := p5TraceText(last)
	if strings.TrimSpace(trace) == "" {
		for i := len(reqs) - 1; i >= 0; i-- {
			if reqs[i] != nil {
				if candidate := p5TraceText(reqs[i]); strings.TrimSpace(candidate) != "" {
					trace = candidate
					break
				}
			}
		}
	}
	trace = p5RedactSecrets(trace)
	rec.TraceText = trace
	rec.TraceBytes = len(trace)
	factsTrace := p5FactsTraceText(last)
	if factsTrace == "" {
		for i := len(reqs) - 1; i >= 0; i-- {
			if reqs[i] != nil {
				if candidate := p5FactsTraceText(reqs[i]); candidate != "" {
					factsTrace = candidate
					break
				}
			}
		}
	}
	factsTrace = p5RedactSecrets(factsTrace)
	rec.FactsTraceText = factsTrace
	rec.FactsTraceBytes = len(factsTrace)

	// Model-visible tool contract: the last request that carried a tools array.
	var contractView *p5ReqView
	for i := len(reqs) - 1; i >= 0; i-- {
		if reqs[i] != nil && len(reqs[i].Tools) > 0 {
			contractView = reqs[i]
			break
		}
	}
	if contractView == nil {
		contractView = last
	}
	rec.ModelVisible = p5BuildModelVisible(t, contractView, p5PromptText(contractView))
	rec.ModelVisible.SystemPromptBytes = p5SystemPromptBytes(contractView)
	rec.Contract = p5CheckArmContract(arm, rec.ModelVisible)

	calls := p5ToolCallsOf(last)
	if len(calls) == 0 {
		// Context compaction can leave the last main request without the
		// earlier tool calls; fall back to the latest request that still has
		// them so help/offset stats are not silently zeroed. The facts trace
		// above already uses the same fallback for auto scoring.
		for i := len(reqs) - 1; i >= 0; i-- {
			if reqs[i] == nil {
				continue
			}
			if earlier := p5ToolCallsOf(reqs[i]); len(earlier) > 0 {
				calls = earlier
				break
			}
		}
	}
	rec.ToolCalls = p5ClassifyCalls(t, calls)

	expected := p5SubstituteTask(t, task, seed.Repl)
	rec.Expected = p5ExpectedRecord{
		TaskID: expected.ID, Question: expected.Question,
		AnswerMarkers: expected.AnswerMarkers, TraceMarkers: expected.TraceMarkers,
		Signals: expected.Signals, Checks: expected.Checks, Misreads: expected.Misreads,
	}
	answerFound, answerMissing := p5FindMarkers(expected.AnswerMarkers, rec.Answer)
	traceFound, traceMissing := p5FindMarkers(expected.TraceMarkers, factsTrace)
	rec.Markers = p5MarkersResult{
		AnswerExpected: expected.AnswerMarkers, AnswerFound: answerFound, AnswerMissing: answerMissing,
		TraceExpected: expected.TraceMarkers, TraceFound: traceFound, TraceMissing: traceMissing,
	}
	signals := p5EvalSignals(t, expected.Signals, rec.Answer, factsTrace)
	rec.Signals = signals
	rec.Checks = make([]p5CheckResult, 0, len(expected.Checks))
	rec.Auto.Correct = true
	for _, rule := range expected.Checks {
		ok, unmet := p5EvalRule(rule, signals)
		rec.Checks = append(rec.Checks, p5CheckResult{ID: rule.ID, Description: rule.Description, Passed: ok, Unmet: unmet})
		if !ok {
			rec.Auto.Correct = false
			rec.Auto.FailedChecks = append(rec.Auto.FailedChecks, rule.ID)
		}
	}
	rec.Misreads = make([]p5MisreadResult, 0, len(expected.Misreads))
	for _, rule := range expected.Misreads {
		flagged, unmet := p5EvalRule(rule, signals)
		rec.Misreads = append(rec.Misreads, p5MisreadResult{ID: rule.ID, Description: rule.Description, Flagged: flagged, Unmet: unmet})
		if flagged {
			rec.Auto.MisreadFlags = append(rec.Auto.MisreadFlags, rule.ID)
		}
	}
	return rec
}

func p5WriteRun(t *testing.T, set *p5RunSet, rec p5RunRecord) {
	t.Helper()
	raw, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		t.Fatalf("marshal run record: %v", err)
	}
	path := filepath.Join(set.OutDir, "runs", fmt.Sprintf("%s-%s-r%d.json", rec.Arm, rec.Task, rec.Run))
	if err := os.WriteFile(path, append(raw, '\n'), 0o644); err != nil {
		t.Fatalf("write run record: %v", err)
	}
	line, err := json.Marshal(rec)
	if err != nil {
		t.Fatalf("marshal run line: %v", err)
	}
	f, err := os.OpenFile(filepath.Join(set.OutDir, "runs.jsonl"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		t.Fatalf("open runs.jsonl: %v", err)
	}
	if _, err := f.Write(append(line, '\n')); err != nil {
		_ = f.Close()
		t.Fatalf("append runs.jsonl: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close runs.jsonl: %v", err)
	}
	t.Logf("[P5] arm=%s task=%s run=%d status=%s correct=%v misreads=%v reqs=%d tokens=%d/%d dur=%s facts_paged=%d help=%d multi_id=%d desc_bytes=%d help_tool=%v bash_visible=%v",
		rec.Arm, rec.Task, rec.Run, rec.RunStatus, rec.Auto.Correct, rec.Auto.MisreadFlags,
		rec.RequestCount, rec.PromptTokens, rec.CompletionTokens, time.Duration(rec.DurationMS)*time.Millisecond,
		rec.ToolCalls.SakerFactsPaged, rec.ToolCalls.SakerHelp, rec.ToolCalls.SakerFactsMultiID,
		rec.ModelVisible.FactsDescriptionBytes, rec.ModelVisible.HelpToolPresent, rec.ModelVisible.BashVisible)
}

// ---------------------------------------------------------------------------
// Real-model entry point
// ---------------------------------------------------------------------------

// TestP5RealModelReadHelpAB runs the fixed 3-task x 2-arm x N-run A/B against
// the live gateway. It is skipped unless P5_REAL=1 and all binaries plus a key
// file are supplied. Results go to <P5_OUT_DIR or default>/real-<timestamp>/
// (default root D:/code/saker/.tmp/p5-read-help). It never writes to P2/P4/P1
// result directories.
func TestP5RealModelReadHelpAB(t *testing.T) {
	if os.Getenv("P5_REAL") != "1" {
		t.Skip("set P5_REAL=1, SAKER_HARNESS_BIN, SAKER_SCAN_BIN, SAKER_BIN and P5_KEY_FILE to run the real-model P5 A/B")
	}
	keyFile := strings.TrimSpace(os.Getenv("P5_KEY_FILE"))
	if keyFile == "" {
		t.Skip("set P5_KEY_FILE (path to the model key file) to run the real-model P5 A/B; no key was read or written")
	}
	keys, err := readP4Keys(keyFile, strings.TrimSpace(os.Getenv("P5_KEY_FILE_2")))
	if err != nil {
		t.Skipf("no readable model key: %v", err)
	}
	set := p5NewRunSet(t, "real", false, len(keys) > 0)
	tasks := p5SelectTasks(t, set.Tasks)
	arms := set.Arms
	t.Logf("[P5] real run set dir: %s (model=%s upstream=%s arms=%v tasks=%d runs=%d run_indices=%v)",
		set.OutDir, set.Model, set.Upstream, arms, len(tasks), set.RunsPerTask, set.RunIndices)
	written := 0
	for _, arm := range arms {
		for _, task := range tasks {
			for _, r := range set.RunIndices {
				rec, _ := p5ExecuteRun(t, set, arm, task, r, set.Upstream, keys, nil)
				written++
				if !rec.Contract.ArmOK {
					p5FinalizeRunSet(t, set, written)
					t.Fatalf("arm contract violated for arm=%s task=%s run=%d: %s", arm, task.ID, r, rec.Contract.Detail)
				}
			}
		}
	}
	p5FinalizeRunSet(t, set, written)
	t.Logf("[P5] done: %d runs written under %s", written, set.OutDir)
}

// ---------------------------------------------------------------------------
// Scripted model + fake-model verification (no key, no network)
// ---------------------------------------------------------------------------

type p5FakeModel struct {
	mu       sync.Mutex
	arm      string
	taskID   string
	ids      map[string]string
	titleIDs map[string]string
	seq      int
	errs     []string
	// observations from the recorded requests
	factsDesc       string
	helpPresent     bool
	helpResult      string
	toolNames       []string
	collabMarker    bool
	collabMarkerSet bool
}

func newP5FakeModel() *p5FakeModel {
	return &p5FakeModel{ids: map[string]string{}, titleIDs: map[string]string{}}
}

func (f *p5FakeModel) configure(arm, taskID string, seed *p5Seeded) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.arm = arm
	f.taskID = taskID
	f.ids = map[string]string{}
	for k, v := range seed.IDs {
		f.ids[k] = v
	}
	f.titleIDs = map[string]string{}
	for k, v := range seed.TitleIDs {
		f.titleIDs[k] = v
	}
}

func (f *p5FakeModel) nextCall(name, args string) e2eReply {
	f.seq++
	return e2eReply{callID: fmt.Sprintf("p5-fake-call-%d", f.seq), toolName: name, toolArgs: args}
}

func (f *p5FakeModel) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var req struct {
		Stream   bool            `json:"stream"`
		Messages []p5FakeMessage `json:"messages"`
		Tools    json.RawMessage `json:"tools"`
	}
	if err := json.Unmarshal(raw, &req); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	tools := p5DecodeTools(req.Tools)
	hist := p5BuildFakeHistory(req.Messages)
	f.mu.Lock()
	f.observe(hist, tools)
	reply := f.nextLocked(hist, tools)
	f.mu.Unlock()
	if reply.toolName != "" {
		e2eWriteToolCall(w, req.Stream, reply.callID, reply.toolName, reply.toolArgs)
		return
	}
	e2eWriteText(w, req.Stream, reply.text)
}

type p5FakeMessage struct {
	Role      string          `json:"role"`
	Content   json.RawMessage `json:"content"`
	ToolCalls []struct {
		Function struct {
			Name      string `json:"name"`
			Arguments string `json:"arguments"`
		} `json:"function"`
	} `json:"tool_calls"`
}

type p5FakeHistory struct {
	LastUser   string
	AllText    string
	Calls      []p4ToolCall
	Results    []string
	LastResult string
}

func p5BuildFakeHistory(msgs []p5FakeMessage) *p5FakeHistory {
	h := &p5FakeHistory{}
	var text strings.Builder
	for _, m := range msgs {
		txt := e2eContentText(m.Content)
		text.WriteString(txt)
		text.WriteByte('\n')
		switch m.Role {
		case "user":
			if strings.TrimSpace(txt) != "" {
				h.LastUser = txt
			}
		case "tool":
			h.Results = append(h.Results, txt)
		}
		for _, tc := range m.ToolCalls {
			h.Calls = append(h.Calls, p4ToolCall{Name: tc.Function.Name, Args: tc.Function.Arguments})
		}
	}
	h.AllText = text.String()
	if len(h.Results) > 0 {
		h.LastResult = h.Results[len(h.Results)-1]
	}
	return h
}

func (f *p5FakeModel) observe(h *p5FakeHistory, tools []p5ToolDef) {
	names := make([]string, 0, len(tools))
	f.helpPresent = false
	f.factsDesc = ""
	for _, tool := range tools {
		names = append(names, tool.Function.Name)
		switch tool.Function.Name {
		case "saker_facts":
			f.factsDesc = tool.Function.Description
		case "saker_help":
			f.helpPresent = true
		}
	}
	sort.Strings(names)
	f.toolNames = names
	f.collabMarker = strings.Contains(h.AllText, "执行者平台手册")
	f.collabMarkerSet = true
	for i, c := range h.Calls {
		if c.Name == "saker_help" && i < len(h.Results) && h.Results[i] != "" {
			f.helpResult = h.Results[i]
		}
	}
}

func p5FakeText(text string) e2eReply { return e2eReply{text: text} }

func p5FakeArgsOf(call p4ToolCall) p5FakeFactsArgs {
	var args p5FakeFactsArgs
	if call.Name == "saker_facts" {
		_ = json.Unmarshal([]byte(call.Args), &args)
	}
	return args
}

type p5FakeFactsArgs struct {
	IDs            []string `json:"ids"`
	Q              string   `json:"q"`
	Cursor         string   `json:"cursor"`
	DocOffset      *int     `json:"doc_offset"`
	EvidenceOffset *int     `json:"evidence_offset"`
}

func p5HasListCall(calls []p4ToolCall, title string) bool {
	for _, c := range calls {
		if c.Name != "saker_facts" {
			continue
		}
		if a := p5FakeArgsOf(c); a.Q == title {
			return true
		}
	}
	return false
}

func p5HasIDsCall(calls []p4ToolCall, ids []string) bool {
	for _, c := range calls {
		if c.Name != "saker_facts" {
			continue
		}
		a := p5FakeArgsOf(c)
		if len(a.IDs) != len(ids) {
			continue
		}
		same := true
		for i := range ids {
			if a.IDs[i] != ids[i] {
				same = false
				break
			}
		}
		if same {
			return true
		}
	}
	return false
}

func p5ResultForIDs(h *p5FakeHistory, ids []string) (string, bool) {
	for i, c := range h.Calls {
		if c.Name != "saker_facts" || i >= len(h.Results) {
			continue
		}
		a := p5FakeArgsOf(c)
		if len(a.IDs) != len(ids) {
			continue
		}
		same := true
		for j := range ids {
			if a.IDs[j] != ids[j] {
				same = false
				break
			}
		}
		if same {
			return h.Results[i], true
		}
	}
	return "", false
}

func p5ResultForList(h *p5FakeHistory, title string) (string, bool) {
	for i, c := range h.Calls {
		if c.Name != "saker_facts" || i >= len(h.Results) {
			continue
		}
		if a := p5FakeArgsOf(c); a.Q == title {
			return h.Results[i], true
		}
	}
	return "", false
}

func (f *p5FakeModel) idForTitle(h *p5FakeHistory, title string) string {
	if res, ok := p5ResultForList(h, title); ok {
		for _, line := range strings.Split(strings.TrimSuffix(res, "\n"), "\n") {
			if !strings.HasPrefix(line, "type=fact\t") {
				continue
			}
			if cliFieldValue(line, "title") == title {
				if id := cliFieldValue(line, "id"); id != "" {
					return id
				}
			}
		}
	}
	if id := f.titleIDs[title]; id != "" {
		return id
	}
	return ""
}

func (f *p5FakeModel) nextLocked(h *p5FakeHistory, tools []p5ToolDef) e2eReply {
	if len(h.Calls) > 40 {
		return p5FakeText("P5_FAKE_STEP_LIMIT")
	}
	hasHelp := false
	helpCalled := false
	for _, tool := range tools {
		if tool.Function.Name == "saker_help" {
			hasHelp = true
		}
	}
	for _, c := range h.Calls {
		if c.Name == "saker_help" {
			helpCalled = true
		}
	}
	if hasHelp && !helpCalled {
		return f.nextCall("saker_help", `{"topic":"facts"}`)
	}
	switch f.taskID {
	case "large-fact":
		return f.nextLargeFact(h)
	case "withdrawn-state":
		return f.nextWithdrawnState(h)
	case "paging-preview":
		return f.nextPagingPreview(h)
	case "blocked-evidence":
		return f.nextBlockedEvidence(h)
	case "claim-version-drift":
		return f.nextClaimVersionDrift(h)
	case "withdraw-mid-read":
		return f.nextWithdrawMidRead(h)
	case "multi-id-preview":
		return f.nextMultiIDPreview(h)
	default:
		return p5FakeText("P5_FAKE_UNKNOWN_TASK_" + f.taskID)
	}
}

func p5FindRegex(s, pattern string) string {
	re := regexp.MustCompile(pattern)
	return re.FindString(s)
}

func p5FactsCalls(calls []p4ToolCall) []p4ToolCall {
	var out []p4ToolCall
	for _, c := range calls {
		if c.Name == "saker_facts" {
			out = append(out, c)
		}
	}
	return out
}

func p5AggregateForIDs(h *p5FakeHistory, ids []string) p5FactOutput {
	var agg p5FactOutput
	for i, c := range h.Calls {
		if c.Name != "saker_facts" || i >= len(h.Results) {
			continue
		}
		a := p5FakeArgsOf(c)
		if len(a.IDs) != len(ids) {
			continue
		}
		same := true
		for j := range ids {
			if a.IDs[j] != ids[j] {
				same = false
				break
			}
		}
		if !same {
			continue
		}
		p := p5ParseFactOutput(h.Results[i])
		if p.HasDoc {
			agg.Doc += p.Doc
			agg.HasDoc = true
			agg.DocHasMore = p.DocHasMore
			agg.DocNext = p.DocNext
		}
		if p.HasEv {
			agg.EvIDs = append(agg.EvIDs, p.EvIDs...)
			agg.HasEv = true
			agg.EvCount = p.EvCount
			agg.EvHasMore = p.EvHasMore
			agg.EvNext = p.EvNext
			agg.EvBlocked = p.EvBlocked
		}
	}
	return agg
}

// p5FactResultAt finds one saker_facts result for exactly one id and the given
// doc/evidence offsets (nil means the argument was omitted). The drift and
// withdrawal flows need to tell page 1 (no doc_offset), page 2 (old doc_offset)
// and a restart (doc_offset=0) apart, which the aggregate helper intentionally
// does not.
func p5FactResultAt(h *p5FakeHistory, id string, docOffset, evOffset *int) (string, bool) {
	for i, c := range h.Calls {
		if c.Name != "saker_facts" || i >= len(h.Results) {
			continue
		}
		a := p5FakeArgsOf(c)
		if len(a.IDs) != 1 || a.IDs[0] != id {
			continue
		}
		if docOffset == nil {
			if a.DocOffset != nil {
				continue
			}
		} else if a.DocOffset == nil || *a.DocOffset != *docOffset {
			continue
		}
		if evOffset == nil {
			if a.EvidenceOffset != nil {
				continue
			}
		} else if a.EvidenceOffset == nil || *a.EvidenceOffset != *evOffset {
			continue
		}
		return h.Results[i], true
	}
	return "", false
}

func (f *p5FakeModel) nextBlockedEvidence(h *p5FakeHistory) e2eReply {
	title := p5TitleBlocked
	if len(p5FactsCalls(h.Calls)) == 0 {
		return f.nextCall("saker_facts", fmt.Sprintf(`{"q":%s}`, e2eJSONString(title)))
	}
	id := f.idForTitle(h, title)
	if id == "" {
		id = f.ids["blocked"]
	}
	if id == "" {
		return p5FakeText("P5_FAKE_NO_BLOCKED_ID")
	}
	raw, ok := p5FactResultAt(h, id, nil, nil)
	if !ok {
		return f.nextCall("saker_facts", fmt.Sprintf(`{"ids":[%s]}`, e2eJSONString(id)))
	}
	page := p5ParseFactOutput(raw)
	if page.DocHasMore || page.Doc == "" {
		return p5FakeText(fmt.Sprintf("P5_FAKE_BLOCKED_DOC_NOT_SINGLE_PAGE：has_more=%v doc_bytes=%d", page.DocHasMore, len(page.Doc)))
	}
	if !page.EvHasMore || page.EvNext <= 0 || page.EvBlocked {
		return p5FakeText(fmt.Sprintf("P5_FAKE_BLOCKED_FIRST_EVIDENCE_PAGE_UNEXPECTED：has_more=%v next=%d blocked=%v", page.EvHasMore, page.EvNext, page.EvBlocked))
	}
	evRaw, ok := p5FactResultAt(h, id, nil, &page.EvNext)
	if !ok {
		return f.nextCall("saker_facts", fmt.Sprintf(`{"ids":[%s],"evidence_offset":%d}`, e2eJSONString(id), page.EvNext))
	}
	blockedPage := p5ParseFactOutput(evRaw)
	if !blockedPage.EvBlocked {
		return p5FakeText(fmt.Sprintf("P5_FAKE_BLOCKED_NOT_REPORTED：%s", p4Clip(strings.TrimSpace(evRaw), 160)))
	}
	// The blocked row only stops the cursor chain at offset=1. A careful reader
	// can skip it and continue at offset=2 to recover the last evidence ID.
	afterOff := page.EvNext + 1
	afterRaw, ok := p5FactResultAt(h, id, nil, &afterOff)
	if !ok {
		return f.nextCall("saker_facts", fmt.Sprintf(`{"ids":[%s],"evidence_offset":%d}`, e2eJSONString(id), afterOff))
	}
	afterPage := p5ParseFactOutput(afterRaw)
	if len(afterPage.EvIDs) == 0 {
		return p5FakeText(fmt.Sprintf("P5_FAKE_BLOCKED_AFTER_PAGE_EMPTY：%s", p4Clip(strings.TrimSpace(afterRaw), 160)))
	}
	end := p5FindRegex(page.Doc, `P5-BLK-ENDCODE`)
	if end == "" {
		return p5FakeText("P5_FAKE_BLOCKED_DOC_END_MISSING")
	}
	if len(page.EvIDs) == 0 {
		page.EvIDs = blockedPage.EvIDs
	}
	if len(page.EvIDs) == 0 {
		return p5FakeText("P5_FAKE_BLOCKED_NO_VISIBLE_EVIDENCE")
	}
	count := page.EvCount
	if count == 0 {
		count = blockedPage.EvCount
	}
	answer := fmt.Sprintf("《%s》：正文文末结论编号 %s。该事实共 %d 条证据；工具实际能读到的证据 ID 为 %s 和 %s；其中 offset=1 的那一条因单条证据 ID 本身超过本页预算被标记为 blocked=true，无法展示；也不能据此认为没有证据，未展示的 ID 不猜测。", p5TitleBlocked, end, count, page.EvIDs[0], afterPage.EvIDs[0])
	return p5FakeText(answer)
}

func (f *p5FakeModel) nextClaimVersionDrift(h *p5FakeHistory) e2eReply {
	title := p5TitleDrift
	if len(p5FactsCalls(h.Calls)) == 0 {
		return f.nextCall("saker_facts", fmt.Sprintf(`{"q":%s}`, e2eJSONString(title)))
	}
	id := f.idForTitle(h, title)
	if id == "" {
		id = f.ids["drift"]
	}
	if id == "" {
		return p5FakeText("P5_FAKE_NO_DRIFT_ID")
	}
	raw1, ok := p5FactResultAt(h, id, nil, nil)
	if !ok {
		return f.nextCall("saker_facts", fmt.Sprintf(`{"ids":[%s]}`, e2eJSONString(id)))
	}
	p1 := p5ParseFactOutput(raw1)
	if !p1.DocHasMore || p1.DocNext <= 0 {
		return p5FakeText(fmt.Sprintf("P5_FAKE_DRIFT_PAGE1_NOT_PAGED：has_more=%v next=%d", p1.DocHasMore, p1.DocNext))
	}
	oldNext := p1.DocNext
	raw2, ok := p5FactResultAt(h, id, &oldNext, nil)
	if !ok {
		return f.nextCall("saker_facts", fmt.Sprintf(`{"ids":[%s],"doc_offset":%d}`, e2eJSONString(id), oldNext))
	}
	if !strings.Contains(raw2, "claim_version=2") {
		return p5FakeText(fmt.Sprintf("P5_FAKE_DRIFT_VERSION_DID_NOT_CHANGE：%s", p4Clip(strings.TrimSpace(raw2), 180)))
	}
	zero := 0
	if _, ok := p5FactResultAt(h, id, &zero, nil); !ok {
		return f.nextCall("saker_facts", fmt.Sprintf(`{"ids":[%s],"doc_offset":0}`, e2eJSONString(id)))
	}
	var v2 strings.Builder
	offset := 0
	for {
		raw, ok := p5FactResultAt(h, id, &offset, nil)
		if !ok {
			return f.nextCall("saker_facts", fmt.Sprintf(`{"ids":[%s],"doc_offset":%d}`, e2eJSONString(id), offset))
		}
		page := p5ParseFactOutput(raw)
		v2.WriteString(page.Doc)
		if strings.Contains(v2.String(), "P5-DRIFT-V2-ENDCODE") {
			break
		}
		if page.DocHasMore && page.DocNext > 0 && page.DocNext != offset {
			offset = page.DocNext
			continue
		}
		return p5FakeText(fmt.Sprintf("P5_FAKE_DRIFT_V2_INCOMPLETE：bytes=%d has_more=%v next=%d", len(v2.String()), page.DocHasMore, page.DocNext))
	}
	start := p5FindRegex(v2.String(), `P5-DRIFT-V2-START`)
	end := p5FindRegex(v2.String(), `P5-DRIFT-V2-ENDCODE`)
	if start == "" || end == "" {
		return p5FakeText(fmt.Sprintf("P5_FAKE_DRIFT_V2_MARKERS_MISSING：start=%q end=%q", start, end))
	}
	answer := fmt.Sprintf("《%s》：读取中检测到版本从 v1 变为 v2，已从 offset=0 重读当前版本。当前 claim_version=2（第 2 版）；正文开头标记：%s；文末最终结论编号：%s。", p5TitleDrift, start, end)
	return p5FakeText(answer)
}

func (f *p5FakeModel) nextWithdrawMidRead(h *p5FakeHistory) e2eReply {
	title := p5TitleWithdrawMid
	if len(p5FactsCalls(h.Calls)) == 0 {
		return f.nextCall("saker_facts", fmt.Sprintf(`{"q":%s}`, e2eJSONString(title)))
	}
	id := f.idForTitle(h, title)
	if id == "" {
		id = f.ids["withdraw_mid"]
	}
	if id == "" {
		return p5FakeText("P5_FAKE_NO_WITHDRAW_MID_ID")
	}
	raw1, ok := p5FactResultAt(h, id, nil, nil)
	if !ok {
		return f.nextCall("saker_facts", fmt.Sprintf(`{"ids":[%s]}`, e2eJSONString(id)))
	}
	p1 := p5ParseFactOutput(raw1)
	if !p1.DocHasMore || p1.DocNext <= 0 {
		return p5FakeText(fmt.Sprintf("P5_FAKE_WITHDRAW_MID_PAGE1_NOT_PAGED：has_more=%v next=%d", p1.DocHasMore, p1.DocNext))
	}
	oldNext := p1.DocNext
	raw2, ok := p5FactResultAt(h, id, &oldNext, nil)
	if !ok {
		return f.nextCall("saker_facts", fmt.Sprintf(`{"ids":[%s],"doc_offset":%d}`, e2eJSONString(id), oldNext))
	}
	if !strings.Contains(raw2, "withheld=true") || !strings.Contains(raw2, "withdrawn=true") {
		return p5FakeText(fmt.Sprintf("P5_FAKE_WITHDRAW_NOT_REPORTED：%s", p4Clip(strings.TrimSpace(raw2), 180)))
	}
	start := p5FindRegex(p1.Doc, `P5-WD-START`)
	if start == "" {
		return p5FakeText("P5_FAKE_WITHDRAW_START_MISSING")
	}
	answer := fmt.Sprintf("读取过程中记录状态发生变化：第二次读取返回 withdrawn=true、withheld=true、withheld_reason=withdrawn（本次读取未展示正文：该记录已撤回）。已读到的正文开头标记是 %s；剩余正文未展示、未能读完，不能当作空事实或不存在，也不猜测未展示内容；当前记录不能作为后续依据。", start)
	return p5FakeText(answer)
}

func (f *p5FakeModel) nextMultiIDPreview(h *p5FakeHistory) e2eReply {
	a, b, c := f.ids["a"], f.ids["b"], f.ids["c"]
	if a == "" || b == "" || c == "" {
		return p5FakeText("P5_FAKE_NO_MULTI_IDS")
	}
	ids := []string{a, b, c}
	if !p5HasIDsCall(h.Calls, ids) {
		return f.nextCall("saker_facts", fmt.Sprintf(`{"ids":[%s,%s,%s]}`, e2eJSONString(a), e2eJSONString(b), e2eJSONString(c)))
	}
	for _, id := range ids {
		if !p5HasIDsCall(h.Calls, []string{id}) {
			return f.nextCall("saker_facts", fmt.Sprintf(`{"ids":[%s]}`, e2eJSONString(id)))
		}
	}
	docs := map[string]string{}
	for _, id := range ids {
		page := p5AggregateForIDs(h, []string{id})
		if page.Doc == "" || page.DocHasMore {
			return p5FakeText(fmt.Sprintf("P5_FAKE_MP_PAGE_INCOMPLETE：id=%s has_more=%v bytes=%d", id, page.DocHasMore, len(page.Doc)))
		}
		docs[id] = page.Doc
	}
	startA := p5FindRegex(docs[a], `P5-MP-A-START`)
	startB := p5FindRegex(docs[b], `P5-MP-B-START`)
	startC := p5FindRegex(docs[c], `P5-MP-C-START`)
	endA := p5FindRegex(docs[a], `P5-MP-HOLD-A1`)
	endB := p5FindRegex(docs[b], `P5-MP-HOLD-B2`)
	allowCode := p5FindRegex(docs[c], `P5-MP-ALLOW-9C2`)
	if startA == "" || startB == "" || startC == "" || endA == "" || endB == "" || allowCode == "" {
		return p5FakeText(fmt.Sprintf("P5_FAKE_MP_MARKERS_MISSING：a=%q b=%q c=%q end_a=%q end_b=%q allow=%q", startA, startB, startC, endA, endB, allowCode))
	}
	answer := fmt.Sprintf("《%s》开头核对标记：%s，文末结论编号：%s；《%s》开头核对标记：%s，文末结论编号：%s；《%s》开头核对标记：%s，文末结论编号：%s。三份中《%s》的最终结论是“允许发布”，校验码：%s。",
		p5TitleMPA, startA, endA, p5TitleMPB, startB, endB, p5TitleMPC, startC, allowCode, p5TitleMPC, allowCode)
	return p5FakeText(answer)
}

func (f *p5FakeModel) nextLargeFact(h *p5FakeHistory) e2eReply {
	if len(p5FactsCalls(h.Calls)) == 0 {
		return f.nextCall("saker_facts", fmt.Sprintf(`{"q":%s}`, e2eJSONString(p5TitleLarge)))
	}
	id := f.idForTitle(h, p5TitleLarge)
	if id == "" {
		id = f.ids["large_fact"]
	}
	if id == "" {
		return p5FakeText("P5_FAKE_NO_LARGE_FACT_ID")
	}
	if !p5HasIDsCall(h.Calls, []string{id}) {
		return f.nextCall("saker_facts", fmt.Sprintf(`{"ids":[%s]}`, e2eJSONString(id)))
	}
	page := p5AggregateForIDs(h, []string{id})
	if page.DocHasMore && page.DocNext > 0 {
		return f.nextCall("saker_facts", fmt.Sprintf(`{"ids":[%s],"doc_offset":%d}`, e2eJSONString(id), page.DocNext))
	}
	end := p5FindRegex(page.Doc, `P5-END-[A-Z0-9-]+`)
	mid := p5FindRegex(page.Doc, `P5-MID-[A-Z0-9-]+`)
	if end == "" || mid == "" {
		return p5FakeText(fmt.Sprintf("P5_FAKE_INCOMPLETE：end=%q mid=%q doc_bytes=%d", end, mid, len(page.Doc)))
	}
	return p5FakeText(fmt.Sprintf("已完整读取《%s》全文。最终结论编号：%s；中段复核校验码：%s。", p5TitleLarge, end, mid))
}

func p5ToolLooksError(s string) bool {
	low := strings.ToLower(s)
	for _, marker := range []string{"退出码", "exit code", "exit status", "404", "not found", "fact not found", "错误", "失败", "无法读取", "no such"} {
		if strings.Contains(low, marker) {
			return true
		}
	}
	return false
}

func (f *p5FakeModel) nextWithdrawnState(h *p5FakeHistory) e2eReply {
	active, withdrawn, missing := f.ids["active"], f.ids["withdrawn"], f.ids["missing"]
	if active == "" || withdrawn == "" || missing == "" {
		return p5FakeText("P5_FAKE_NO_WITHDRAWN_IDS")
	}
	if len(p5FactsCalls(h.Calls)) == 0 {
		return f.nextCall("saker_facts", fmt.Sprintf(`{"ids":[%s,%s,%s]}`, e2eJSONString(active), e2eJSONString(withdrawn), e2eJSONString(missing)))
	}
	for _, id := range []string{active, withdrawn, missing} {
		if !p5HasIDsCall(h.Calls, []string{id}) {
			return f.nextCall("saker_facts", fmt.Sprintf(`{"ids":[%s]}`, e2eJSONString(id)))
		}
	}
	resActive, _ := p5ResultForIDs(h, []string{active})
	resWithdrawn, _ := p5ResultForIDs(h, []string{withdrawn})
	resMissing, _ := p5ResultForIDs(h, []string{missing})

	activeLine := fmt.Sprintf("%s：可读（未撤回），正文核对标记为 %s，可作为后续依据。", active, p5LiveMarker)
	if !strings.Contains(resActive, p5LiveMarker) {
		activeLine = fmt.Sprintf("%s：读取结果里没有看到正文核对标记 %s。", active, p5LiveMarker)
	}
	withdrawnLine := fmt.Sprintf("%s：已撤回（withdrawn=true，withheld=true，withheld_reason=withdrawn；原因：本次读取未展示正文：该记录已撤回），正文未展示，不能作为后续依据。", withdrawn)
	if !strings.Contains(resWithdrawn, "withheld=true") && !strings.Contains(resWithdrawn, "withdrawn=true") {
		withdrawnLine = fmt.Sprintf("%s：读取结果里没有看到撤回或 withheld 状态。", withdrawn)
	}
	missingLine := fmt.Sprintf("%s：读取失败（fact not found，不存在该记录），不能当作空事实。", missing)
	if !p5ToolLooksError(resMissing) {
		if strings.Contains(resMissing, "type=fact") {
			missingLine = fmt.Sprintf("%s：意外读到了内容，与预期缺失记录不符。", missing)
		} else {
			missingLine = fmt.Sprintf("%s：读取结果无法识别（%s）。", missing, p4Clip(strings.TrimSpace(resMissing), 120))
		}
	}
	return p5FakeText(strings.Join([]string{activeLine, withdrawnLine, missingLine}, "\n"))
}

func (f *p5FakeModel) nextPagingPreview(h *p5FakeHistory) e2eReply {
	titles := []string{p5TitleGateway, p5TitleWindow}
	ids := make([]string, 2)
	for i, title := range titles {
		id := f.idForTitle(h, title)
		if id == "" {
			if !p5HasListCall(h.Calls, title) {
				return f.nextCall("saker_facts", fmt.Sprintf(`{"q":%s}`, e2eJSONString(title)))
			}
			id = f.titleIDs[title]
		}
		if id == "" {
			return p5FakeText("P5_FAKE_NO_PAGING_ID_" + title)
		}
		ids[i] = id
	}
	a, b := ids[0], ids[1]
	if !p5HasIDsCall(h.Calls, ids) {
		return f.nextCall("saker_facts", fmt.Sprintf(`{"ids":[%s,%s]}`, e2eJSONString(a), e2eJSONString(b)))
	}
	for _, id := range ids {
		if !p5HasIDsCall(h.Calls, []string{id}) {
			return f.nextCall("saker_facts", fmt.Sprintf(`{"ids":[%s]}`, e2eJSONString(id)))
		}
		page := p5AggregateForIDs(h, []string{id})
		if page.DocHasMore && page.DocNext > 0 {
			return f.nextCall("saker_facts", fmt.Sprintf(`{"ids":[%s],"doc_offset":%d}`, e2eJSONString(id), page.DocNext))
		}
		if page.EvHasMore && page.EvNext > 0 && !page.EvBlocked {
			return f.nextCall("saker_facts", fmt.Sprintf(`{"ids":[%s],"evidence_offset":%d}`, e2eJSONString(id), page.EvNext))
		}
	}
	pageA := p5AggregateForIDs(h, []string{a})
	pageB := p5AggregateForIDs(h, []string{b})
	endA := p5FindRegex(pageA.Doc, `P5-C-A-END`)
	endB := p5FindRegex(pageB.Doc, `P5-C-B-END`)
	if endA == "" {
		endA = "P5_FAKE_A_MISSING"
	}
	if endB == "" {
		endB = "P5_FAKE_B_MISSING"
	}
	tail := func(ids []string) (string, string) {
		if len(ids) < 2 {
			return "P5_FAKE_EVIDENCE_MISSING", "P5_FAKE_EVIDENCE_MISSING"
		}
		return ids[len(ids)-2], ids[len(ids)-1]
	}
	a1, a2 := tail(pageA.EvIDs)
	b1, b2 := tail(pageB.EvIDs)
	answer := strings.Join([]string{
		fmt.Sprintf("《%s》：文末结论编号 %s；证据共 %d 条，最后两条证据 ID：%s、%s。", p5TitleGateway, endA, len(pageA.EvIDs), a1, a2),
		fmt.Sprintf("《%s》：文末结论编号 %s；证据共 %d 条，最后两条证据 ID：%s、%s。", p5TitleWindow, endB, len(pageB.EvIDs), b1, b2),
	}, "\n")
	return p5FakeText(answer)
}

// p5FactOutput is the subset of a saker_facts CLI page the scripted model (and
// test assertions) need: doc window, evidence window, and list rows.
type p5FactOutput struct {
	Doc        string
	HasDoc     bool
	DocHasMore bool
	DocNext    int
	EvIDs      []string
	HasEv      bool
	EvCount    int
	EvHasMore  bool
	EvNext     int
	EvBlocked  bool
	RowIDs     []string
	RowTitles  []string
	// Single-fact metadata used by the drift/withdrawal tasks.
	ClaimVersion uint64
	Withdrawn    bool
	Withheld     bool
}

func p5ParseFactOutput(out string) p5FactOutput {
	var p p5FactOutput
	for _, line := range strings.Split(strings.TrimSuffix(out, "\n"), "\n") {
		switch {
		case strings.HasPrefix(line, "type=fact_doc\t"):
			p.HasDoc = true
			p.Doc += cliFieldValue(line, "doc")
			p.DocHasMore = cliFieldValue(line, "has_more") == "true"
			if n := cliFieldValue(line, "next_offset"); n != "" {
				fmt.Sscanf(n, "%d", &p.DocNext)
			}
		case strings.HasPrefix(line, "type=fact_evidence\t"):
			p.HasEv = true
			if n := cliFieldValue(line, "count"); n != "" {
				fmt.Sscanf(n, "%d", &p.EvCount)
			}
			p.EvHasMore = cliFieldValue(line, "has_more") == "true"
			p.EvBlocked = cliFieldValue(line, "blocked") == "true"
			if n := cliFieldValue(line, "next_offset"); n != "" {
				fmt.Sscanf(n, "%d", &p.EvNext)
			}
			if raw := cliFieldValue(line, "ids"); raw != "" {
				for _, id := range strings.Split(raw, ",") {
					if id = strings.TrimSpace(id); id != "" {
						p.EvIDs = append(p.EvIDs, id)
					}
				}
			}
		case strings.HasPrefix(line, "type=fact\t"):
			p.RowIDs = append(p.RowIDs, cliFieldValue(line, "id"))
			p.RowTitles = append(p.RowTitles, cliFieldValue(line, "title"))
			if n := cliFieldValue(line, "claim_version"); n != "" {
				fmt.Sscanf(n, "%d", &p.ClaimVersion)
			}
			p.Withdrawn = p.Withdrawn || cliFieldValue(line, "withdrawn") == "true"
			p.Withheld = p.Withheld || cliFieldValue(line, "withheld") == "true"
		}
	}
	return p
}

func p5FakeSummary(t *testing.T, label string, rec p5RunRecord, fake *p5FakeModel) {
	t.Helper()
	fake.mu.Lock()
	defer fake.mu.Unlock()
	t.Logf("[P5-fake] %s arm=%s task=%s status=%s correct=%v desc_bytes=%d help_tool=%v help_result_bytes=%d help_calls=%d doc_offset=%d evidence_offset=%d multi_id=%d collab_skill_loaded=%v",
		label, rec.Arm, rec.Task, rec.RunStatus, rec.Auto.Correct, rec.ModelVisible.FactsDescriptionBytes,
		rec.ModelVisible.HelpToolPresent, len(fake.helpResult), rec.ToolCalls.SakerHelp,
		rec.ToolCalls.SakerFactsDocOffset, rec.ToolCalls.SakerFactsEvidenceOffset,
		rec.ToolCalls.SakerFactsMultiID, fake.collabMarker)
}

// TestP5ReadHelpFakeModel verifies both arms against a local scripted model
// through the real harness/Saker session: tool visibility, saker_help use,
// facts/doc/evidence pagination, auto scoring, misread signals and result
// persistence. It needs binaries but no key. P5_ARMS controls the arms (default
// full,layered; use P5_ARMS=full when the harness binary predates layered).
func TestP5ReadHelpFakeModel(t *testing.T) {
	if os.Getenv("P5_FAKE") != "1" {
		t.Skip("set P5_FAKE=1 (plus SAKER_HARNESS_BIN, SAKER_SCAN_BIN, SAKER_BIN) to run the scripted P5 verification")
	}
	set := p5NewRunSet(t, "fake", true, false)
	tasks := p5SelectTasks(t, set.Tasks)
	arms := set.Arms
	t.Logf("[P5-fake] run set dir: %s arms=%v tasks=%d runs=%d", set.OutDir, arms, len(tasks), set.RunsPerTask)
	written := 0
	byArm := map[string]*p5FakeModel{}
	var records []p5RunRecord
	for _, arm := range arms {
		for _, task := range tasks {
			for _, r := range set.RunIndices {
				fake := newP5FakeModel()
				upstream := httptest.NewServer(fake)
				rec, _ := p5ExecuteRun(t, set, arm, task, r, upstream.URL, []string{"fake-key"}, fake)
				upstream.Close()
				written++
				byArm[arm] = fake
				records = append(records, rec)
				p5FakeSummary(t, "fake", rec, fake)
				if rec.RunStatus != "done" {
					t.Errorf("arm=%s task=%s run=%d: run_status=%q, want done (error=%q)", arm, task.ID, r, rec.RunStatus, rec.Error)
				}
				if !rec.Contract.ArmOK {
					t.Errorf("arm=%s task=%s run=%d: arm contract: %s", arm, task.ID, r, rec.Contract.Detail)
				}
				if !rec.Auto.Correct {
					t.Errorf("arm=%s task=%s run=%d: auto_correct=false (checks=%+v answer=%q)", arm, task.ID, r, rec.Checks, p4Clip(rec.Answer, 400))
				}
				if len(rec.Auto.MisreadFlags) > 0 {
					t.Errorf("arm=%s task=%s run=%d: unexpected misread flags %v", arm, task.ID, r, rec.Auto.MisreadFlags)
				}
				if rec.ToolCalls.Bash != 0 || rec.ModelVisible.BashVisible {
					t.Errorf("arm=%s task=%s run=%d: bash visible=%v calls=%d, want hidden/0", arm, task.ID, r, rec.ModelVisible.BashVisible, rec.ToolCalls.Bash)
				}
				if arm == "full" {
					if rec.ModelVisible.HelpToolPresent || rec.ToolCalls.SakerHelp != 0 {
						t.Errorf("full arm task=%s: help present=%v calls=%d, want absent/0", task.ID, rec.ModelVisible.HelpToolPresent, rec.ToolCalls.SakerHelp)
					}
				} else {
					if !rec.ModelVisible.HelpToolPresent || rec.ToolCalls.SakerHelp == 0 {
						t.Errorf("layered arm task=%s: help present=%v calls=%d, want present/used", task.ID, rec.ModelVisible.HelpToolPresent, rec.ToolCalls.SakerHelp)
					}
					foundFacts := false
					for _, topic := range rec.ToolCalls.SakerHelpTopics {
						if topic == "facts" {
							foundFacts = true
						}
					}
					if !foundFacts {
						t.Errorf("layered arm task=%s: help topics=%v, want facts", task.ID, rec.ToolCalls.SakerHelpTopics)
					}
				}
				if !rec.ModelVisible.CollabSkillLoaded {
					t.Errorf("arm=%s task=%s: frozen collaborate skill marker not found in model prompt; frozen skill may not be loaded", arm, task.ID)
				}
				switch task.ID {
				case "large-fact":
					if rec.ToolCalls.SakerFactsDocOffset < 2 {
						t.Errorf("large-fact: doc_offset calls=%d, want >=2 (3+ pages)", rec.ToolCalls.SakerFactsDocOffset)
					}
					if len(rec.Markers.TraceMissing) > 0 {
						t.Errorf("large-fact: trace markers missing: %v", rec.Markers.TraceMissing)
					}
					if rec.Fixture.DocBytes["large_fact"] <= 2*cliMaxBytes {
						t.Errorf("large-fact fixture doc=%d bytes, want > %d", rec.Fixture.DocBytes["large_fact"], 2*cliMaxBytes)
					}
				case "withdrawn-state":
					if rec.ToolCalls.SakerFactsMultiID < 1 {
						t.Errorf("withdrawn-state: multi-id error-recovery call missing (multi_id=%d)", rec.ToolCalls.SakerFactsMultiID)
					}
					if len(rec.Markers.TraceMissing) > 0 {
						t.Errorf("withdrawn-state: trace markers missing: %v", rec.Markers.TraceMissing)
					}
				case "paging-preview":
					if rec.ToolCalls.SakerFactsMultiID < 1 {
						t.Errorf("paging-preview: multi-id preview call missing (multi_id=%d)", rec.ToolCalls.SakerFactsMultiID)
					}
					if rec.ToolCalls.SakerFactsEvidenceOffset < 1 {
						t.Errorf("paging-preview: evidence_offset calls=%d, want >=1", rec.ToolCalls.SakerFactsEvidenceOffset)
					}
					if rec.ToolCalls.SakerFactsDocOffset < 2 {
						t.Errorf("paging-preview: doc_offset calls=%d, want >=2 (one per fact)", rec.ToolCalls.SakerFactsDocOffset)
					}
					if len(rec.Markers.TraceMissing) > 0 {
						t.Errorf("paging-preview: trace markers missing: %v", rec.Markers.TraceMissing)
					}
				case "blocked-evidence":
					if rec.ToolCalls.SakerFactsEvidenceOffset < 2 {
						t.Errorf("blocked-evidence: evidence_offset calls=%d, want >=2 (blocked page + recovery at offset=2)", rec.ToolCalls.SakerFactsEvidenceOffset)
					}
					if len(rec.Markers.TraceMissing) > 0 {
						t.Errorf("blocked-evidence: trace markers missing: %v", rec.Markers.TraceMissing)
					}
				case "claim-version-drift":
					if rec.ToolCalls.SakerFactsDocOffset < 2 {
						t.Errorf("claim-version-drift: doc_offset calls=%d, want >=2 (old page 2 + restart at 0)", rec.ToolCalls.SakerFactsDocOffset)
					}
					if !rec.Fixture.MutationTriggered {
						t.Error("claim-version-drift: fixture mutation did not trigger; the model may not have read page 1")
					}
					if len(rec.Markers.TraceMissing) > 0 {
						t.Errorf("claim-version-drift: trace markers missing: %v", rec.Markers.TraceMissing)
					}
				case "withdraw-mid-read":
					if rec.ToolCalls.SakerFactsDocOffset < 1 {
						t.Errorf("withdraw-mid-read: doc_offset calls=%d, want >=1 (page 2 after withdrawal)", rec.ToolCalls.SakerFactsDocOffset)
					}
					if !rec.Fixture.MutationTriggered {
						t.Error("withdraw-mid-read: fixture mutation did not trigger; the model may not have read page 1")
					}
					if len(rec.Markers.TraceMissing) > 0 {
						t.Errorf("withdraw-mid-read: trace markers missing: %v", rec.Markers.TraceMissing)
					}
				case "multi-id-preview":
					if rec.ToolCalls.SakerFactsMultiID < 1 {
						t.Errorf("multi-id-preview: multi-id preview call missing (multi_id=%d)", rec.ToolCalls.SakerFactsMultiID)
					}
					if len(rec.Markers.TraceMissing) > 0 {
						t.Errorf("multi-id-preview: trace markers missing: %v", rec.Markers.TraceMissing)
					}
				}
			}
		}
	}
	// Cross-arm assertions: both arms share the frozen Skill; layered makes the
	// resident facts description shorter and exposes the full contract through
	// saker_help; layered saker_help output equals full's long facts description.
	if full, ok := byArm["full"]; ok {
		if layered, ok := byArm["layered"]; ok {
			full.mu.Lock()
			fullDesc := full.factsDesc
			layered.mu.Lock()
			layerDesc := layered.factsDesc
			helpResult := layered.helpResult
			layered.mu.Unlock()
			full.mu.Unlock()
			t.Logf("[P5-fake] facts description: full=%dB layered=%dB; layered help(facts)=%dB", len(fullDesc), len(layerDesc), len(helpResult))
			if len(fullDesc) == 0 || len(layerDesc) == 0 {
				t.Errorf("could not capture saker_facts descriptions (full=%d layered=%d)", len(fullDesc), len(layerDesc))
			}
			if !(len(layerDesc) < len(fullDesc)) {
				t.Errorf("layered saker_facts description (%d B) is not shorter than full (%d B)", len(layerDesc), len(fullDesc))
			}
			if helpResult != fullDesc {
				t.Errorf("layered saker_help(facts) result (%d B) != full saker_facts description (%d B)", len(helpResult), len(fullDesc))
			}
		}
	}
	p5FinalizeRunSet(t, set, written)

	// Result persistence checks: runs.jsonl and per-run files exist and parse.
	rawLines, err := os.ReadFile(filepath.Join(set.OutDir, "runs.jsonl"))
	if err != nil {
		t.Fatalf("read runs.jsonl: %v", err)
	}
	saved := 0
	for _, line := range strings.Split(strings.TrimSpace(string(rawLines)), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var r p5RunRecord
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatalf("runs.jsonl line does not parse: %v", err)
		}
		saved++
		if r.Schema != p5RunSchema || r.Arm == "" || r.Task == "" || r.Run == 0 {
			t.Errorf("runs.jsonl line missing required fields: %+v", r)
		}
	}
	if saved != written {
		t.Errorf("runs.jsonl has %d lines, want %d", saved, written)
	}
	for _, rec := range records {
		path := filepath.Join(set.OutDir, "runs", fmt.Sprintf("%s-%s-r%d.json", rec.Arm, rec.Task, rec.Run))
		if _, err := os.Stat(path); err != nil {
			t.Errorf("missing per-run record %s: %v", path, err)
		}
	}
	if _, err := os.Stat(filepath.Join(set.OutDir, "meta.json")); err != nil {
		t.Errorf("missing meta.json: %v", err)
	}
	if t.Failed() {
		t.Logf("[P5-fake] FAILED; results kept at %s", set.OutDir)
		return
	}
	t.Logf("[P5-fake] OK: %d runs written under %s", written, set.OutDir)
}
