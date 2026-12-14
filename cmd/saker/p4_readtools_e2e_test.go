package main

// P4-c smoke: a real Saker executor session must see the native read-only
// tools and be able to read the ledger through them. Harness and scan are the
// real binaries; the model is the scripted gateway. No real model/key needed.

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
)

func TestP4SakerReadToolsSmoke(t *testing.T) {
	var calls int
	env := newE2EEnv(t, func(call e2eModelCall) e2eReply {
		calls++
		if strings.Contains(call.toolResult, "BUILD-ALPHA") {
			return e2eReply{text: "P4_SMOKE_OK"}
		}
		return e2eReply{callID: "p4-read", toolName: "saker_facts", toolArgs: `{"kind":"build"}`}
	})
	for _, title := range []string{"BUILD-ALPHA", "BUILD-BETA", "BUILD-GAMMA"} {
		if _, err := env.p.Store.AddFact(model.Fact{Kind: "build", Title: title, Summary: "synthetic build fact"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := env.p.Store.AddFact(model.Fact{Kind: "note", Title: "NOISE-ONE", Summary: "unrelated"}); err != nil {
		t.Fatal(err)
	}
	in, err := env.p.Store.CreateIntent(model.Intent{
		Title:       "P4-C 只读核对",
		Description: "只读查询 kind=build 的事实，列出标题，不写账本。",
	})
	if err != nil {
		t.Fatal(err)
	}
	runID, err := env.k.srv.StartRun(in.ID)
	if err != nil {
		t.Fatalf("start executor run: %v", err)
	}
	run := e2eWaitRun(t, env.p, runID, 90*time.Second)
	if run.Status != model.RunDone {
		t.Fatalf("run did not finish cleanly: %+v\n%s", run, e2eDiagnostics(env, in.ID, runID))
	}
	sawFacts := false
	for _, call := range env.gateway.snapshot() {
		if strings.Contains(call.toolResult, "BUILD-ALPHA") && strings.Contains(call.toolResult, "BUILD-GAMMA") {
			sawFacts = true
		}
	}
	if !sawFacts {
		t.Fatalf("native saker_facts result never reached the model; calls=%d\n%s", calls, e2eDiagnostics(env, in.ID, runID))
	}
}

// TestP4SakerFactsDetailPagingSmoke is the real-session counterpart of the
// CLI detail paging tests: a real harness/session calls the native saker_facts
// tool over a multi-page fact body and the fake model follows next_offset until
// the end. It verifies the model actually receives every byte, not just that
// the CLI can print a page. Requires SAKER_HARNESS_BIN, SAKER_SCAN_BIN and
// SAKER_BIN (the real saker executable); skipped otherwise.
func TestP4SakerFactsDetailPagingSmoke(t *testing.T) {
	if strings.TrimSpace(os.Getenv("SAKER_BIN")) == "" {
		t.Skip("set SAKER_BIN to a built saker executable to run the real-tool detail paging smoke")
	}
	var raw strings.Builder
	raw.WriteString("P4-DOC-START\n")
	for i := 0; i < 500; i++ {
		fmt.Fprintf(&raw, "p4-line-%04d-ABCDEFGHIJKLMNOPQRSTUVWXYZ\n", i)
	}
	raw.WriteString("P4-DOC-END\n")
	want := cliClean(raw.String())
	if len(want) <= cliMaxBytes {
		t.Fatalf("fixture body = %d bytes, want larger than one CLI page (%d)", len(want), cliMaxBytes)
	}

	var mu sync.Mutex
	var got strings.Builder
	var factID string
	var pages, nextOffset int
	var sawNotice bool
	onCall := func(call e2eModelCall) e2eReply {
		mu.Lock()
		defer mu.Unlock()
		if call.toolResult == "" {
			pages = 1
			return e2eReply{callID: "p4-doc-1", toolName: "saker_facts", toolArgs: fmt.Sprintf(`{"ids":[%q]}`, factID)}
		}
		var doc string
		var hasMore, sawDoc bool
		nextOffset = 0
		for _, line := range strings.Split(call.toolResult, "\n") {
			if !strings.HasPrefix(line, "type=fact_doc") {
				continue
			}
			sawDoc = true
			doc = cliFieldValue(line, "doc")
			hasMore = cliFieldValue(line, "has_more") == "true"
			if value := cliFieldValue(line, "next_offset"); value != "" {
				nextOffset, _ = strconv.Atoi(value)
			}
			break
		}
		if !sawDoc {
			return e2eReply{text: "P4_DOC_MISSING"}
		}
		if strings.Contains(call.toolResult, "type=notice") {
			sawNotice = true
		}
		got.WriteString(doc)
		if hasMore && nextOffset > 0 {
			if pages >= 12 {
				return e2eReply{text: "P4_DOC_LOOP"}
			}
			pages++
			return e2eReply{
				callID:   fmt.Sprintf("p4-doc-%d", pages),
				toolName: "saker_facts",
				toolArgs: fmt.Sprintf(`{"ids":[%q],"doc_offset":%d}`, factID, nextOffset),
			}
		}
		return e2eReply{text: "P4_DOC_OK"}
	}
	env := newE2EEnv(t, onCall)
	large, err := env.p.Store.AddFact(model.Fact{
		Kind: "note", Title: "P4-LARGE-DOC", Summary: "synthetic large fact",
		Doc: raw.String(), EvidenceIDs: []string{"e_1", "e_2"},
	})
	if err != nil {
		t.Fatal(err)
	}
	factID = large.ID
	in, err := env.p.Store.CreateIntent(model.Intent{
		Title:       "P4-C 大事实分页",
		Description: "只读读取一个大事实的完整正文，按 next_offset 续读直到读完；不写账本。",
	})
	if err != nil {
		t.Fatal(err)
	}
	runID, err := env.k.srv.StartRun(in.ID)
	if err != nil {
		t.Fatalf("start executor run: %v", err)
	}
	run := e2eWaitRun(t, env.p, runID, 90*time.Second)
	if run.Status != model.RunDone {
		t.Fatalf("run did not finish cleanly: %+v\n%s", run, e2eDiagnostics(env, in.ID, runID))
	}
	mu.Lock()
	body := got.String()
	pageCount := pages
	notice := sawNotice
	mu.Unlock()
	if pageCount < 2 {
		t.Fatalf("large fact read used %d page(s), want >= 2", pageCount)
	}
	if body != want {
		t.Fatalf("model received %d body bytes, want %d (match=%t)", len(body), len(want), body == want)
	}
	for _, marker := range []string{"P4-DOC-START", "P4-DOC-END"} {
		if !strings.Contains(body, marker) {
			t.Fatalf("reassembled body missing %q", marker)
		}
	}
	if !notice {
		t.Fatal("no continuation notice reached the model for a partial body")
	}
	docPages := 0
	for _, call := range env.gateway.snapshot() {
		if !strings.Contains(call.toolResult, "type=fact_doc") {
			continue
		}
		docPages++
		if len(call.toolResult) > cliMaxBytes {
			t.Fatalf("tool result page = %d bytes, want <= %d", len(call.toolResult), cliMaxBytes)
		}
		if strings.Contains(call.toolResult, "拆成更小") {
			t.Fatalf("single-id detail paging suggested splitting ids:\n%s", call.toolResult)
		}
	}
	if docPages < 2 {
		t.Fatalf("model saw %d doc page(s), want >= 2", docPages)
	}
}
