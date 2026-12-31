package ledger

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
)

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestDeclaredSeverityIsNormalizedOnceAndNeverInferred(t *testing.T) {
	casesRoot := t.TempDir()
	dir := filepath.Join(casesRoot, "in_1")
	writeFile(t, filepath.Join(dir, HandoffDir, HandoffFile), `
{"kind":"vuln","title":"a","severity":"critical"}
{"kind":"vuln","title":"b","severity":" HIGH "}
{"kind":"vuln","title":"c","severity":"severe"}
{"kind":"vuln","title":"d"}
`)
	d, err := ReadDeclared(casesRoot, dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Facts) != 4 {
		t.Fatalf("kept facts = %d, want 4 (an unusable grade must not drop the fact)", len(d.Facts))
	}
	if d.Facts[0].Severity != model.SeverityCritical || d.Facts[1].Severity != model.SeverityHigh {
		t.Fatalf("grades = %q/%q", d.Facts[0].Severity, d.Facts[1].Severity)
	}
	if d.Facts[2].Severity != "" {
		t.Fatalf("unknown grade was coerced to %q", d.Facts[2].Severity)
	}
	if d.Facts[3].Severity != "" {
		t.Fatalf("omitted grade must stay ungraded, got %q", d.Facts[3].Severity)
	}
	if len(d.Warnings) == 0 || !strings.Contains(strings.Join(d.Warnings, " "), "severe") {
		t.Fatalf("the ignored grade must be named in warnings, got %v", d.Warnings)
	}
}

func TestFactLevelFromFactIDsIsIgnoredOutLoud(t *testing.T) {
	casesRoot := t.TempDir()
	dir := filepath.Join(casesRoot, "in_1")
	writeFile(t, filepath.Join(dir, HandoffDir, HandoffFile), `
{"kind":"vuln","title":"派生结论","from_fact_ids":["f_1"],"confidence":"inferred"}
{"kind":"playbook","title":"打法","summary":"何时用","from_fact_ids":["f_1"]}
`)
	d, err := ReadDeclared(casesRoot, dir)
	if err != nil {
		t.Fatalf("ReadDeclared: %v", err)
	}
	if len(d.Facts) != 2 {
		t.Fatalf("want 2 kept lines, got %d", len(d.Facts))
	}
	if len(d.Facts[0].FromFactIDs) != 0 {
		t.Fatalf("fact kept a field the ledger does not record: %v", d.Facts[0].FromFactIDs)
	}
	if len(d.Facts[1].FromFactIDs) != 1 || d.Facts[1].FromFactIDs[0] != "f_1" {
		t.Fatalf("playbook source ids must survive: %v", d.Facts[1].FromFactIDs)
	}
	joined := strings.Join(d.Warnings, " ")
	if !strings.Contains(joined, "派生结论") || !strings.Contains(joined, "已忽略") {
		t.Fatalf("ignored fact citation was not reported: %v", d.Warnings)
	}
}

func TestReadDeclaredValidation(t *testing.T) {
	casesRoot := t.TempDir()
	dir := filepath.Join(casesRoot, "in_1")
	writeFile(t, filepath.Join(dir, "admin-200.html"), "<html></html>")
	writeFile(t, filepath.Join(dir, HandoffDir, HandoffFile), `
{"kind":"vuln","title":"/admin 越权","summary":"普通用户可读","doc":"GET /admin","evidence":["admin-200.html"],"confidence":"observed"}
{"kind":"host","title":"10.0.0.5"}
{"kind":"banana","title":"不在枚举里"}
not json at all
{"kind":"note","title":"证据不存在","evidence":["nope.txt"]}
{"kind":"note","title":"路径逃逸","evidence":["../../etc/passwd"]}
{"kind":"vuln","title":"/admin 越权","summary":"重复"}
{"kind":"playbook","title":"ThinkPHP RCE","summary":"5.0.x","doc":"curl ...","tags":["product:thinkphp","technique:rce"]}
`)
	d, err := ReadDeclared(casesRoot, dir)
	if err != nil {
		t.Fatalf("ReadDeclared: %v", err)
	}
	if len(d.Facts) != 5 {
		t.Fatalf("want 5 kept facts, got %d: %+v", len(d.Facts), d.Facts)
	}
	if d.Bad != 3 {
		t.Fatalf("want 3 rejected lines, got %d", d.Bad)
	}
	if got := d.Facts[0].Evidence; len(got) != 1 || got[0] != "admin-200.html" {
		t.Fatalf("evidence not kept: %v", got)
	}
	if d.Facts[1].Confidence != "" {
		t.Fatalf("omitted confidence became %q, want empty", d.Facts[1].Confidence)
	}
	if len(d.Facts[4].Tags) != 2 || d.Facts[4].Tags[0] != "product:thinkphp" {
		t.Fatalf("playbook tags not carried: %+v", d.Facts[4].Tags)
	}
	if d.Facts[0].Title != d.Facts[3].Title || d.Facts[0].DeclarationID == d.Facts[3].DeclarationID {
		t.Fatalf("two same-titled declarations must stay distinct: %+v", d.Facts)
	}
	missing := d.Facts[2]
	if missing.Title != "证据不存在" || len(missing.Evidence) != 0 {
		t.Fatalf("dangling fact = %+v", missing)
	}
	if len(missing.Refs) != 1 || missing.Refs[0].Scheme != model.RefFile || missing.Refs[0].Locator != "nope.txt" {
		t.Fatalf("dangling refs = %+v", missing.Refs)
	}
}

func TestReadDeclaredMissingFileIsNotAnError(t *testing.T) {
	casesRoot := t.TempDir()
	d, err := ReadDeclared(casesRoot, filepath.Join(casesRoot, "in_1"))
	if err != nil {
		t.Fatalf("missing handoff must not error: %v", err)
	}
	if len(d.Facts) != 0 {
		t.Fatalf("want 0 facts, got %d", len(d.Facts))
	}
}

func TestReadDeclaredArtifactAndProof(t *testing.T) {
	casesRoot := t.TempDir()
	dir := filepath.Join(casesRoot, "in_1")
	writeFile(t, filepath.Join(dir, "fw.bin"), "\x7fELF")
	writeFile(t, filepath.Join(dir, HandoffDir, HandoffFile), `
{"kind":"artifact","title":"固件 fw.bin","summary":"MIPS 路由器固件","evidence":["fw.bin"]}
{"kind":"vuln","title":"httpd 栈溢出","doc":"rizin -q -c 'pdf @ sym.handler' fw.bin","proof":"static","evidence":["fw.bin"]}
{"kind":"vuln","title":"拼错证明方式","proof":"statc","evidence":["fw.bin"]}
`)
	d, err := ReadDeclared(casesRoot, dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Facts) != 3 {
		t.Fatalf("want 3 facts, got %d: %+v", len(d.Facts), d.Facts)
	}
	if d.Facts[0].Kind != "artifact" {
		t.Fatalf("artifact kind rejected: %+v", d.Facts[0])
	}
	if d.Facts[1].Proof != "static" {
		t.Fatalf("static proof not kept: %q", d.Facts[1].Proof)
	}
	if d.Facts[0].Proof != "" || d.Facts[2].Proof != "" {
		t.Fatalf("proof was defaulted: %q / %q", d.Facts[0].Proof, d.Facts[2].Proof)
	}
	if !strings.Contains(strings.Join(d.Warnings, " "), "proof \"statc\"") {
		t.Fatalf("unknown proof was not reported: %v", d.Warnings)
	}
}

func TestResolveEvidenceClassifies(t *testing.T) {
	casesRoot := t.TempDir()
	dir := filepath.Join(casesRoot, "in_a")
	writeFile(t, filepath.Join(dir, "ok.txt"), "x")
	writeFile(t, filepath.Join(dir, HandoffDir, "ok.txt"), "x")
	writeFile(t, filepath.Join(casesRoot, "in_b", "proof.txt"), "x")
	writeFile(t, filepath.Join(filepath.Dir(casesRoot), "outside.txt"), "x")
	writeFile(t, filepath.Join(casesRoot, "direct.txt"), "x")

	for _, name := range []string{
		"",
		"../../outside.txt",
		"../direct.txt",
		casesRoot,
		filepath.Join(dir, "ok.txt"),
	} {
		if got, state := resolveEvidence(casesRoot, dir, name); state != evidenceInvalid {
			t.Fatalf("resolveEvidence(%q) = %q/%v, want invalid", name, got, state)
		}
	}
	if got, state := resolveEvidence(casesRoot, dir, "../in_b/proof.txt"); state != evidenceOK || got != "../in_b/proof.txt" {
		t.Fatalf("sibling case = %q/%v, want ok", got, state)
	}
	if got, state := resolveEvidence(casesRoot, dir, "../in_b/gone.txt"); state != evidenceMissing || got != "../in_b/gone.txt" {
		t.Fatalf("missing sibling = %q/%v, want missing", got, state)
	}
	got, state := resolveEvidence(casesRoot, dir, "missing.txt")
	if state != evidenceMissing || got != "missing.txt" {
		t.Fatalf("missing = %q/%v", got, state)
	}
	if got, state := resolveEvidence(casesRoot, dir, "ok.txt"); state != evidenceOK || got != "ok.txt" {
		t.Fatalf("ok = %q/%v", got, state)
	}
	if got, state := resolveEvidence(casesRoot, dir, ".saker/ok.txt"); state != evidenceOK || got != ".saker/ok.txt" {
		t.Fatalf("declared control-dir file = %q/%v, want ok", got, state)
	}
}

func TestReadDeclaredSinceOnlyNewLines(t *testing.T) {
	casesRoot := t.TempDir()
	dir := filepath.Join(casesRoot, "in_1")
	path := filepath.Join(dir, HandoffDir, HandoffFile)
	writeFile(t, path, `{"kind":"note","title":"第一轮"}`+"\n")

	first, err := ReadDeclaredSince(casesRoot, dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Facts) != 1 || first.Facts[0].Title != "第一轮" {
		t.Fatalf("first run = %+v", first.Facts)
	}
	if err := CommitDeclared(dir, first.Consumed); err != nil {
		t.Fatal(err)
	}

	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(`{"kind":"note","title":"第二轮"}` + "\n"); err != nil {
		t.Fatal(err)
	}
	f.Close()

	second, err := ReadDeclaredSince(casesRoot, dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Facts) != 1 || second.Facts[0].Title != "第二轮" {
		t.Fatalf("second run = %+v, want only the appended line", second.Facts)
	}
}

func TestReadDeclaredSinceRewrittenFile(t *testing.T) {
	casesRoot := t.TempDir()
	dir := filepath.Join(casesRoot, "in_1")
	path := filepath.Join(dir, HandoffDir, HandoffFile)
	writeFile(t, path, `{"kind":"note","title":"很长的第一轮"}`+"\n")
	if err := CommitDeclared(dir, 4096); err != nil {
		t.Fatal(err)
	}
	d, err := ReadDeclaredSince(casesRoot, dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Facts) != 1 || d.Facts[0].Title != "很长的第一轮" {
		t.Fatalf("rewritten file was skipped: %+v", d.Facts)
	}
}

func TestDeclarationIdentitySurvivesAHandoffRewrite(t *testing.T) {
	casesRoot := t.TempDir()
	dir := filepath.Join(casesRoot, "in_1")
	path := filepath.Join(dir, HandoffDir, HandoffFile)
	line := `{"kind":"note","title":"同一行","summary":"同一句"}`
	writeFile(t, path, line+"\n")

	first, err := ReadDeclaredSince(casesRoot, dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Facts) != 1 {
		t.Fatalf("first read = %+v", first.Facts)
	}

	writeFile(t, path, `{"kind":"note","title":"新一行"}`+"\n"+line+"\n")
	second, err := ReadDeclared(casesRoot, dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Facts) != 2 {
		t.Fatalf("second read = %+v", second.Facts)
	}
	if second.Facts[0].DeclarationID == first.Facts[0].DeclarationID {
		t.Fatal("a different line reused the same identity")
	}
	if second.Facts[1].DeclarationID != first.Facts[0].DeclarationID {
		t.Fatalf("the unchanged line changed identity across a rewrite: %q != %q",
			second.Facts[1].DeclarationID, first.Facts[0].DeclarationID)
	}

	st := openApplyLedger(t)
	run := applyRun(t, st, 0)
	for _, d := range []Declared{first, second} {
		for _, df := range d.Facts {
			if _, err := ApplyDeclaration(st, "in_1", run.ID, df, nil); err != nil {
				t.Fatal(err)
			}
		}
	}
	if facts := st.Snapshot().Facts; len(facts) != 2 {
		t.Fatalf("facts = %d, want one per declaration: %+v", len(facts), facts)
	}
}

func TestReadDeclaredEvidenceWithSource(t *testing.T) {
	casesRoot := t.TempDir()
	dir := filepath.Join(casesRoot, "in_1")
	writeFile(t, filepath.Join(dir, "admin-200.html"), "<html>ok</html>")
	writeFile(t, filepath.Join(dir, "scan.json"), "{}")
	writeFile(t, filepath.Join(dir, HandoffDir, HandoffFile), `
{"kind":"vuln","title":"带出处","evidence":[{"file":"admin-200.html","url":"https://target/admin"}]}
{"kind":"loot","title":"裸路径仍然等价","evidence":["scan.json"]}
{"kind":"vuln","title":"只有地址没有文件","evidence":[{"url":"https://target/no-snapshot"}]}
{"kind":"vuln","title":"artifact 等库","evidence":[{"artifact":"sha256:abc"}]}
`)
	d, err := ReadDeclared(casesRoot, dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Facts) != 4 {
		t.Fatalf("want 4 kept facts, got %d: %+v", len(d.Facts), d.Facts)
	}
	if d.Bad != 0 {
		t.Fatalf("want 0 rejected lines, got %d", d.Bad)
	}
	if got := d.Facts[0].From["admin-200.html"]; got != "url:https://target/admin" {
		t.Fatalf("source = %q", got)
	}
	if d.Facts[1].From != nil {
		t.Fatalf("a bare path has no source, got %v", d.Facts[1].From)
	}
	if len(d.Facts[0].Refs) != 0 {
		t.Fatalf("resolved file must not add refs: %+v", d.Facts[0].Refs)
	}
	for i, want := range []model.Ref{
		{Scheme: model.RefURL, Locator: "https://target/no-snapshot"},
		{Scheme: model.RefArtifact, Locator: "sha256:abc"},
	} {
		f := d.Facts[2+i]
		if len(f.Evidence) != 0 {
			t.Fatalf("%s has evidence %v", f.Title, f.Evidence)
		}
		if len(f.Refs) != 1 || f.Refs[0] != want {
			t.Fatalf("%s refs = %+v, want %+v", f.Title, f.Refs, want)
		}
	}
}

func TestReadDeclaredDanglingFileKeepsOrigin(t *testing.T) {
	casesRoot := t.TempDir()
	dir := filepath.Join(casesRoot, "in_1")
	writeFile(t, filepath.Join(dir, HandoffDir, HandoffFile), `
{"kind":"vuln","title":"文件被删了","evidence":[{"file":"gone.html","url":"https://target/admin"}]}
`)
	d, err := ReadDeclared(casesRoot, dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Facts) != 1 {
		t.Fatalf("facts = %+v", d.Facts)
	}
	want := []model.Ref{
		{Scheme: model.RefFile, Locator: "gone.html"},
		{Scheme: model.RefURL, Locator: "https://target/admin"},
	}
	got := d.Facts[0].Refs
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("refs = %+v, want %+v", got, want)
	}
}

func TestParseEvidenceRefsShapes(t *testing.T) {
	refs, ok := parseEvidenceRefs([]byte(`["a.txt",{"path":"b.txt","artifact":"sha256:x"}]`))
	if !ok || len(refs) != 2 {
		t.Fatalf("refs = %+v ok=%v", refs, ok)
	}
	if refs[0].File != "a.txt" || refs[1].File != "b.txt" || refs[1].Artifact != "sha256:x" {
		t.Fatalf("refs = %+v", refs)
	}
	if _, ok := parseEvidenceRefs([]byte(`{"file":"x"}`)); ok {
		t.Fatal("evidence must be a list")
	}
}

func TestTruncatedHandoffLeavesItsTailForTheNextRun(t *testing.T) {
	casesRoot := t.TempDir()
	dir := filepath.Join(casesRoot, "in_1")
	var b strings.Builder
	for i := 0; i <= MaxDeclaredFacts; i++ {
		fmt.Fprintf(&b, `{"kind":"note","title":"f%03d"}`+"\n", i)
	}
	writeFile(t, filepath.Join(dir, HandoffDir, HandoffFile), b.String())

	first, err := ReadDeclaredSince(casesRoot, dir)
	if err != nil {
		t.Fatal(err)
	}
	if !first.Truncated || len(first.Facts) != MaxDeclaredFacts {
		t.Fatalf("truncated=%v facts=%d, want true/%d", first.Truncated, len(first.Facts), MaxDeclaredFacts)
	}
	if err := CommitDeclared(dir, first.Consumed); err != nil {
		t.Fatal(err)
	}

	second, err := ReadDeclaredSince(casesRoot, dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Facts) != 1 || second.Facts[0].Title != fmt.Sprintf("f%03d", MaxDeclaredFacts) {
		t.Fatalf("tail after the cap was lost: %+v", second.Facts)
	}
}

func TestLiveWatchLeavesTheUnterminatedLine(t *testing.T) {
	casesRoot := t.TempDir()
	dir := filepath.Join(casesRoot, "in_1")
	path := filepath.Join(dir, HandoffDir, HandoffFile)
	writeFile(t, path, `{"kind":"note","title":"done"}`+"\n")
	first, err := ReadDeclaredFrom(casesRoot, dir, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Facts) != 1 || first.Consumed != int64(len(`{"kind":"note","title":"done"}`)+1) {
		t.Fatalf("facts=%+v consumed=%d", first.Facts, first.Consumed)
	}

	writeFile(t, path, `{"kind":"note","title":"done"}`+"\n"+`{"kind":"note","title":"typing`)
	live, err := ReadDeclaredFrom(casesRoot, dir, first.Consumed)
	if err != nil {
		t.Fatal(err)
	}
	if len(live.Facts) != 0 || live.Consumed != first.Consumed {
		t.Fatalf("the half-written line must wait: facts=%+v consumed=%d", live.Facts, live.Consumed)
	}
}

func TestDeclaredIdentityAndObservationMetadata(t *testing.T) {
	casesRoot := t.TempDir()
	dir := filepath.Join(casesRoot, "in_1")
	writeFile(t, filepath.Join(dir, HandoffDir, HandoffFile),
		`{"kind":"vuln","title":"同一观察","declaration_id":"obs-1","observed_at":"2026-11-01T09:00:00Z","execution_context_ref":"browser:ac_1","summary":"第一次"}`+"\n"+
			`{"kind":"vuln","title":"同一观察","declaration_id":"obs-1","observed_at":"2026-11-01T09:00:00Z","execution_context_ref":"browser:ac_1","summary":"第二次"}`+"\n"+
			`{"kind":"vuln","title":"同一观察","declaration_id":"obs-2"}`+"\n"+
			`{"kind":"vuln","title":"坏的观察","declaration_id":"obs-3","observed_at":"not-a-time"}`+"\n")
	d, err := ReadDeclared(casesRoot, dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Facts) != 2 {
		t.Fatalf("want the two distinct declarations, got %d: %+v", len(d.Facts), d.Facts)
	}
	if d.Bad != 1 {
		t.Fatalf("want only the bad timestamp rejected, got %d", d.Bad)
	}
	first := d.Facts[0]
	if first.DeclarationID != "obs-1" || first.ObservedAt == nil || first.ObservedAt.Format(time.RFC3339) != "2026-11-01T09:00:00Z" {
		t.Fatalf("observation metadata lost: %+v", first)
	}
	if first.ExecutionContextRef != "browser:ac_1" {
		t.Fatalf("execution context reference lost: %q", first.ExecutionContextRef)
	}
	if first.Summary != "第二次" {
		t.Fatalf("repeated identity did not supersede the earlier line: summary = %q", first.Summary)
	}
	joined := strings.Join(d.Infos, "\n")
	if !strings.Contains(joined, "同 ID") || !strings.Contains(joined, "obs-1") {
		t.Fatalf("supersession was not reported as info: %v", d.Infos)
	}
	if len(d.Warnings) != 1 || !strings.Contains(d.Warnings[0], "第 4 行无法解析") {
		t.Fatalf("want only the unparsable line reported, got %v", d.Warnings)
	}
	if d.Facts[1].DeclarationID != "obs-2" || d.Facts[1].DeclarationID == first.DeclarationID {
		t.Fatalf("two declarations with one title collapsed: %+v", d.Facts)
	}
}

func TestNormalizeStructuredNormalizesTheDeclaredBase(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"", ""},
		{"observed", "observed"},
		{"inferred", "inferred"},
		{" Inferred ", "inferred"},
		{"guess", ""},
	} {
		df := DeclaredFact{Kind: "note", Title: "结构化观察", DeclarationID: "obs-1", Confidence: tc.in}
		warnings, err := NormalizeStructured(&df, "", "")
		if err != nil {
			t.Fatalf("%q: %v", tc.in, err)
		}
		if df.Confidence != tc.want {
			t.Fatalf("input %q normalized to %q, want %q", tc.in, df.Confidence, tc.want)
		}
		if tc.in == "guess" && !strings.Contains(strings.Join(warnings, " "), "confidence \"guess\"") {
			t.Fatalf("unknown confidence was not reported: %v", warnings)
		}
	}
	for _, tc := range []struct{ in, want string }{
		{"", ""},
		{"dynamic", "dynamic"},
		{" Static ", "static"},
		{"statc", ""},
	} {
		df := DeclaredFact{Kind: "vuln", Title: "结构化证明", DeclarationID: "obs-proof", Proof: tc.in}
		warnings, err := NormalizeStructured(&df, "", "")
		if err != nil {
			t.Fatalf("proof %q: %v", tc.in, err)
		}
		if df.Proof != tc.want {
			t.Fatalf("proof input %q normalized to %q, want %q", tc.in, df.Proof, tc.want)
		}
		if tc.in == "statc" && !strings.Contains(strings.Join(warnings, " "), "proof \"statc\"") {
			t.Fatalf("unknown proof was not reported: %v", warnings)
		}
	}
}

func TestNormalizeStructuredRequiresWriterIdentity(t *testing.T) {
	df := DeclaredFact{Kind: "note", Title: "无身份"}
	if _, err := NormalizeStructured(&df, "", ""); err == nil || !errors.Is(err, ErrInvalidDeclaration) {
		t.Fatalf("identity-free declaration = %v, want ErrInvalidDeclaration", err)
	}
}

func TestDeclarationLengthWarningsNameTheFactTheyBelongTo(t *testing.T) {
	title := strings.Repeat("长", model.FactTitleRunes+1)
	df := DeclaredFact{
		Kind:    "note",
		Title:   title,
		Summary: strings.Repeat("字", model.FactSummaryRunes+1),
	}
	warnings := declarationLengthWarnings(df)
	if len(warnings) != 2 {
		t.Fatalf("got %d warnings, want title and summary warnings: %v", len(warnings), warnings)
	}
	for _, w := range warnings {
		// The graph attaches run warnings to a fact by this exact prefix.
		if !strings.HasPrefix(w, fmt.Sprintf("事实「%s」", title)) {
			t.Fatalf("warning %q is not attributed to fact %q", w, title)
		}
	}

	within := DeclaredFact{Kind: "note", Title: strings.Repeat("短", model.FactTitleRunes), Summary: strings.Repeat("字", model.FactSummaryRunes)}
	if got := declarationLengthWarnings(within); len(got) != 0 {
		t.Fatalf("length at the limit produced warnings: %v", got)
	}
}

func TestDeclarationLengthWarningsIgnoreHostIdentityPrefix(t *testing.T) {
	address := strings.Repeat("a", 40) + ".example.com:8080"
	if got := declarationLengthWarnings(DeclaredFact{Kind: "host", Title: address}); len(got) != 0 {
		t.Fatalf("long host address alone produced title warnings: %v", got)
	}
	got := declarationLengthWarnings(DeclaredFact{
		Kind:  "service",
		Title: address + " " + strings.Repeat("字", model.FactTitleRunes+1),
	})
	if len(got) != 1 || !strings.Contains(got[0], "标题描述（不含地址原值）") {
		t.Fatalf("long host description warnings = %v, want one description warning", got)
	}
}
