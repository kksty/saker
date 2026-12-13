package verifier

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

type stubExec struct {
	body    string // written to review.json, empty means "writes nothing"
	fail    bool
	lastReq executor.Request
}

func (s *stubExec) Name() string { return "stub" }

func (s *stubExec) Run(ctx context.Context, req executor.Request, emit func(executor.Event)) (executor.Result, error) {
	s.lastReq = req
	if s.fail {
		return executor.Result{ExitCode: 1, Output: "boom"}, nil
	}
	if s.body != "" {
		if err := os.WriteFile(filepath.Join(req.WorkDir, VerdictPath), []byte(s.body), 0o644); err != nil {
			return executor.Result{ExitCode: 1}, err
		}
	}
	return executor.Result{ExitCode: 0, Events: 3}, nil
}

func setup(t *testing.T) (*store.Store, *model.Fact, string) {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "in_1"), 0o755); err != nil {
		t.Fatal(err)
	}
	// The reviewer is given the cited bytes; a fixture that only names a path
	// would test the digest path with a missing file (a legitimate
	// needs_evidence, not the behavior under test here).
	if err := os.WriteFile(filepath.Join(root, "in_1", "proof.html"), []byte("HTTP/1.1 200 OK\nadmin visible"), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(root, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	ev, err := st.AddEvidence(model.Evidence{URI: "in_1/proof.html", Name: "proof.html"})
	if err != nil {
		t.Fatal(err)
	}
	f, err := st.AddFact(model.Fact{
		IntentID: "in_1", Kind: "vuln", Title: "/admin 越权",
		Summary: "普通用户可读订单", Doc: "GET /admin (Cookie uid=2) → 200",
		EvidenceIDs: []string{ev.ID}, Origin: model.OriginDeclared,
	})
	if err != nil {
		t.Fatal(err)
	}
	return st, &f, root
}

// CanReview is the only admission rule: a report-bound finding (vuln/cred) that
// is not withdrawn and not already running. A note or observation is not a
// report finding, and a withdrawn fact has nothing a reviewer may re-prove.
func TestCanReviewAdmission(t *testing.T) {
	withdrawnAt := time.Now()
	cases := []struct {
		name string
		f    model.Fact
		busy bool
		want bool
	}{
		{"active vuln", model.Fact{ID: "f_1", Kind: "vuln"}, false, true},
		{"active cred", model.Fact{ID: "f_2", Kind: "cred"}, false, true},
		{"withdrawn vuln", model.Fact{ID: "f_3", Kind: "vuln", RetractedAt: &withdrawnAt}, false, false},
		{"note", model.Fact{ID: "f_4", Kind: "note"}, false, false},
		{"host", model.Fact{ID: "f_5", Kind: "host"}, false, false},
		{"service", model.Fact{ID: "f_6", Kind: "service"}, false, false},
		{"loot", model.Fact{ID: "f_7", Kind: "loot"}, false, false},
		{"in flight vuln", model.Fact{ID: "f_8", Kind: "vuln"}, true, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			v := New(nil, nil, "")
			if c.busy {
				if !v.claim(c.f.ID) {
					t.Fatal("fixture could not claim the fact")
				}
				defer v.release(c.f.ID)
			}
			if got := v.CanReview(c.f); got != c.want {
				t.Fatalf("CanReview(%+v busy=%v) = %v, want %v", c.f, c.busy, got, c.want)
			}
		})
	}
}

// A run appends one review record; it does not rewrite the fact. The fact keeps
// its claim version and stays active, and a second run can only be admitted
// after the first releases its claim.
func TestRunPassAppendsRecordWithoutChangingFact(t *testing.T) {
	st, f, root := setup(t)
	ex := &stubExec{body: `{"verdict":"pass","notes":"重跑一致","proof":"curl -H Cookie:uid=2 /admin → 200"}`}
	v := New(st, ex, root)

	rev, err := v.Run(context.Background(), f.ID)
	if err != nil {
		t.Fatal(err)
	}
	if rev.Verdict != "pass" || !strings.Contains(rev.Notes, "证明：") {
		t.Fatalf("review = %+v", rev)
	}
	got, _ := st.FactByID(f.ID)
	if got.Withdrawn() || got.ClaimVersion != f.ClaimVersion || got.ClaimHash != f.ClaimHash {
		t.Fatalf("review rewrote the fact: before=%+v after=%+v", f, got)
	}
	reviews := st.Reviews(f.ID)
	if len(reviews) != 1 || reviews[0].Verdict != "pass" || reviews[0].ClaimVersion != f.ClaimVersion {
		t.Fatalf("review record not bound to the judged version: %+v", reviews)
	}
	if ex.lastReq.WorkDir == "" || !strings.Contains(ex.lastReq.Prompt, "/admin 越权") {
		t.Fatalf("prompt/workdir not built: %+v", ex.lastReq)
	}
	if !strings.Contains(ex.lastReq.Prompt, filepath.Join("in_1", "proof.html")) {
		t.Fatalf("evidence path missing from prompt")
	}
}

// needs_evidence is a record, not a fact state: the fact is unchanged and the
// finding can be re-reviewed later.
func TestRunNeedsEvidenceOnlyAppendsRecord(t *testing.T) {
	st, f, root := setup(t)
	ex := &stubExec{body: `{"verdict":"needs_evidence","notes":"重跑 403，结论不成立"}`}
	v := New(st, ex, root)
	if _, err := v.Run(context.Background(), f.ID); err != nil {
		t.Fatal(err)
	}
	got, _ := st.FactByID(f.ID)
	if got.Withdrawn() || got.ClaimVersion != f.ClaimVersion {
		t.Fatalf("needs_evidence changed the fact: %+v", got)
	}
	if reviews := st.Reviews(f.ID); len(reviews) != 1 || reviews[0].Verdict != "needs_evidence" {
		t.Fatalf("review record = %+v", reviews)
	}
}

// A reject is recorded; it does not mark the fact rejected because a fact has no
// such state. Only withdrawal makes it unusable, and that is the author's or
// operator's act.
func TestRunRejectOnlyAppendsRecord(t *testing.T) {
	st, f, root := setup(t)
	ex := &stubExec{body: `{"verdict":"reject","notes":"明确否定"}`}
	v := New(st, ex, root)
	if _, err := v.Run(context.Background(), f.ID); err != nil {
		t.Fatal(err)
	}
	got, _ := st.FactByID(f.ID)
	if got.Withdrawn() || got.ClaimVersion != f.ClaimVersion {
		t.Fatalf("reject changed the fact: %+v", got)
	}
	if reviews := st.Reviews(f.ID); len(reviews) != 1 || reviews[0].Verdict != "reject" {
		t.Fatalf("review record = %+v", reviews)
	}
}

// A run that ends normally without writing a verdict delivered no judgment. The
// attempt is recorded with the platform's reason, never as a model verdict, and
// the fact is left alone.
func TestRunWithoutVerdictRecordsAnAttempt(t *testing.T) {
	st, f, root := setup(t)
	ex := &stubExec{}
	v := New(st, ex, root)
	rev, err := v.Run(context.Background(), f.ID)
	if err != nil {
		t.Fatal(err)
	}
	if rev.Kind != model.ReviewKindAttempt || rev.IsJudgment() {
		t.Fatalf("review = %+v, want an attempt record", rev)
	}
	if rev.Notes != "" || !strings.Contains(rev.Diagnostic, "没有给出可用判定") {
		t.Fatalf("attempt notes/diagnostic = %q / %q", rev.Notes, rev.Diagnostic)
	}
}

func TestRunRejectsIneligible(t *testing.T) {
	st, f, root := setup(t)
	// An observation is not a report-bound finding: CanReview refuses it before
	// any run is bought.
	host, _ := st.AddFact(model.Fact{IntentID: "in_1", Kind: "host", Title: "10.0.0.5"})
	v := New(st, &stubExec{}, root)
	if _, err := v.Run(context.Background(), host.ID); err == nil || !strings.Contains(err.Error(), "vuln/cred") {
		t.Fatalf("an observation was admitted to review: %v", err)
	}
	// A completed review releases the claim, so the same assertion can be
	// reviewed again: records are append-only and do not retire the finding.
	ex := &stubExec{body: `{"verdict":"pass","notes":"ok"}`}
	v2 := New(st, ex, root)
	if _, err := v2.Run(context.Background(), f.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := v2.Run(context.Background(), f.ID); err != nil {
		t.Fatalf("second review of the same active finding was refused: %v", err)
	}
	if reviews := st.Reviews(f.ID); len(reviews) != 2 {
		t.Fatalf("append-only reviews = %+v", reviews)
	}
}

// A static finding has no live surface: asking it for a dynamic re-run would
// reject it for the wrong reason, so the brief asks for a replay instead (D35).
func TestStaticFindingGetsReplayBrief(t *testing.T) {
	st, _, root := setup(t)
	ex := &stubExec{body: `{"verdict":"pass","notes":"重放一致"}`}
	v := New(st, ex, root)

	if err := os.WriteFile(filepath.Join(root, "in_1", "fw.bin"), []byte("ELF static sample"), 0o644); err != nil {
		t.Fatal(err)
	}
	proof, err := st.AddEvidence(model.Evidence{IntentID: "in_1", URI: "in_1/fw.bin", Name: "fw.bin"})
	if err != nil {
		t.Fatal(err)
	}
	staticFact, err := st.AddFact(model.Fact{
		IntentID: "in_1", Kind: "vuln", Title: "httpd 栈溢出", Proof: "static",
		Doc: `rizin -q -c 'pdf @ sym.handler' fw.bin`, Origin: model.OriginDeclared,
		EvidenceIDs: []string{proof.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := v.Run(context.Background(), staticFact.ID); err != nil {
		t.Fatal(err)
	}
	p := ex.lastReq.Prompt
	for _, want := range []string{"静态分析", "重放一次", "不要重新攻击"} {
		if !strings.Contains(p, want) {
			t.Fatalf("static brief missing %q:\n%s", want, p)
		}
	}
	if strings.Contains(p, "重新跑一次最小只读证明") {
		t.Fatal("static brief still asks for a dynamic re-run")
	}
}

// The brief must name the direction's registered premises with their current
// assertion version and recorded state. A review only re-runs a command: without
// these rows it cannot notice that the premise the conclusion was derived under
// has been withdrawn or rewritten. The three states are recorded/withdrawn/missing;
// none of them is a verdict, and none gates the reviewer's own judgement.
func TestReviewBriefCarriesPremisesWithVersionAndState(t *testing.T) {
	p := BuildPrompt(model.Fact{Kind: "vuln", Title: "读订单", Doc: "GET /admin"}, []string{"evidence/x.html"}, "10.0.0.0/24", []premiseRow{
		{ID: "f_a", Title: "管理员会话", Version: 3, Status: "recorded"},
		{ID: "f_b", Title: "内网可达", Version: 1, Status: "withdrawn"},
		{ID: "f_c", Version: 1, Status: "missing"},
	})
	for _, want := range []string{
		"## 本意图登记的前提", "f_a", "断言 v3", "未撤回",
		"f_b", "已撤回", "f_c", "不在账本里",
		"复核只看证据与断言版本", "判定仍按证据给出",
	} {
		if !strings.Contains(p, want) {
			t.Fatalf("review brief missing %q:\n%s", want, p)
		}
	}
	for _, banned := range []string{"未核验", "已否定", "不可作为前提", "needs_evidence 说明"} {
		if strings.Contains(p, banned) {
			t.Fatalf("review brief still names the removed premise state %q:\n%s", banned, p)
		}
	}
}

// No registered premise is itself information: the section must say so instead
// of disappearing, which would read as "there is nothing to check".
func TestReviewBriefSaysWhenNoPremiseIsRegistered(t *testing.T) {
	p := BuildPrompt(model.Fact{Kind: "vuln", Title: "x"}, nil, "", nil)
	if !strings.Contains(p, "## 本意图登记的前提") {
		t.Fatalf("premise section vanished:\n%s", p)
	}
	for _, want := range []string{"没有登记结构化前提", "在 notes 里写明这一点"} {
		if !strings.Contains(p, want) {
			t.Fatalf("empty premise list reads as silence (%q missing):\n%s", want, p)
		}
	}
}

// End to end: withdrawing a premise after the direction was created is exactly
// the drift the ledger cannot catch on its own (there is no cascade to the facts
// derived from it), so the reviewer's prompt must show the withdrawn row.
func TestReviewPromptShowsAWithdrawnPremise(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "in_1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "in_1", "proof.html"), []byte("HTTP/1.1 200 OK"), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(root, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	ev, err := st.AddEvidence(model.Evidence{URI: "in_1/proof.html", Name: "proof.html"})
	if err != nil {
		t.Fatal(err)
	}
	prem, err := st.AddFact(model.Fact{
		IntentID: "in_1", Kind: "service", Title: "管理面 8080",
		EvidenceIDs: []string{ev.ID}, Origin: model.OriginDeclared,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.ReviewFact(model.Review{FactID: prem.ID, Verdict: "pass"}); err != nil {
		t.Fatal(err)
	}
	in, err := st.CreateIntent(model.Intent{Title: "用管理员会话读订单", FromFactIDs: []string{prem.ID}})
	if err != nil {
		t.Fatal(err)
	}
	f, err := st.AddFact(model.Fact{
		IntentID: in.ID, Kind: "vuln", Title: "越权读订单",
		Summary: "普通用户可读全部订单", Doc: "GET /admin (Cookie uid=2) → 200",
		EvidenceIDs: []string{ev.ID}, Origin: model.OriginDeclared,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.WithdrawFact(prem.ID, "operator", "", "授权范围回收"); err != nil {
		t.Fatal(err)
	}

	ex := &stubExec{body: `{"verdict":"needs_evidence","notes":"前提已撤回"}`}
	if _, err := New(st, ex, root).Run(context.Background(), f.ID); err != nil {
		t.Fatal(err)
	}
	p := ex.lastReq.Prompt
	for _, want := range []string{"## 本意图登记的前提", prem.ID, "断言 v1", "已撤回"} {
		if !strings.Contains(p, want) {
			t.Fatalf("review prompt missing %q:\n%s", want, p)
		}
	}
}

func TestReadVerdictRejectsBadValues(t *testing.T) {
	dir := t.TempDir()
	cases := map[string]string{
		"not json":    "nope",
		"bad verdict": `{"verdict":"approved"}`,
		"no notes":    `{"verdict":"reject"}`,
	}
	for name, body := range cases {
		p := filepath.Join(dir, "v.json")
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := readVerdict(p); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}

// encoding/json matches an object key to a struct field case-insensitively, so a
// document carrying both "verdict" and "Verdict" assigned the same field twice
// and the last key won: the stored judgment could be the opposite of the value
// under the field the contract names. The duplicate must be refused, not
// silently resolved by document order.
func TestReadVerdictRefusesAmbiguousFieldSpellings(t *testing.T) {
	dir := t.TempDir()
	cases := map[string]string{
		"verdict then Verdict": `{"verdict":"pass","Verdict":"needs_evidence","notes":"ok"}`,
		"Verdict then verdict": `{"Verdict":"needs_evidence","verdict":"pass","notes":"ok"}`,
		"duplicate exact key":  `{"verdict":"pass","verdict":"needs_evidence"}`,
		"notes and Notes":      `{"verdict":"needs_evidence","notes":"原因","Notes":"被改写"}`,
		"proof and Proof":      `{"verdict":"pass","proof":"原文","Proof":"被改写"}`,
	}
	for name, body := range cases {
		p := filepath.Join(dir, "v.json")
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		_, err := readVerdict(p)
		if err == nil || !strings.Contains(err.Error(), "同名或仅大小写不同") {
			t.Errorf("%s: readVerdict = %v, want the ambiguity refused", name, err)
		}
	}
	// A single spelling is not ambiguous; a case variant encoding/json accepts
	// stays accepted, so this fix only removes the silent choice.
	p := filepath.Join(dir, "single.json")
	if err := os.WriteFile(p, []byte(`{"Verdict":"pass","notes":"ok"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := readVerdict(p)
	if err != nil || got.Verdict != "pass" {
		t.Fatalf("single-spelling verdict = %+v, %v", got, err)
	}
}

// The ambiguity scan must not be stricter than encoding/json. A key such as
// " verdict" is unknown to the decoder (it does not trim), so the document is
// unambiguous and must keep parsing; treating it as a second "verdict" would
// turn a valid judgment into an unusable attempt.
func TestReadVerdictIgnoresSpacedUnknownKeys(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "spaced.json")
	body := `{"verdict":"pass"," verdict":"needs_evidence","notes ":"not a contract key"}`
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := readVerdict(p)
	if err != nil || got.Verdict != "pass" {
		t.Fatalf("spaced unknown keys were treated as contract fields: %+v, %v", got, err)
	}
}

// Start claims before returning: two concurrent requests must not both get 202
// and then have one silently lose inside Run. The completion callback fires after
// the record is stored; the fact itself is only read, never rewritten.
func TestStartClaimsBeforeReturning(t *testing.T) {
	st, f, root := setup(t)
	ex := &stubExec{body: `{"verdict":"pass","notes":"重跑一致"}`}
	v := New(st, ex, root)
	done := make(chan struct{})
	if err := v.Start(context.Background(), f.ID, func() { close(done) }); err != nil {
		t.Fatal(err)
	}
	if err := v.Start(context.Background(), f.ID, nil); err == nil || !(strings.Contains(err.Error(), "正在复核") || strings.Contains(err.Error(), "只复核")) {
		t.Fatalf("second Start = %v, want a busy refusal", err)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("review did not finish")
	}
	got, ok := st.FactByID(f.ID)
	if !ok || got.Withdrawn() || got.ClaimVersion != f.ClaimVersion {
		t.Fatalf("review rewrote the fact: %+v", got)
	}
	if reviews := st.Reviews(f.ID); len(reviews) != 1 || reviews[0].Verdict != "pass" {
		t.Fatalf("verdict not recorded: %+v", reviews)
	}
}
