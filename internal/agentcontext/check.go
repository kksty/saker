package agentcontext

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

// Finding is one violated machine-checkable contract in agent-facing text.
// File is relative to the repository root; Rule names the check class so a
// report can be aggregated without parsing the English message.
type Finding struct {
	File    string `json:"file"`
	Rule    string `json:"rule"`
	Message string `json:"message"`
}

func (f Finding) Error() string { return fmt.Sprintf("%s: %s: %s", f.File, f.Rule, f.Message) }

// FileCost is the measured price of one text. Bytes are exact; EstimatedTokens
// is the deterministic estimate used to compare texts, not a tokenizer claim.
type FileCost struct {
	Path            string    `json:"path"`
	Load            LoadClass `json:"load"`
	Audience        string    `json:"audience"`
	Bytes           int       `json:"bytes"`
	EstimatedTokens int       `json:"estimated_tokens"`
	BudgetBytes     int       `json:"budget_bytes"`
}

// Counts records how many references of each kind were actually checked.
type Counts struct {
	RouteRefs    int `json:"route_refs"`
	FilePathRefs int `json:"file_path_refs"`
	EnvRefs      int `json:"env_refs"`
	JSONExamples int `json:"json_examples"`
	JSONSkipped  int `json:"json_examples_skipped"`
}

// Report is the full inventory plus check findings. It is serializable so the
// CLI and an evaluation can retain the measured result.
type Report struct {
	Root     string     `json:"root"`
	Files    []FileCost `json:"files"`
	Counts   Counts     `json:"counts"`
	Findings []Finding  `json:"findings"`
}

// Check audits the corpus at root. It never modifies files.
func Check(root string) (*Report, error) {
	root = filepath.Clean(root)
	report := &Report{Root: root}
	seen := map[string]bool{}
	for _, text := range Corpus {
		if text.Path == "" || filepath.IsAbs(text.Path) || strings.Contains(filepath.ToSlash(text.Path), "../") {
			report.Findings = append(report.Findings, Finding{File: text.Path, Rule: "corpus/path", Message: "agent text path must be repository-relative and stay inside the repository"})
			continue
		}
		if seen[text.Path] {
			report.Findings = append(report.Findings, Finding{File: text.Path, Rule: "corpus/duplicate", Message: "path appears more than once in Corpus"})
			continue
		}
		seen[text.Path] = true
		if text.BudgetBytes <= 0 {
			report.Findings = append(report.Findings, Finding{File: text.Path, Rule: "corpus/budget", Message: "BudgetBytes must be positive"})
		}
		if strings.TrimSpace(text.Audience) == "" {
			report.Findings = append(report.Findings, Finding{File: text.Path, Rule: "corpus/audience", Message: "Audience must name who reads this text"})
		}
		switch text.Load {
		case Always, Skill, Reference:
		default:
			report.Findings = append(report.Findings, Finding{File: text.Path, Rule: "corpus/load", Message: fmt.Sprintf("unknown load class %q", text.Load)})
		}
	}

	discovered, err := Discover(root)
	if err != nil {
		return nil, err
	}
	for _, path := range discovered {
		if !seen[path] {
			report.Findings = append(report.Findings, Finding{File: path, Rule: "corpus/unclassified", Message: "agent-facing text is not classified in internal/agentcontext/corpus.go"})
		}
	}

	routes, envs, err := loadCodeIndex(root)
	if err != nil {
		return nil, err
	}

	textsByPath := map[string]Text{}
	for _, text := range Corpus {
		textsByPath[text.Path] = text
	}
	for _, text := range Corpus {
		path := filepath.Join(root, filepath.FromSlash(text.Path))
		data, err := os.ReadFile(path)
		if err != nil {
			report.Findings = append(report.Findings, Finding{File: text.Path, Rule: "corpus/missing", Message: err.Error()})
			continue
		}
		size := len(data)
		report.Files = append(report.Files, FileCost{
			Path: text.Path, Load: text.Load, Audience: text.Audience,
			Bytes: size, EstimatedTokens: EstimateTokens(string(data)), BudgetBytes: text.BudgetBytes,
		})
		if finding := budgetFinding(text.Path, size, text.BudgetBytes); finding != nil {
			report.Findings = append(report.Findings, *finding)
		}
		body := strings.ReplaceAll(string(data), "\r\n", "\n")
		if text.Load == Skill {
			report.Findings = append(report.Findings, checkSkillMetadata(root, text, body)...)
		}
		report.Counts.RouteRefs += checkRouteRefs(text.Path, body, routes, report)
		report.Counts.FilePathRefs += checkRepoPaths(root, text.Path, body, report)
		report.Counts.EnvRefs += checkEnvRefs(text.Path, body, envs, report)
		examples, skipped := checkJSONExamples(text.Path, body, report)
		report.Counts.JSONExamples += examples
		report.Counts.JSONSkipped += skipped
	}

	// A manifest entry that exists but was not discovered is a curation error:
	// it may be a deleted text or a file moved outside the scan roots.
	found := map[string]bool{}
	for _, rel := range discovered {
		found[rel] = true
	}
	for _, text := range Corpus {
		if !found[text.Path] && seen[text.Path] {
			if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(text.Path))); err == nil {
				report.Findings = append(report.Findings, Finding{File: text.Path, Rule: "corpus/undiscovered", Message: "text exists but is outside the discovery roots; update Discover or move the text"})
			}
		}
	}

	sort.SliceStable(report.Files, func(i, j int) bool { return report.Files[i].Path < report.Files[j].Path })
	sort.SliceStable(report.Findings, func(i, j int) bool {
		if report.Findings[i].File != report.Findings[j].File {
			return report.Findings[i].File < report.Findings[j].File
		}
		return report.Findings[i].Rule < report.Findings[j].Rule
	})
	return report, nil
}

func budgetFinding(file string, size, budget int) *Finding {
	if budget <= 0 || size <= budget {
		return nil
	}
	return &Finding{File: file, Rule: "context/budget", Message: fmt.Sprintf("%d bytes exceeds the %d-byte budget by %d", size, budget, size-budget)}
}

// Discover returns every file that the repository currently treats as
// agent-facing: AGENTS.md files, shipped SKILL.md files, docs Markdown, and
// cursor rules. The walk intentionally excludes build/runtime directories so
// generated copies and test runs never make the corpus look different.
func Discover(root string) ([]string, error) {
	set := map[string]bool{}
	add := func(rel string) { set[filepath.ToSlash(rel)] = true }

	skip := map[string]bool{".git": true, ".build": true, ".tmp": true, "node_modules": true, "data": true, "bin": true, ".dsh": true, ".cyber": true, ".zcode": true}
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != root && skip[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Name() == "AGENTS.md" {
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			add(rel)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	for _, dir := range []string{"docs", "internal/skills/assets"} {
		base := filepath.Join(root, filepath.FromSlash(dir))
		if _, err := os.Stat(base); err != nil {
			continue
		}
		err := filepath.WalkDir(base, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				return nil
			}
			name := d.Name()
			if dir == "docs" && strings.EqualFold(filepath.Ext(name), ".md") {
				rel, _ := filepath.Rel(root, path)
				add(rel)
			}
			// A skill may ship companion Markdown that the role reads on
			// demand; it is agent-facing too, so it needs a classification.
			if dir == "internal/skills/assets" && strings.EqualFold(filepath.Ext(name), ".md") {
				rel, _ := filepath.Rel(root, path)
				add(rel)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}

	candidates := []string{
		".cursorrules",
		".github/copilot-instructions.md",
		"CLAUDE.md",
		"GEMINI.md",
		".claude/CLAUDE.md",
	}
	for _, rel := range candidates {
		if info, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel))); err == nil && !info.IsDir() {
			add(rel)
		}
	}
	cursorRules := filepath.Join(root, ".cursor", "rules")
	if _, err := os.Stat(cursorRules); err == nil {
		err := filepath.WalkDir(cursorRules, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				return nil
			}
			ext := strings.ToLower(filepath.Ext(d.Name()))
			if ext == ".mdc" || ext == ".md" {
				rel, _ := filepath.Rel(root, path)
				add(rel)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}

	out := make([]string, 0, len(set))
	for path := range set {
		out = append(out, path)
	}
	sort.Strings(out)
	return out, nil
}

type routeIndex struct {
	methods  map[string]map[string]bool // path -> methods
	anyPath  map[string]bool
	prefixes []string
}

func (idx *routeIndex) allows(method, path string) bool {
	matchedPattern := false
	for pattern, methods := range idx.methods {
		if !matchRoute(pattern, path) {
			continue
		}
		matchedPattern = true
		if method == "" {
			return true
		}
		if methods[method] {
			return true
		}
	}
	// An instance route discovered from a switch has no method metadata. Use
	// it only when no method-aware route claimed this path: if a method-aware
	// route exists, a wrong verb is a real mismatch and must be reported.
	if !matchedPattern {
		if routeMatchesAny(idx.anyPath, path) {
			return true
		}
		for _, prefix := range idx.prefixes {
			if strings.HasPrefix(path, prefix) {
				return true
			}
		}
	}
	return false
}

func routeMatchesAny(set map[string]bool, path string) bool {
	for pattern := range set {
		if matchRoute(pattern, path) {
			return true
		}
	}
	return false
}

func matchRoute(pattern, path string) bool {
	if !strings.HasPrefix(pattern, "/") || !strings.HasPrefix(path, "/") {
		return false
	}
	p := strings.Split(strings.TrimPrefix(pattern, "/"), "/")
	q := strings.Split(strings.TrimPrefix(path, "/"), "/")
	if len(p) != len(q) {
		return false
	}
	for i := range p {
		if strings.HasPrefix(p[i], "{") && strings.HasSuffix(p[i], "}") {
			continue
		}
		if p[i] != q[i] {
			return false
		}
	}
	return true
}

var (
	methodRouteRE = regexp.MustCompile(`(?i)\b(GET|POST|PUT|PATCH|DELETE|HEAD|OPTIONS)\s+(/[^\s]+)`)
	envNameRE     = regexp.MustCompile(`\bSAKER_[A-Z0-9_]+\b`)
)

func loadCodeIndex(root string) (*routeIndex, map[string]bool, error) {
	idx := &routeIndex{methods: map[string]map[string]bool{}, anyPath: map[string]bool{}}
	envs := map[string]bool{}
	fset := token.NewFileSet()
	for _, top := range []string{"cmd", "internal"} {
		base := filepath.Join(root, top)
		if _, err := os.Stat(base); err != nil {
			continue
		}
		err := filepath.WalkDir(base, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if d.Name() == "node_modules" || d.Name() == "static" || d.Name() == "testdata" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(d.Name(), ".go") || strings.HasSuffix(d.Name(), "_test.go") {
				return nil
			}
			rel, _ := filepath.Rel(root, path)
			rel = filepath.ToSlash(rel)
			file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
			if err != nil {
				return fmt.Errorf("parse %s: %w", rel, err)
			}
			instanceRoutes := strings.HasPrefix(rel, "cmd/saker/") || strings.HasPrefix(rel, "internal/vulnlib/")
			ast.Inspect(file, func(n ast.Node) bool {
				// Only route registrations add method-aware routes. Strings in
				// prompts, error messages and docs often contain "GET /api/..."
				// examples; treating those as registrations would let a deleted
				// handler keep passing because its name survived in prose.
				if call, ok := n.(*ast.CallExpr); ok {
					if pattern := routeRegistrationPattern(call); pattern.path != "" {
						if idx.methods[pattern.path] == nil {
							idx.methods[pattern.path] = map[string]bool{}
						}
						idx.methods[pattern.path][pattern.method] = true
					}
					return true
				}
				lit, ok := n.(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					return true
				}
				s, err := strconv.Unquote(lit.Value)
				if err != nil {
					return true
				}
				for _, item := range envNameRE.FindAllString(s, -1) {
					envs[item] = true
				}
				if instanceRoutes && strings.HasPrefix(s, "/api/") && !strings.ContainsAny(s, " \t\n`\"'") && len(s) > len("/api/") {
					if strings.HasSuffix(s, "/") {
						idx.prefixes = append(idx.prefixes, s)
					} else {
						idx.anyPath[s] = true
					}
				}
				return true
			})
			return nil
		})
		if err != nil {
			return nil, nil, err
		}
	}
	return idx, envs, nil
}

type registeredRoute struct {
	method string
	path   string
}

func routeRegistrationPattern(call *ast.CallExpr) registeredRoute {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || (sel.Sel.Name != "HandleFunc" && sel.Sel.Name != "Handle") || len(call.Args) == 0 {
		return registeredRoute{}
	}
	lit, ok := call.Args[0].(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return registeredRoute{}
	}
	value, err := strconv.Unquote(lit.Value)
	if err != nil {
		return registeredRoute{}
	}
	match := methodRouteRE.FindStringSubmatch(value)
	if match == nil {
		return registeredRoute{}
	}
	path := match[2]
	if !strings.HasPrefix(path, "/api/") && !strings.HasPrefix(path, "/p/") && !strings.HasPrefix(path, "/agent/") {
		return registeredRoute{}
	}
	if strings.ContainsAny(path, "`\"'，。；,;)|") || strings.Contains(path, "…") {
		return registeredRoute{}
	}
	return registeredRoute{method: strings.ToUpper(match[1]), path: path}
}

var (
	methodPathRE    = regexp.MustCompile(`(?im)\b(GET|POST|PUT|PATCH|DELETE)\s+(\$[A-Z_]+)?(/[^\s` + "`" + `"'，。；：、）（【】《》」』！？,;)\]]+)`)
	varPathRE       = regexp.MustCompile(`(\$(?:API|BATTLE|SAKER_AGENT|SAKER_BATTLE|SAKER_API))(/[^\s` + "`" + `"'，。；：、）（【】《》」』！？,;)\]]+)`)
	codeSpanRE      = regexp.MustCompile("`([^`\\n]+)`")
	inlineAPIPathRE = regexp.MustCompile(`(/api/[A-Za-z0-9_./{}<>$:%@-]+)`)
	repoPathRE      = regexp.MustCompile(`^(?:docs|internal|cmd|web|scripts|eval)/[A-Za-z0-9._/-]+$`)
)

// nonRouteExamples are target paths, not Saker control-plane routes. They are
// deliberately explicit: if another target example appears in agent text, the
// checker asks for a decision instead of silently accepting the text.
var nonRouteExamples = map[string]string{
	"/api/admin":    "target path in an authorization example",
	"/api/x":        "synthetic target path in a write-format example",
	"/api/manifest": "upstream harness Connect diagnostic, not a Saker control-plane route",
}

// nonRepoPaths are paths that clearly name files or symbols in the separate
// harness checkout, not files in this repository. The survey document uses
// upstream paths; checking them against this checkout would be a false alarm.
// New upstream examples have to be classified, same as new target paths.
var nonRepoPaths = map[string]string{
	"internal/node.Router": "upstream Go symbol, not a file path",
}

var nonRepoPathPrefixes = []string{
	"cmd/cyber-scan",
	"cmd/harness",
	"cmd/gen",
	"docs/user/",
}

func checkRouteRefs(file, body string, routes *routeIndex, report *Report) int {
	seen := map[string]bool{}
	count := 0
	add := func(method, variable, raw string) {
		method = strings.ToUpper(method)
		path := resolveAPIPath(variable, raw)
		path = cleanDocPath(path)
		if path == "" || skipDocPath(path) {
			return
		}
		if _, ok := nonRouteExamples[path]; ok {
			return
		}
		key := method + " " + path
		if seen[key] {
			return
		}
		seen[key] = true
		count++
		if !routes.allows(method, path) {
			label := path
			if method != "" {
				label = method + " " + path
			}
			report.Findings = append(report.Findings, Finding{File: file, Rule: "text/route", Message: fmt.Sprintf("%s does not resolve to a registered Saker route", label)})
		}
	}
	// Backticks and emphasis are typography, not part of a route. Strip only
	// those markers so a reference split as `GET` `/api/x` is still checked as a
	// method plus a path; leave asterisks in paths alone because wildcard
	// examples are intentionally not routes.
	scan := strings.ReplaceAll(body, "`", "")
	scan = strings.ReplaceAll(scan, "**", "")
	for _, match := range methodPathRE.FindAllStringSubmatch(scan, -1) {
		add(match[1], match[2], match[3])
	}
	for _, match := range varPathRE.FindAllStringSubmatch(scan, -1) {
		add("", match[1], match[2])
	}
	// Absolute /api/ references are checked wherever they appear, not only in
	// code spans or after a verb. Target-system examples are the explicit
	// allow-list above; a new one must be classified.
	for _, match := range inlineAPIPathRE.FindAllStringSubmatchIndex(scan, -1) {
		start, end := match[2], match[3]
		// A slash list such as `internal/store`/`internal/api`/`internal/skills`
		// is a set of repository directories, not a route: after backticks are
		// stripped it reads `.../internal/api/internal/skills`, and matching the
		// inner `/api/` would invent a route from a path segment. An inline
		// reference only names a route when `/api/` starts the token; a path
		// character immediately before it means it is part of a longer path.
		if start > 0 && isPathChar(scan[start-1]) {
			continue
		}
		add("", "", scan[start:end])
	}
	return count
}

// isPathChar reports whether b can continue a repository path token. The
// characters are the ones that appear in the paths this checker audits
// (letters, digits, and the `_`, `.` and `-` filename separators). Real route
// references in the corpus start after whitespace, backticks, parentheses,
// quotes, `|` or a `<placeholder>`, none of which are path characters.
func isPathChar(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') ||
		(b >= '0' && b <= '9') || b == '_' || b == '.' || b == '-'
}

func resolveAPIPath(variable, raw string) string {
	// The browser and participant mounts both expose the project API under a
	// prefix. A full URL written as /agent/<project>/api/facts and
	// /p/<project>/api/facts means the same handler as /api/facts.
	for _, marker := range []string{"/agent/", "/p/"} {
		if strings.HasPrefix(raw, marker) {
			if index := strings.Index(raw, "/api/"); index >= 0 {
				return raw[index:]
			}
		}
	}
	switch variable {
	case "$API", "$SAKER_AGENT", "$BATTLE", "$SAKER_BATTLE":
		if raw == "/api" || strings.HasPrefix(raw, "/api/") {
			return raw
		}
		return "/api" + raw
	case "$SAKER_API":
		return raw
	default:
		return raw
	}
}

func cleanDocPath(path string) string {
	if i := strings.IndexByte(path, '?'); i >= 0 {
		path = path[:i]
	}
	path = strings.TrimRight(path, ".,;:!?，。；：、）（【】《》」』")
	if i := strings.IndexByte(path, '#'); i >= 0 {
		path = path[:i]
	}
	return path
}

func skipDocPath(path string) bool {
	if path == "" || path == "/api" {
		return true
	}
	if strings.Contains(path, "|") || strings.Contains(path, `\|`) || strings.Contains(path, "…") || strings.Contains(path, "...") {
		return true
	}
	if strings.ContainsAny(path, "<>") {
		// A complete placeholder such as <id> is fine; an unclosed or
		// whitespace-truncated one is a broken inline reference, not a route.
		if !balancedAngle(path) {
			return true
		}
	}
	lower := strings.ToLower(path)
	for _, ext := range []string{".go", ".md", ".json", ".ts", ".tsx", ".js", ".sh"} {
		if strings.HasSuffix(lower, ext) {
			return true
		}
	}
	if strings.ContainsAny(path, " \t\n`\"'") {
		return true
	}
	return false
}

func balancedAngle(s string) bool {
	open := strings.Count(s, "<")
	close := strings.Count(s, ">")
	return open == close
}

func checkRepoPaths(root, file, body string, report *Report) int {
	seen := map[string]bool{}
	count := 0
	for _, span := range codeSpanRE.FindAllStringSubmatch(body, -1) {
		candidate := strings.TrimSpace(span[1])
		candidate = strings.TrimRight(candidate, ".,;:!?，。；：、")
		if !repoPathRE.MatchString(candidate) || strings.ContainsAny(candidate, "<>{}*$") {
			continue
		}
		if _, ok := nonRepoPaths[candidate]; ok {
			continue
		}
		external := false
		for _, prefix := range nonRepoPathPrefixes {
			if strings.HasPrefix(candidate, prefix) {
				external = true
				break
			}
		}
		if external {
			continue
		}
		if seen[candidate] {
			continue
		}
		seen[candidate] = true
		count++
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(candidate))); err != nil {
			if matches, shorthand := resolveDocsShorthand(root, candidate); shorthand {
				switch len(matches) {
				case 1:
					continue
				case 0:
					report.Findings = append(report.Findings, Finding{File: file, Rule: "text/path", Message: fmt.Sprintf("inline path %s does not exist in the repository (no docs/%s-*.md shorthand target)", candidate, candidate[len("docs/"):])})
				default:
					names := make([]string, 0, len(matches))
					for _, match := range matches {
						names = append(names, filepath.Base(match))
					}
					report.Findings = append(report.Findings, Finding{File: file, Rule: "text/path", Message: fmt.Sprintf("inline path %s is ambiguous: matches %s; spell the full filename", candidate, strings.Join(names, ", "))})
				}
				continue
			}
			report.Findings = append(report.Findings, Finding{File: file, Rule: "text/path", Message: fmt.Sprintf("inline path %s does not exist in the repository", candidate)})
		}
	}
	return count
}

// docsShorthandRE matches the numbered reference-document shorthand agents use
// in prose: `docs/01`, `docs/02`, `docs/06`. The canonical filename carries a
// slug (`docs/01-architecture.md`); the shorthand is accepted only when it
// resolves to exactly one docs/NN-*.md file, so a deleted or ambiguous target
// is still reported instead of being guessed.
var docsShorthandRE = regexp.MustCompile(`^docs/([0-9]{2})$`)

// resolveDocsShorthand reports whether candidate is docs/NN shorthand and, if
// so, the docs/NN-*.md files it matches. shorthand is false for every other
// candidate, including full paths that happen to start with docs/NN; those
// keep the ordinary existence check.
func resolveDocsShorthand(root, candidate string) (matches []string, shorthand bool) {
	m := docsShorthandRE.FindStringSubmatch(candidate)
	if m == nil {
		return nil, false
	}
	found, err := filepath.Glob(filepath.Join(root, "docs", m[1]+"-*.md"))
	if err != nil {
		return nil, true
	}
	sort.Strings(found)
	return found, true
}

var envRefRE = regexp.MustCompile(`\$\{?(SAKER_[A-Z0-9_]+)\}?`)

func checkEnvRefs(file, body string, known map[string]bool, report *Report) int {
	seen := map[string]bool{}
	count := 0
	for _, match := range envRefRE.FindAllStringSubmatch(body, -1) {
		name := match[1]
		if seen[name] {
			continue
		}
		seen[name] = true
		count++
		if !known[name] {
			report.Findings = append(report.Findings, Finding{File: file, Rule: "text/env", Message: fmt.Sprintf("$%s is referenced but no Go source in cmd/ or internal/ declares it", name)})
		}
	}
	return count
}

func checkSkillMetadata(root string, text Text, body string) []Finding {
	var findings []Finding
	body = strings.TrimPrefix(body, "\uFEFF")
	if !strings.HasPrefix(body, "---\n") {
		return []Finding{{File: text.Path, Rule: "skill/frontmatter", Message: "SKILL.md must start with YAML frontmatter"}}
	}
	end := strings.Index(body[4:], "\n---")
	if end < 0 {
		return []Finding{{File: text.Path, Rule: "skill/frontmatter", Message: "SKILL.md frontmatter is not closed"}}
	}
	raw := body[4 : 4+end]
	var fm struct {
		Name        string `yaml:"name"`
		Description string `yaml:"description"`
		Internal    bool   `yaml:"internal"`
	}
	if err := yaml.Unmarshal([]byte(raw), &fm); err != nil {
		return []Finding{{File: text.Path, Rule: "skill/frontmatter", Message: fmt.Sprintf("invalid YAML frontmatter: %v", err)}}
	}
	wantName := filepath.Base(filepath.Dir(text.Path))
	if fm.Name != wantName {
		findings = append(findings, Finding{File: text.Path, Rule: "skill/name", Message: fmt.Sprintf("frontmatter name %q must equal directory name %q", fm.Name, wantName)})
	}
	if strings.TrimSpace(fm.Description) == "" {
		findings = append(findings, Finding{File: text.Path, Rule: "skill/description", Message: "frontmatter description is required; the harness shows it in skill discovery"})
	}
	if fm.Internal != text.Internal {
		findings = append(findings, Finding{File: text.Path, Rule: "skill/internal", Message: fmt.Sprintf("frontmatter internal=%t disagrees with the curated visibility internal=%t", fm.Internal, text.Internal)})
	}
	return findings
}

func checkJSONExamples(file, body string, report *Report) (valid, skipped int) {
	for _, block := range fencedJSONBlocks(body) {
		if strings.Contains(block, "…") || strings.Contains(block, "...") || strings.Contains(block, "//") || strings.Contains(block, "<") {
			skipped++
			continue
		}
		var v any
		if err := json.Unmarshal([]byte(block), &v); err != nil {
			report.Findings = append(report.Findings, Finding{File: file, Rule: "text/json", Message: fmt.Sprintf("json code fence does not parse: %v", err)})
			continue
		}
		valid++
	}
	return valid, skipped
}

func fencedJSONBlocks(body string) []string {
	var blocks []string
	lines := strings.Split(body, "\n")
	in := false
	var buf []string
	for _, line := range lines {
		trim := strings.TrimSpace(line)
		if !in {
			if strings.HasPrefix(trim, "```") {
				info := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(trim, "```")))
				if info == "json" || strings.HasPrefix(info, "json ") || strings.HasPrefix(info, "json{") {
					in = true
					buf = nil
				}
			}
			continue
		}
		if strings.HasPrefix(trim, "```") {
			blocks = append(blocks, strings.Join(buf, "\n"))
			in = false
			buf = nil
			continue
		}
		buf = append(buf, line)
	}
	return blocks
}

// EstimateTokens returns a deterministic, conservative textual estimate:
// each CJK/fullwidth rune costs one token and every four other runes cost one.
// It is not a tokenizer. The exact byte counts are reported alongside it, and
// the same formula is used before and after any rewrite so comparisons stay
// meaningful.
func EstimateTokens(text string) int {
	tokens, ascii := 0, 0
	for _, r := range text {
		if isWide(r) {
			tokens += (ascii + 3) / 4
			ascii = 0
			tokens++
		} else {
			ascii++
		}
	}
	tokens += (ascii + 3) / 4
	return tokens
}

func isWide(r rune) bool {
	return (r >= 0x1100 && r <= 0x11FF) ||
		(r >= 0x2E80 && r <= 0xA4CF) ||
		(r >= 0xAC00 && r <= 0xD7AF) ||
		(r >= 0xF900 && r <= 0xFAFF) ||
		(r >= 0xFE30 && r <= 0xFE4F) ||
		(r >= 0xFF00 && r <= 0xFFEF) ||
		(r >= 0x20000 && r <= 0x2FA1F)
}

// Digest returns a stable fingerprint of the audited set. It is useful in an
// experiment log to tie a measurement to the exact text it measured.
func (r *Report) Digest() string {
	h := sha256.New()
	for _, file := range r.Files {
		fmt.Fprintf(h, "%s\x00%d\x00%s\n", file.Path, file.Bytes, file.Load)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// RelativeRunes keeps the estimate honest for callers that want a per-file
// readout without importing utf8 logic into the CLI.
func RelativeRunes(text string) int { return utf8.RuneCountInString(text) }
