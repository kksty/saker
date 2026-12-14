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
