package main

// P4 follow-up real-model check for the real Saker facts detail paging.
//
// The CLI/real-session e2e test proves the tool pages a large fact with a
// scripted model. This explicit evaluation asks a real model to read the body
// to the end through saker_facts using next_offset. It is not a CI test:
// requires P4_REAL=1, the built binaries and a key file; default skip.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
)

type p4FactRecord struct {
	Label            string       `json:"label"`
	Run              int          `json:"run"`
	RunID            string       `json:"run_id"`
	FactID           string       `json:"fact_id"`
	RunStatus        string       `json:"run_status"`
	DurationMS       int64        `json:"duration_ms"`
	Answer           string       `json:"answer"`
	Correct          bool         `json:"correct"`
	AnswerMarkers    []string     `json:"answer_markers"`
	TraceMarkers     []string     `json:"trace_markers"`
	NativeCalls      []p4ToolCall `json:"native_calls"`
	NativePaging     bool         `json:"native_paging"`
	BashCommands     []string     `json:"bash_commands"`
	RequestCount     int          `json:"request_count"`
	PromptTokens     int          `json:"prompt_tokens"`
	CompletionTokens int          `json:"completion_tokens"`
	Error            string       `json:"error,omitempty"`
}

const p4FactQuestion = "只读读取事实 %s 的完整正文：它是一篇长文档，正文以 P4-DOC-START 开头、P4-DOC-MIDDLE 在中间、P4-DOC-END 结尾。请用只读工具按 next_offset 续读直到 has_more=false；不要写账本、不要执行扫描。只在最终回复中给出：是否读完整（是/否）、首标记、中间标记、尾标记，以及读取的页数。"

func TestP4RealModelFactDetailPaging(t *testing.T) {
	if os.Getenv("P4_REAL") != "1" {
		t.Skip("set P4_REAL=1, SAKER_HARNESS_BIN, SAKER_SCAN_BIN, SAKER_BIN and P4_KEY_FILE to run the real-model fact detail evaluation")
	}
	label := strings.TrimSpace(os.Getenv("P4_FACT_LABEL"))
	if label == "" {
		label = "F"
	}
	exclude := strings.TrimSpace(os.Getenv("P4_EXCLUDE"))
	if exclude == "" {
		exclude = "benchmark"
	}
	runs := 1
	if raw := strings.TrimSpace(os.Getenv("P4_RUNS")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			runs = n
		}
	}
	for i := 1; i <= runs; i++ {
		runIdx := i
		t.Run(fmt.Sprintf("%s-run%d", label, runIdx), func(t *testing.T) {
			runP4FactOnce(t, label, runIdx, exclude)
		})
	}
}

func p4FactDoc() string {
	var b strings.Builder
	b.WriteString("P4-DOC-START\n")
	for i := 0; i < 900; i++ {
		fmt.Fprintf(&b, "p4-fact-%04d-ABCDEFGHIJKLMNOPQRSTUVWXYZ\n", i)
		if i == 449 {
			b.WriteString("P4-DOC-MIDDLE\n")
		}
	}
	b.WriteString("P4-DOC-END\n")
	return b.String()
}

func runP4FactOnce(t *testing.T, label string, runIdx int, exclude string) {
	t.Helper()
	upstream := strings.TrimSpace(os.Getenv("P4_UPSTREAM"))
	if upstream == "" {
		upstream = p4UpstreamDefault
	}
	modelName := strings.TrimSpace(os.Getenv("P4_MODEL"))
	if modelName == "" {
		modelName = p4ModelDefault
	}
	keyFile := strings.TrimSpace(os.Getenv("P4_KEY_FILE"))
	if keyFile == "" {
		t.Skip("set P4_KEY_FILE to run the real-model fact detail evaluation")
	}
	keys, err := readP4Keys(keyFile, strings.TrimSpace(os.Getenv("P4_KEY_FILE_2")))
	if err != nil {
		t.Skipf("no model key: %v", err)
	}
	timeout := 180 * time.Second
	if raw := strings.TrimSpace(os.Getenv("P4_RUN_TIMEOUT_SEC")); raw != "" {
		if sec, err := strconv.Atoi(raw); err == nil && sec > 0 {
			timeout = time.Duration(sec) * time.Second
		}
	}

	proxy := &p4Proxy{
		upstream: upstream, keys: keys, client: &http.Client{Timeout: 240 * time.Second},
		session: fmt.Sprintf("p4-fact-%s-%d", label, time.Now().UnixNano()),
	}
	for _, name := range strings.Split(os.Getenv("P4_STRIP_TOOLS"), ",") {
		if name = strings.TrimSpace(name); name != "" {
			proxy.stripTools = append(proxy.stripTools, name)
		}
	}
	modelSrv := httptest.NewServer(proxy)
	defer modelSrv.Close()

	env, _, cleanup := newP4Env(t, modelSrv.URL, modelName, exclude)
	defer cleanup()
	fact, err := env.p.Store.AddFact(model.Fact{
		Kind: "note", Title: "P4-LARGE-FACT-BODY", Summary: "large fact for P4 detail paging",
		Doc: p4FactDoc(), EvidenceIDs: []string{"e_1", "e_2", "e_3"},
	})
	if err != nil {
		t.Fatal(err)
	}
	question := fmt.Sprintf(p4FactQuestion, fact.ID)
	in, err := env.p.Store.CreateIntent(model.Intent{
		Title:       "P4 大事实正文读取",
		Description: question,
	})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	runID, err := env.k.srv.StartRun(in.ID)
	if err != nil {
		t.Fatalf("start executor run: %v", err)
	}
	run, settled := p4WaitRun(env.p, runID, timeout)
	duration := time.Since(start)
	rec := p4FactRecord{Label: label, Run: runIdx, RunID: runID, FactID: fact.ID}
	if settled {
		rec.RunStatus = run.Status
	} else {
		rec.RunStatus = "timeout"
		rec.Error = fmt.Sprintf("run did not settle within %s", timeout)
	}
	rec.DurationMS = duration.Milliseconds()

	exchanges := proxy.snapshot()
	rec.RequestCount = len(exchanges)
	reqs := make([]p4Request, 0, len(exchanges))
	resps := make([]p4Response, 0, len(exchanges))
	for _, ex := range exchanges {
		if ex.err != "" || ex.status >= 400 {
			rec.Error = strings.TrimSpace(ex.err)
			if rec.Error == "" {
				rec.Error = fmt.Sprintf("upstream HTTP %d", ex.status)
			}
		}
		var req p4Request
		_ = json.Unmarshal(ex.reqBody, &req)
		reqs = append(reqs, req)
		resps = append(resps, parseP4Response(ex.respBody, req.Stream))
	}
	rec.PromptTokens, rec.CompletionTokens = sumP4Usage(resps)

	markers := []string{"P4-DOC-START", "P4-DOC-MIDDLE", "P4-DOC-END"}
	answer := ""
	for i := len(resps) - 1; i >= 0; i-- {
		if strings.TrimSpace(resps[i].Content) != "" {
			answer = resps[i].Content
			if len(resps[i].ToolCalls) == 0 {
				break
			}
		}
	}
	rec.Answer = answer
	for _, marker := range markers {
		if strings.Contains(answer, marker) {
			rec.AnswerMarkers = append(rec.AnswerMarkers, marker)
		}
	}
	toolText := ""
	if len(reqs) > 0 {
		last := reqs[len(reqs)-1]
		var tb strings.Builder
		for _, msg := range last.Messages {
			if msg.Role == "tool" {
				tb.WriteString(e2eContentText(msg.Content))
				tb.WriteByte('\n')
			}
			for _, tc := range msg.ToolCalls {
				name := tc.Function.Name
				switch {
				case strings.HasPrefix(name, "saker_"):
					rec.NativeCalls = append(rec.NativeCalls, p4ToolCall{Name: name, Args: tc.Function.Arguments})
					if name == "saker_facts" && (strings.Contains(tc.Function.Arguments, "doc_offset") || strings.Contains(tc.Function.Arguments, "evidence_offset")) {
						rec.NativePaging = true
					}
				case name == "bash":
					var args struct {
						Command string `json:"command"`
					}
					_ = json.Unmarshal([]byte(tc.Function.Arguments), &args)
					rec.BashCommands = append(rec.BashCommands, args.Command)
				}
			}
		}
		toolText = tb.String()
	}
	for _, marker := range markers {
		if strings.Contains(toolText, marker) {
			rec.TraceMarkers = append(rec.TraceMarkers, marker)
		}
	}
	rec.Correct = len(rec.AnswerMarkers) == len(markers) && len(rec.TraceMarkers) == len(markers)

	outDir := strings.TrimSpace(os.Getenv("P4_OUT"))
	if outDir == "" {
		outDir = filepath.Join(os.TempDir(), "saker-p4-real")
	}
	if err := os.MkdirAll(outDir, 0o755); err == nil {
		raw, _ := json.MarshalIndent(rec, "", "  ")
		_ = os.WriteFile(filepath.Join(outDir, fmt.Sprintf("fact-%s-run%d.json", label, runIdx)), raw, 0o644)
	}
	t.Logf("label=%s run=%d status=%s duration=%s correct=%v native_paging=%v native=%d bash=%d reqs=%d tokens=%d/%d answer_markers=%v trace_markers=%v",
		label, runIdx, rec.RunStatus, duration.Round(time.Millisecond), rec.Correct, rec.NativePaging,
		len(rec.NativeCalls), len(rec.BashCommands), rec.RequestCount, rec.PromptTokens, rec.CompletionTokens,
		rec.AnswerMarkers, rec.TraceMarkers)
	for _, call := range rec.NativeCalls {
		t.Logf("native call: %s %s", call.Name, p4Clip(call.Args, 400))
	}
	for _, cmd := range rec.BashCommands {
		t.Logf("bash: %s", p4Clip(cmd, 300))
	}
	if rec.Error != "" {
		t.Logf("error: %s", rec.Error)
	}
}
