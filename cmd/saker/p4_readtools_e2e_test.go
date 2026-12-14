package main

// P4-c smoke: a real Saker executor session must see the native read-only
// tools and be able to read the ledger through them. Harness and scan are the
// real binaries; the model is the scripted gateway. No real model/key needed.

import (
	"strings"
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
