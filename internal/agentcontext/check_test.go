package agentcontext

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	return filepath.Join("..", "..")
}

// The corpus is the allow-list. If a new docs file, skill companion, cursor
// rule, or nested AGENTS.md appears, this test makes the context cost visible
// before the text can start occupying a context window by accident.
func TestCorpusCoversAgentFacingText(t *testing.T) {
	report, err := Check(repoRoot(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, finding := range report.Findings {
		t.Errorf("%s", finding.Error())
	}
	if len(report.Findings) != 0 {
		t.FailNow()
	}
	if len(report.Files) != len(Corpus) {
		t.Fatalf("audited %d files, corpus has %d entries", len(report.Files), len(Corpus))
	}
}

// This is the empirical measurement the audit decisions are based on: exact
// bytes and a deterministic token estimate for every file, plus the number of
// prose references that are now checked against code.
func TestReportMeasuresAgentContextCost(t *testing.T) {
	report, err := Check(repoRoot(t))
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Findings) != 0 {
		for _, finding := range report.Findings {
			t.Logf("finding: %s", finding.Error())
		}
	}
	totalBytes, totalTokens := 0, 0
	byLoad := map[LoadClass]int{}
	for _, file := range report.Files {
		totalBytes += file.Bytes
		totalTokens += file.EstimatedTokens
		byLoad[file.Load] += file.Bytes
		t.Logf("%-58s %-9s %6d bytes ~%5d tokens budget=%d", file.Path, file.Load, file.Bytes, file.EstimatedTokens, file.BudgetBytes)
	}
	t.Logf("total: %d files, %d bytes, ~%d tokens; by load: %v", len(report.Files), totalBytes, totalTokens, byLoad)
	t.Logf("checked: %d route refs, %d repository paths, %d env refs, %d JSON examples (%d skipped as templates); digest=%s",
		report.Counts.RouteRefs, report.Counts.FilePathRefs, report.Counts.EnvRefs, report.Counts.JSONExamples, report.Counts.JSONSkipped, report.Digest())
	if totalBytes == 0 || totalTokens == 0 {
		t.Fatal("measurement is empty")
	}
	if report.Counts.RouteRefs == 0 || report.Counts.FilePathRefs == 0 || report.Counts.EnvRefs == 0 {
		t.Fatalf("expected every mechanical reference class to be exercised: %+v", report.Counts)
	}
}

func TestDiscoverFindsEveryAgentRuleSurface(t *testing.T) {
	root := t.TempDir()
	write := func(rel, body string) {
		t.Helper()
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	files := []string{
		"AGENTS.md",
		"docs/page.md",
		"internal/skills/assets/role/SKILL.md",
		"internal/skills/assets/role/reference.md",
		".cursor/rules/main.mdc",
		".cursor/rules/sub/guide.md",
		".cursorrules",
		"CLAUDE.md",
		"GEMINI.md",
		".claude/CLAUDE.md",
		".github/copilot-instructions.md",
	}
	for _, rel := range files {
		write(rel, "agent facing text\n")
	}
	// These are deliberately not agent-facing corpus members.
	write("docs/notes.txt", "not markdown\n")
	write("README.md", "human entry point\n")
	write("node_modules/package/AGENTS.md", "ignored build dependency\n")
	got, err := Discover(root)
	if err != nil {
		t.Fatal(err)
	}
	gotSet := map[string]bool{}
	for _, path := range got {
		gotSet[path] = true
	}
	for _, rel := range files {
		if !gotSet[rel] {
			t.Errorf("Discover missed %s", rel)
		}
	}
	for _, rel := range []string{"docs/notes.txt", "README.md", "node_modules/package/AGENTS.md"} {
		if gotSet[rel] {
			t.Errorf("Discover included non-corpus file %s", rel)
		}
	}
}

func TestBudgetFinding(t *testing.T) {
	if got := budgetFinding("x.md", 101, 100); got == nil || got.Rule != "context/budget" {
		t.Fatalf("over-budget file was not reported: %+v", got)
	}
	if got := budgetFinding("x.md", 100, 100); got != nil {
		t.Fatalf("exactly-at-budget file was rejected: %+v", got)
	}
}

// Regression: a slash-separated list of repository directories is not a route.
// The checker strips backticks before matching `/api/`, so
// `internal/store`/`internal/api`/`internal/skills` collapsed into
// `internal/store/internal/api/internal/skills` and the inner `/api/` invented
// a route `/api/internal/skills` (false positive). A `/api/` that continues a
// longer path token (preceded by a letter, digit, `_`, `.` or `-`) must not
// start a route match, while real route references still must.
func TestRouteRefsIgnorePathPrefixedAPI(t *testing.T) {
	routes := &routeIndex{
		methods: map[string]map[string]bool{
			"/api/facts":   {"GET": true},
			"/api/intents": {"POST": true},
		},
		anyPath: map[string]bool{},
	}
	cases := []struct {
		name        string
		body        string
		wantRef     bool // the text contains a route reference
		wantFinding bool // that reference is broken (must produce text/route)
	}{
		{"slash list internal/api", "`internal/store`/`internal/api`/`internal/skills`", false, false},
		{"single internal/api", "handlers live in `internal/api`", false, false},
		{"docs/api path", "see `docs/api/facts` for the directory layout", false, false},
		{"letter prefix", "x/api/__nope__", false, false},
		{"digit prefix", "v1/api/__nope__", false, false},
		{"underscore prefix", "a_/api/__nope__", false, false},
		{"dot prefix", "a./api/__nope__", false, false},
		{"dash prefix", "a-/api/__nope__", false, false},
		{"unknown route after backticked path", "`internal/api/__nope__`", false, false},
		{"real route after verb", "GET /api/facts", true, false},
		{"real route in code span", "`GET /api/facts`", true, false},
		{"real route inline", "read `/api/facts` for state", true, false},
		{"real route after parenthesis", "(/api/facts)", true, false},
		{"real route at line start", "/api/facts\n", true, false},
		{"broken route inline", "read `/api/__nope__` for state", true, true},
		{"real variable route", "`$API/facts`", true, false},
	}
	for _, tc := range cases {
		var report Report
		refs := checkRouteRefs("doc.md", tc.body, routes, &report)
		routeFindings := 0
		for _, finding := range report.Findings {
			if finding.Rule == "text/route" {
				routeFindings++
			}
		}
		if tc.wantRef && refs == 0 {
			t.Errorf("%s: route reference was not checked for %q", tc.name, tc.body)
		}
		if !tc.wantRef && refs != 0 {
			t.Errorf("%s: path was misdetected as a route for %q (refs=%d, findings=%+v)", tc.name, tc.body, refs, report.Findings)
		}
		if tc.wantFinding && routeFindings == 0 {
			t.Errorf("%s: broken route was not reported for %q", tc.name, tc.body)
		}
		if !tc.wantFinding && routeFindings != 0 {
			t.Errorf("%s: unexpected route finding for %q (findings=%+v)", tc.name, tc.body, report.Findings)
		}
	}
}

// Regression: agent prose writes `docs/01`, `docs/02`, `docs/06` for the
// numbered reference documents instead of repeating the full slug. The path
// checker used to stat `docs/01` literally and report a missing repository
// path. The shorthand now resolves only when it names exactly one
// docs/NN-*.md file, so a deleted target, a full broken filename and an
// ambiguous prefix (two docs/01-*.md files) are still findings.
func TestRepoPathsResolveDocsShorthand(t *testing.T) {
	root := t.TempDir()
	write := func(rel, body string) {
		t.Helper()
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("docs/01-architecture.md", "architecture\n")
	write("docs/02-key-mechanisms.md", "mechanisms\n")
	write("docs/06-reading-context.md", "reading\n")
	cases := []struct {
		name     string
		body     string
		wantPath bool
	}{
		{"docs/01 shorthand", "见 `docs/01` 第 3 节", false},
		{"docs/02 shorthand", "细节见 `docs/02`", false},
		{"docs/06 shorthand", "对照 `docs/06`", false},
		{"shorthand list", "`docs/01`、`docs/02`、`docs/06` 同步", false},
		{"full filename", "见 `docs/01-architecture.md`", false},
		{"deleted shorthand target", "见 `docs/99`", true},
		{"broken full filename", "见 `docs/01-missing.md`", true},
		{"broken non-shorthand path", "见 `docs/__adversarial_0__.md`", true},
	}
	for _, tc := range cases {
		var report Report
		checkRepoPaths(root, "doc.md", tc.body, &report)
		pathFindings := 0
		for _, finding := range report.Findings {
			if finding.Rule == "text/path" {
				pathFindings++
			}
		}
		if tc.wantPath && pathFindings == 0 {
			t.Errorf("%s: broken path was not detected for %q (findings=%+v)", tc.name, tc.body, report.Findings)
		}
		if !tc.wantPath && pathFindings != 0 {
			t.Errorf("%s: valid path was rejected for %q (findings=%+v)", tc.name, tc.body, report.Findings)
		}
	}

	// Two docs/01-*.md files make the shorthand ambiguous; the checker must
	// report it rather than silently picking one.
	write("docs/01-second.md", "another architecture\n")
	var report Report
	checkRepoPaths(root, "doc.md", "见 `docs/01`", &report)
	if len(report.Findings) != 1 || report.Findings[0].Rule != "text/path" ||
		!strings.Contains(report.Findings[0].Message, "ambiguous") {
		t.Fatalf("ambiguous docs shorthand was not reported: %+v", report.Findings)
	}
}

// The real reference documents must stay reachable through the shorthand the
// corpus uses. If a docs file is renumbered, update the corpus and this test
// together; a stale shorthand is a broken reference, not a naming preference.
func TestRepoPathsResolveRealDocsShorthand(t *testing.T) {
	root := repoRoot(t)
	for _, body := range []string{
		"`docs/01`", "`docs/02`", "`docs/04`", "`docs/05`",
		"`docs/06`", "`docs/07`", "`docs/08`", "`docs/09`",
	} {
		var report Report
		checkRepoPaths(root, "doc.md", body, &report)
		if len(report.Findings) != 0 {
			t.Errorf("real docs shorthand %q was rejected: %+v", body, report.Findings)
		}
	}
	var report Report
	checkRepoPaths(root, "doc.md", "`docs/99`", &report)
	if len(report.Findings) != 1 || report.Findings[0].Rule != "text/path" {
		t.Fatalf("nonexistent docs shorthand was not reported: %+v", report.Findings)
	}
}

// TestThousandAdversarialMutations is the 1,000-match campaign. Each case is a
// concrete way an agent-facing text can quietly stop matching the code. A
// missed mutation is a gap in the linter/contract, not a test-flake: it fails
// with the exact body so the checker can be taught the rule. The mix is
// deliberately repetitive and cheap; coverage comes from the variants, not from
// waiting for a model.
func TestThousandAdversarialMutations(t *testing.T) {
	root := repoRoot(t)
	routes, knownEnv, err := loadCodeIndex(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(routes.methods) == 0 {
		t.Fatal("route index is empty")
	}

	counts := map[string]int{}
	match := func(name string, report Report, rule, body string) {
		t.Helper()
		for _, finding := range report.Findings {
			if finding.Rule == rule {
				counts[name]++
				return
			}
		}
		t.Fatalf("%s mutation was not detected (wanted %s) for %q: %+v", name, rule, body, report.Findings)
	}

	// 400 route cases: 300 invalid destinations in every formatting shape we
	// can think of, then 100 valid destinations paired with a wrong verb.
	routeWrappers := []func(int) string{
		func(i int) string { return fmt.Sprintf("GET /api/__adversarial_%d__", i) },
		func(i int) string { return fmt.Sprintf("`GET` `/api/__adversarial_%d__`", i) },
		func(i int) string { return fmt.Sprintf("**GET** /api/__adversarial_%d__", i) },
		func(i int) string { return fmt.Sprintf("POST $SAKER_AGENT/__adversarial_%d__", i) },
		func(i int) string { return fmt.Sprintf("PATCH $BATTLE/__adversarial_%d__", i) },
		func(i int) string { return fmt.Sprintf("GET $SAKER_API/api/__adversarial_%d__", i) },
		func(i int) string { return fmt.Sprintf("| DELETE | `/api/__adversarial_%d__` |", i) },
		func(i int) string { return fmt.Sprintf("## GET\n/api/__adversarial_%d__", i) },
		func(i int) string { return fmt.Sprintf("Get /api/__adversarial_%d__", i) },
		func(i int) string { return fmt.Sprintf("`GET`\n`/api/__adversarial_%d__`", i) },
	}
	for i := 0; i < 300; i++ {
		body := routeWrappers[i%len(routeWrappers)](i)
		if i%4 == 0 {
			body += "\nvalid neighbour: GET /api/facts"
		}
		var report Report
		checkRouteRefs("mutant.md", body, routes, &report)
		match("route-destination", report, "text/route", body)
	}

	type methodRoute struct {
		method string
		path   string
	}
	var methodRoutes []methodRoute
	for path, methods := range routes.methods {
		for method := range methods {
			methodRoutes = append(methodRoutes, methodRoute{method: method, path: path})
		}
	}
	sort.Slice(methodRoutes, func(i, j int) bool {
		if methodRoutes[i].path != methodRoutes[j].path {
			return methodRoutes[i].path < methodRoutes[j].path
		}
		return methodRoutes[i].method < methodRoutes[j].method
	})
	wrongVerbs := []string{"GET", "POST", "PUT", "PATCH", "DELETE"}
	checkedWrong := 0
	for i := 0; checkedWrong < 100 && i < len(methodRoutes)*len(wrongVerbs); i++ {
		route := methodRoutes[i%len(methodRoutes)]
		allowed := routes.methods[route.path]
		wrong := ""
		for _, verb := range wrongVerbs {
			// A wildcard route such as GET /api/bundles/{name} also matches
			// /api/bundles/export, so a wrong verb is only a mutation when the
			// whole route table rejects it.
			if verb != route.method && !allowed[verb] && !routes.allows(verb, route.path) {
				wrong = verb
				break
			}
		}
		if wrong == "" {
			continue
		}
		body := fmt.Sprintf("`%s %s`", wrong, route.path)
		var report Report
		checkRouteRefs("mutant.md", body, routes, &report)
		match("route-method", report, "text/route", body)
		checkedWrong++
	}
	if checkedWrong != 100 {
		t.Fatalf("only %d wrong-verb mutations could be built", checkedWrong)
	}

	// 150 environment references that no source declares.
	for i := 0; i < 150; i++ {
		body := fmt.Sprintf("$SAKER_MUTANT_%d", i)
		if i%2 == 1 {
			body = fmt.Sprintf("${SAKER_MUTANT_%d}", i)
		}
		if i%3 == 0 {
			body = "```sh\n" + body + "\n```"
		}
		var report Report
		checkEnvRefs("mutant.md", body, knownEnv, &report)
		match("env", report, "text/env", body)
	}

	// 150 repository paths that do not exist.
	for i := 0; i < 150; i++ {
		path := fmt.Sprintf("docs/__adversarial_%d__.md", i)
		if i%3 == 1 {
			path = fmt.Sprintf("internal/agentcontext/__adversarial_%d__.go", i)
		} else if i%3 == 2 {
			path = fmt.Sprintf("cmd/saker/__adversarial_%d__/main.go", i)
		}
		body := fmt.Sprintf("see `%s` for the contract", path)
		var report Report
		checkRepoPaths(root, "mutant.md", body, &report)
		match("repository-path", report, "text/path", body)
	}

	// 150 malformed JSON examples in every fence spelling.
	jsonBodies := []func(int) string{
		func(i int) string { return fmt.Sprintf("```json\n{\"x\": }\n```") },
		func(i int) string { return fmt.Sprintf("```json\n{\"x\": %d,}\n```", i) },
		func(i int) string { return fmt.Sprintf("```json\n{'x': %d}\n```", i) },
		func(i int) string { return fmt.Sprintf("```json\n{\"x\": [%d,2,]\n```", i) },
		func(i int) string { return fmt.Sprintf("```JSON\n{\"x\": [%d,2,]}\n```", i) },
	}
	for i := 0; i < 150; i++ {
		body := jsonBodies[i%len(jsonBodies)](i)
		var report Report
		checkJSONExamples("mutant.md", body, &report)
		match("json-example", report, "text/json", body)
	}

	// 150 skill metadata drifts: wrong name, wrong visibility, missing
	// description. These are the three fields harness/skill selection relies on.
	commander := Text{Path: "internal/skills/assets/commander/SKILL.md", Load: Skill, Audience: "commander", BudgetBytes: 1, Internal: true}
	for i := 0; i < 150; i++ {
		var body string
		switch i % 3 {
		case 0:
			body = fmt.Sprintf("---\nname: wrong_%d\ndescription: x\ninternal: true\n---\nbody", i)
		case 1:
			body = fmt.Sprintf("---\nname: commander\ndescription: x\ninternal: false\n---\nbody %d", i)
		default:
			body = fmt.Sprintf("---\nname: commander\ndescription: '   '\ninternal: true\n---\nbody %d", i)
		}
		findings := checkSkillMetadata(root, commander, body)
		if len(findings) == 0 {
			t.Fatalf("skill metadata mutation %d was not detected: %q", i, body)
		}
		counts["skill-metadata"]++
	}

	total := 0
	for _, n := range counts {
		total += n
	}
	if total != 1000 {
		t.Fatalf("campaign ran %d matches, want 1000 (%v)", total, counts)
	}
	// Stable, human-readable evidence for the report.
	t.Logf("1000 adversarial mutations detected: %v", counts)
}

func TestSkillNameMustMatchDirectory(t *testing.T) {
	body := "---\nname: other\ndescription: x\ninternal: true\n---\n"
	findings := checkSkillMetadata("", Text{Path: "internal/skills/assets/commander/SKILL.md", Load: Skill, Internal: true}, body)
	if len(findings) == 0 || !strings.Contains(findings[0].Rule, "skill/name") {
		t.Fatalf("wrong skill name was accepted: %+v", findings)
	}
}
