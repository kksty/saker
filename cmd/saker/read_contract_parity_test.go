package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// The read contract crosses two repositories. The harness (`cyber-harness`,
// `exts/sakerread`) owns the model-facing tool names, argument schemas, flag
// mapping and descriptions; this repository owns the read CLI (flags, record
// format, four-line trailer) and the Skills/prompts/eval code that point the
// model at those tools. This test reads the harness snapshot
// `exts/sakerread/testdata/read-contract.json` (default full mode) and checks
// this side against it:
//
//   - the registered read verbs' CLI flags (parsed from cmd/saker/cli.go) match the
//     harness schema properties and the flags the harness emits; the shared
//     connection flags --base/--token/--project are the only ignored ones;
//   - the CLI trailer written by cliWriter.finish has exactly the snapshot's
//     fields, in order, and truncation empties next_cursor while keeping
//     has_more;
//   - the commander/collaborate Skills, task book prompt and eval code name
//     only registered native tools, and the discovery surfaces name all of them;
//   - the Skills' "board/wake/readiness 不分页" claim matches the schema's
//     limit/cursor arguments, and their duplicated trailer/fallback protocol
//     still matches the CLI trailer and real CLI verbs.
//
// Saker is normally a sibling checkout (`../cyber-harness`); in a worktree
// under .tmp the sibling is found by walking up to the parent directory that
// holds `cyber-harness`. SAKER_HARNESS_DIR overrides the lookup. When no
// harness checkout is found the test skips with the reason; the harness half of
// the guard lives in `exts/sakerread/contract_parity_test.go`.
const (
	readContractSnapshotRel   = "exts/sakerread/testdata/read-contract.json"
	readContractHarnessDirEnv = "SAKER_HARNESS_DIR"
	readContractSchemaTag     = "saker-read-contract/1"

	// readContractSakerBinToken is not a model tool name: p4_real_eval_test.go
	// lowercases bash commands and looks for "saker_bin" as a heuristic for the
	// "$SAKER_BIN" CLI fallback. The eval scan tolerates it explicitly so a
	// real tool-name typo is still caught.
	readContractSakerBinToken = "saker_bin"
	// readContractEvalToolsFieldToken is not a model tool name either: the P5
	// evaluator records the exposed tool list under the metric field
	// `saker_tools`. It is a field name, not a call.
	readContractEvalToolsFieldToken = "saker_tools"
	// readContractLayeredHelpTool is the layered A/B arm's help tool. It is not
	// part of the full-mode snapshot (default Skills/prompts must not advertise
	// it), but eval fixtures for the layered arm may name it.
	readContractLayeredHelpTool = "saker_help"
)

// readContractNonNativeCLIVerbs are CLI verbs deliberately not exposed as
// model tools: `reviews` is the operator's review surface and `declare` is a
// write verb. Every other CLI verb must correspond to a snapshot read tool.
var readContractNonNativeCLIVerbs = []string{"reviews", "declare"}

type readContractPagination struct {
	ServerPaged   bool     `json:"server_paged"`
	LimitArg      bool     `json:"limit_arg"`
	CursorArg     bool     `json:"cursor_arg"`
	DetailWindows []string `json:"detail_windows"`
}

type readContractTool struct {
	Name              string                 `json:"name"`
	Verb              string                 `json:"verb"`
	DescriptionBytes  int                    `json:"description_bytes"`
	DescriptionSHA256 string                 `json:"description_sha256"`
	Description       string                 `json:"description"`
	Pagination        readContractPagination `json:"pagination"`
	Required          []string               `json:"required"`
	Properties        []string               `json:"properties"`
	Flags             []string               `json:"flags"`
	Schema            json.RawMessage        `json:"schema"`
}

type readContractSnapshot struct {
	Schema  string `json:"schema"`
	Mode    string `json:"mode"`
	Source  string `json:"source"`
	Trailer struct {
		Fields []string `json:"fields"`
	} `json:"trailer"`
	Tools []readContractTool `json:"tools"`
}

// readContractRepoRoot returns the Saker repository root from the package
// directory go test runs in (cmd/saker) and verifies it is the expected module
// so a moved test fails loudly instead of reading the wrong tree.
func readContractRepoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}
	mod, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil || !strings.Contains(string(mod), "module github.com/kksty/saker") {
		t.Fatalf("repo root %s is not the Saker module: %v", root, err)
	}
	return root
}

// readContractHarnessDir locates the harness checkout: SAKER_HARNESS_DIR when
// set, otherwise a `cyber-harness` directory under the working directory or one
// of its ancestors (the sibling of the Saker checkout). An explicit override
// that does not contain the snapshot is a failure; an absent harness checkout
// on the default lookup is a skip, because this guard is optional in checkouts
// that do not carry the harness.
func readContractHarnessDir(t *testing.T) string {
	t.Helper()
	if configured := strings.TrimSpace(os.Getenv(readContractHarnessDirEnv)); configured != "" {
		dir, err := filepath.Abs(configured)
		if err != nil {
			t.Fatalf("%s=%q: %v", readContractHarnessDirEnv, configured, err)
		}
		if _, err := os.Stat(filepath.Join(dir, readContractSnapshotRel)); err != nil {
			t.Fatalf("%s=%q does not contain the harness snapshot %s: %v", readContractHarnessDirEnv, configured, readContractSnapshotRel, err)
		}
		return dir
	}
	cwd, err := os.Getwd()
	if err != nil {
		t.Skipf("cannot determine the working directory to locate the harness checkout: %v", err)
	}
	for dir := cwd; ; {
		candidate := filepath.Join(dir, "cyber-harness")
		if _, err := os.Stat(filepath.Join(candidate, readContractSnapshotRel)); err == nil {
			return candidate
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	t.Skipf("harness checkout not found: no cyber-harness containing %s under %s or its ancestors; set %s=<harness repo root> to run this cross-repo parity guard",
		readContractSnapshotRel, cwd, readContractHarnessDirEnv)
	return ""
}

func readContractLoadSnapshot(t *testing.T) readContractSnapshot {
	t.Helper()
	path := filepath.Join(readContractHarnessDir(t), readContractSnapshotRel)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read harness snapshot %s: %v", path, err)
	}
	var snapshot readContractSnapshot
	if err := json.Unmarshal(raw, &snapshot); err != nil {
		t.Fatalf("decode harness snapshot %s: %v", path, err)
	}
	if snapshot.Schema != readContractSchemaTag {
		t.Fatalf("harness snapshot schema = %q, want %q", snapshot.Schema, readContractSchemaTag)
	}
	if snapshot.Mode != "full" {
		t.Fatalf("harness snapshot mode = %q, want full (the default baseline; layered is an A/B arm)", snapshot.Mode)
	}
	if len(snapshot.Tools) == 0 {
		t.Fatalf("harness snapshot %s lists no tools", path)
	}
	// The snapshot is the cross-repo source of truth; reject a hand-edited or
	// stale description before comparing the Saker side against it.
	for _, tool := range snapshot.Tools {
		sum := sha256.Sum256([]byte(tool.Description))
		if got := hex.EncodeToString(sum[:]); got != tool.DescriptionSHA256 || len(tool.Description) != tool.DescriptionBytes {
			t.Fatalf("harness snapshot %s description for %s: recorded %d B/%s, actual %d B/%s; regenerate the snapshot in harness (UPDATE_READ_CONTRACT=1) instead of editing it",
				path, tool.Name, tool.DescriptionBytes, tool.DescriptionSHA256, len(tool.Description), got)
		}
	}
	return snapshot
}

func readContractSnapshotTool(t *testing.T, snapshot readContractSnapshot, verb string) readContractTool {
	t.Helper()
	for _, tool := range snapshot.Tools {
		if tool.Verb == verb {
			return tool
		}
	}
	t.Fatalf("harness snapshot has no tool for verb %q", verb)
	return readContractTool{}
}

func readContractSnapshotToolNames(snapshot readContractSnapshot) []string {
	names := make([]string, 0, len(snapshot.Tools))
	for _, tool := range snapshot.Tools {
		names = append(names, tool.Name)
	}
	return names
}

func readContractSortedStrings(values []string) []string {
	out := slices.Clone(values)
	sort.Strings(out)
	return out
}

func readContractSameStringSet(a, b []string) bool {
	return slices.Equal(readContractSortedStrings(a), readContractSortedStrings(b))
}

func readContractRepoFile(t *testing.T, repoRoot, rel string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(repoRoot, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return string(raw)
}

// ---- CLI flags from cli.go AST ----

var readContractFlagRegisterMethods = map[string]bool{
	"String": true, "Int": true, "Int64": true, "Uint": true, "Uint64": true,
	"Bool": true, "Float64": true, "Duration": true, "Var": true,
	"StringVar": true, "IntVar": true, "Int64Var": true, "UintVar": true, "Uint64Var": true,
	"BoolVar": true, "Float64Var": true, "DurationVar": true,
}

func readContractFindFunc(t *testing.T, file *ast.File, name string) *ast.FuncDecl {
	t.Helper()
	for _, decl := range file.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Name.Name == name {
			return fn
		}
	}
	t.Fatalf("cli.go has no func %s; the flag parity guard parses the verb handlers directly and needs updating", name)
	return nil
}

// readContractFlagNames extracts the flag names a function registers on its
// `fs` FlagSet. Both `fs.String("name", ...)` and `fs.StringVar(&v, "name", ...)`
// shapes are recognised (the Var family takes the name as the second argument).
// Flags registered in a helper the handler calls are not followed: if the CLI
// moves flag registration out of the verb handler, the extracted set goes empty
// and the parity test fails, which is the intended signal to extend this parser.
func readContractFlagNames(fn *ast.FuncDecl) []string {
	var names []string
	ast.Inspect(fn.Body, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		selector, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		ident, ok := selector.X.(*ast.Ident)
		if !ok || ident.Name != "fs" || !readContractFlagRegisterMethods[selector.Sel.Name] {
			return true
		}
		nameIndex := 0
		if strings.HasSuffix(selector.Sel.Name, "Var") {
			nameIndex = 1
		}
		if len(call.Args) <= nameIndex {
			return true
		}
		literal, ok := call.Args[nameIndex].(*ast.BasicLit)
		if !ok || literal.Kind != token.STRING {
			return true
		}
		name, err := strconv.Unquote(literal.Value)
		if err == nil {
			names = append(names, name)
		}
		return true
	})
	return names
}

// readContractDispatchHandlers parses the runCLIWithIO switch so the verb ->
// handler mapping comes from the CLI's own dispatch instead of a hardcoded
// table that could drift from it.
func readContractDispatchHandlers(t *testing.T, file *ast.File) map[string]string {
	t.Helper()
	dispatch := readContractFindFunc(t, file, "runCLIWithIO")
	handlers := map[string]string{}
	ast.Inspect(dispatch.Body, func(node ast.Node) bool {
		sw, ok := node.(*ast.SwitchStmt)
		if !ok {
			return true
		}
		for _, stmt := range sw.Body.List {
			clause, ok := stmt.(*ast.CaseClause)
			if !ok {
				continue
			}
			for _, expr := range clause.List {
				literal, ok := expr.(*ast.BasicLit)
				if !ok || literal.Kind != token.STRING {
					continue
				}
				verb, err := strconv.Unquote(literal.Value)
				if err != nil {
					continue
				}
				for _, bodyStmt := range clause.Body {
					ret, ok := bodyStmt.(*ast.ReturnStmt)
					if !ok || len(ret.Results) != 1 {
						continue
					}
					call, ok := ret.Results[0].(*ast.CallExpr)
					if !ok {
						continue
					}
					if ident, ok := call.Fun.(*ast.Ident); ok {
						handlers[verb] = ident.Name
					}
				}
			}
		}
		return true
	})
	return handlers
}

type readContractCLIContract struct {
	handlers      map[string]string
	definedInFile map[string]bool
	handlerFlag   map[string][]string
	commonFlags   []string
}

func readContractParseCLI(t *testing.T) readContractCLIContract {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), "cli.go", nil, parser.ParseComments)
	if err != nil {
		t.Fatalf("parse cmd/saker/cli.go: %v", err)
	}
	handlers := readContractDispatchHandlers(t, file)
	// declare lives in cli_declare.go, not cli.go; only handlers defined in the
	// parsed file can have their flags read here.
	funcs := map[string]*ast.FuncDecl{}
	for _, decl := range file.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok {
			funcs[fn.Name.Name] = fn
		}
	}
	defined := map[string]bool{}
	flagsByHandler := map[string][]string{}
	for _, handler := range handlers {
		fn, ok := funcs[handler]
		if !ok {
			continue
		}
		defined[handler] = true
		for _, name := range readContractFlagNames(fn) {
			flagsByHandler[handler] = append(flagsByHandler[handler], name)
		}
	}
	common := readContractFlagNames(readContractFindFunc(t, file, "newCLIFlags"))
	return readContractCLIContract{handlers: handlers, definedInFile: defined, handlerFlag: flagsByHandler, commonFlags: common}
}

func readContractStripFlagDashes(flags []string) []string {
	out := make([]string, 0, len(flags))
	for _, flag := range flags {
		out = append(out, strings.TrimPrefix(flag, "--"))
	}
	return out
}

func readContractFlagFromProperty(property string) string {
	// The harness maps its snake_case argument names to the CLI's kebab-case
	// flags; this is the only naming rule the cross-repo check assumes.
	return strings.ReplaceAll(property, "_", "-")
}

// TestReadContractCLIFlagsMatchSnapshotSchema checks the registered read verbs' CLI
// flag definitions against the harness snapshot: every schema property reaches
// the CLI under the matching flag, every harness-emitted flag is declared by
// the CLI, and no CLI read flag is left unreachable from the model tool. The
// connection flags --base/--token/--project are shared by every verb and are
// deliberately not model arguments.
func TestReadContractCLIFlagsMatchSnapshotSchema(t *testing.T) {
	snapshot := readContractLoadSnapshot(t)
	cli := readContractParseCLI(t)

	if got, want := readContractSortedStrings(cli.commonFlags), []string{"base", "project", "token"}; !slices.Equal(got, want) {
		t.Fatalf("newCLIFlags registers common flags %v, want %v; update the ignored connection-flag set in this parity guard if that was intentional", got, want)
	}

	nativeVerbs := map[string]string{}
	for _, tool := range snapshot.Tools {
		if previous, dup := nativeVerbs[tool.Verb]; dup {
			t.Fatalf("snapshot verbs are not unique: %q and %q both use %q", previous, tool.Name, tool.Verb)
		}
		nativeVerbs[tool.Verb] = tool.Name
	}
	// The CLI verb set is the registered model-facing read verbs plus two verbs that
	// are deliberately not tools. A new read verb must either get a native tool
	// (snapshot + Skills) or be added here with its reason.
	for verb := range cliVerbNames {
		if _, isNative := nativeVerbs[verb]; isNative {
			continue
		}
		if !slices.Contains(readContractNonNativeCLIVerbs, verb) {
			t.Errorf("CLI verb %q has no native read tool in the snapshot and is not in the documented non-native set %v", verb, readContractNonNativeCLIVerbs)
		}
	}
	for verb := range nativeVerbs {
		if !cliVerbNames[verb] {
			t.Errorf("harness tool for verb %q has no CLI verb", verb)
		}
	}
	for verb := range cliVerbNames {
		if _, ok := cli.handlers[verb]; !ok {
			t.Errorf("cliVerbNames lists %q but runCLIWithIO has no dispatch case", verb)
		}
	}
	for verb := range cli.handlers {
		if !cliVerbNames[verb] {
			t.Errorf("runCLIWithIO dispatches %q, which is not in cliVerbNames", verb)
		}
	}

	ignored := map[string]bool{}
	for _, name := range cli.commonFlags {
		ignored[name] = true
	}
	for _, tool := range snapshot.Tools {
		t.Run(tool.Name, func(t *testing.T) {
			handler, ok := cli.handlers[tool.Verb]
			if !ok {
				t.Fatalf("runCLIWithIO has no dispatch case for verb %q", tool.Verb)
			}
			if !cli.definedInFile[handler] {
				t.Fatalf("handler %s for verb %q is not defined in cli.go; the flag parity guard parses cli.go handlers directly and needs extending", handler, tool.Verb)
			}
			var declared []string
			for _, name := range cli.handlerFlag[handler] {
				if ignored[name] {
					continue
				}
				declared = append(declared, name)
			}

			// 1) CLI flags == flags the harness actually emits for the maximal
			//    argument object.
			emitted := readContractStripFlagDashes(tool.Flags)
			if !readContractSameStringSet(declared, emitted) {
				t.Errorf("%s (%s): cli.go handler %s declares flags %v, harness snapshot emits %v", tool.Name, tool.Verb, handler, readContractSortedStrings(declared), readContractSortedStrings(emitted))
			}
			// 2) CLI flags == schema properties through the snake_case ->
			//    kebab-case rule, independent of the snapshot's recorded flags.
			fromSchema := make([]string, 0, len(tool.Properties))
			for _, property := range tool.Properties {
				fromSchema = append(fromSchema, readContractFlagFromProperty(property))
			}
			if !readContractSameStringSet(declared, fromSchema) {
				t.Errorf("%s (%s): cli.go handler %s declares flags %v, snapshot schema properties map to %v", tool.Name, tool.Verb, handler, readContractSortedStrings(declared), readContractSortedStrings(fromSchema))
			}
			// 3) The handler must not declare a flag twice (flag.FlagSet would
			//    panic at runtime; the AST could still carry both).
			seen := map[string]bool{}
			for _, name := range cli.handlerFlag[handler] {
				if seen[name] {
					t.Errorf("cli.go handler %s registers --%s more than once", handler, name)
				}
				seen[name] = true
			}
		})
	}
}

// ---- CLI trailer ----

func readContractParseTrailer(t *testing.T, out string) ([]string, map[string]string) {
	t.Helper()
	text := strings.TrimSuffix(out, "\n")
	if text == "" {
		t.Fatal("cliWriter.finish wrote no trailer")
	}
	lines := strings.Split(text, "\n")
	keys := make([]string, 0, len(lines))
	values := make(map[string]string, len(lines))
	for _, line := range lines {
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			t.Fatalf("trailer line %q is not key=value", line)
		}
		if _, dup := values[key]; dup {
			t.Fatalf("trailer repeats key %q", key)
		}
		keys = append(keys, key)
		values[key] = value
	}
	return keys, values
}

// TestReadContractCLITrailerMatchesSnapshot verifies the real cliWriter.finish
// output against the trailer fields the harness snapshot tells the model to
// expect: the four lines, in order, with the two pairs answering different
// questions (truncation empties next_cursor and leaves has_more alone).
func TestReadContractCLITrailerMatchesSnapshot(t *testing.T) {
	snapshot := readContractLoadSnapshot(t)
	wantFields := snapshot.Trailer.Fields
	if len(wantFields) == 0 {
		t.Fatal("harness snapshot has no trailer fields")
	}

	// Every tool description tells the model the output is line-per-record with
	// a fixed trailer at the end; if the CLI ever writes a different trailer
	// shape, the description would be false. Check the record/trailer wording
	// is present before comparing the real writer.
	for _, tool := range snapshot.Tools {
		for _, want := range []string{"type=…", "末尾固定四行 trailer"} {
			if !strings.Contains(tool.Description, want) {
				t.Errorf("%s description does not state %q", tool.Name, want)
			}
		}
		for _, field := range wantFields {
			if !strings.Contains(tool.Description, field) {
				t.Errorf("%s description does not name trailer field %q", tool.Name, field)
			}
		}
	}

	type trailerCase struct {
		name         string
		body         string
		truncate     bool
		hasMore      bool
		cursor       string
		wantValues   map[string]string
		wantBodyLine string
	}
	cases := []trailerCase{
		{
			name:         "complete non-paged page",
			body:         "type=probe\ta=1",
			wantBodyLine: "type=probe\ta=1",
			wantValues:   map[string]string{"truncated": "false", "dropped": "0", "has_more": "false", "next_cursor": ""},
		},
		{
			name:       "complete paged page keeps the server cursor",
			hasMore:    true,
			cursor:     "opaque-cursor-1",
			wantValues: map[string]string{"truncated": "false", "dropped": "0", "has_more": "true", "next_cursor": "opaque-cursor-1"},
		},
		{
			name:       "display truncation empties next_cursor but keeps has_more",
			truncate:   true,
			hasMore:    true,
			cursor:     "opaque-cursor-2",
			wantValues: map[string]string{"truncated": "true", "dropped": "1", "has_more": "true", "next_cursor": ""},
		},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			var buf bytes.Buffer
			writer := newCLIWriter(&buf, cliMaxBytes)
			if test.body != "" {
				writer.line(test.body)
			}
			if test.truncate {
				// One line larger than the whole body budget: it is dropped and
				// the writer records the display cut.
				writer.line(strings.Repeat("x", writer.maxBody+1))
			}
			writer.finish(test.hasMore, test.cursor)

			out := buf.String()
			lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
			if len(lines) < len(wantFields) {
				t.Fatalf("output has %d lines, want at least the %d trailer lines:\n%s", len(lines), len(wantFields), out)
			}
			trailerText := strings.Join(lines[len(lines)-len(wantFields):], "\n") + "\n"
			keys, values := readContractParseTrailer(t, trailerText)
			if !slices.Equal(keys, wantFields) {
				t.Fatalf("trailer keys = %v, want snapshot trailer fields %v (order is part of the contract)", keys, wantFields)
			}
			if test.wantBodyLine != "" {
				if len(lines) < len(wantFields)+1 || lines[0] != test.wantBodyLine {
					t.Errorf("body line = %v, want %q before the trailer", lines[:max(0, len(lines)-len(wantFields))], test.wantBodyLine)
				}
			}
			for key, want := range test.wantValues {
				if got := values[key]; got != want {
					t.Errorf("trailer %s = %q, want %q (full trailer: %v)", key, got, want, values)
				}
			}
		})
	}
}

// ---- Skills / prompt / eval tool names ----

var readContractToolTokenRE = regexp.MustCompile(`saker_[a-z][a-z0-9_]*`)

// readContractToolTokens returns the distinct lowercase `saker_*` tokens in a
// contract source. `saker_*` (the wildcard) and `SAKER_*` (the environment
// variables) do not match.
func readContractToolTokens(text string) []string {
	matches := readContractToolTokenRE.FindAllString(text, -1)
	seen := map[string]bool{}
	var out []string
	for _, match := range matches {
		if seen[match] {
			continue
		}
		seen[match] = true
		out = append(out, match)
	}
	sort.Strings(out)
	return out
}

func readContractEvalSources(t *testing.T, repoRoot string) []string {
	t.Helper()
	var sources []string
	// P4/P5 evaluation tests in this package fake native tool calls by name.
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("list cmd/saker: %v", err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") {
			continue
		}
		if strings.HasPrefix(name, "p4_") || strings.HasPrefix(name, "p5_") {
			sources = append(sources, filepath.ToSlash(filepath.Join("cmd", "saker", name)))
		}
	}
	// eval/ holds evaluation runners, fixtures and reports. Only text files are
	// scanned; binaries, caches and git metadata are skipped.
	evalRoot := filepath.Join(repoRoot, "eval")
	info, err := os.Stat(evalRoot)
	if err != nil || !info.IsDir() {
		return sources
	}
	logged := map[string]bool{}
	_ = filepath.WalkDir(evalRoot, func(path string, dirEntry os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if dirEntry.IsDir() {
			switch dirEntry.Name() {
			case ".git", "node_modules", "__pycache__", "results":
				// results/ holds evaluation outputs, not contract sources; a
				// metrics JSON key derived from a tool name is not a tool
				// reference and would only add noise here.
				return filepath.SkipDir
			}
			return nil
		}
		ext := strings.ToLower(filepath.Ext(path))
		switch ext {
		case ".md", ".json", ".jsonl", ".go", ".py", ".txt", ".yml", ".yaml", ".sh", ".js", ".mjs", ".ts":
		default:
			return nil
		}
		rel, relErr := filepath.Rel(repoRoot, path)
		if relErr != nil || logged[rel] {
			return nil
		}
		logged[rel] = true
		sources = append(sources, filepath.ToSlash(rel))
		return nil
	})
	sort.Strings(sources)
	return sources
}

// readContractEvalTokenAllowed reports whether a lowercase saker_* token in an
// eval source is allowed. Besides the registered tools, the layered A/B arm's
// saker_help and the P4 evaluator's saker_bin bash heuristic are allowed, and
// so are metric/field names derived from a tool name with an underscore suffix
// (for example saker_facts_paged, saker_help_topics). An unknown base name
// such as saker_fact or saker_intents is still rejected.
func readContractEvalTokenAllowed(token string, registered map[string]bool) bool {
	if registered[token] || token == readContractLayeredHelpTool || token == readContractSakerBinToken || token == readContractEvalToolsFieldToken {
		return true
	}
	if strings.HasPrefix(token, readContractLayeredHelpTool+"_") || strings.HasPrefix(token, readContractEvalToolsFieldToken+"_") {
		return true
	}
	for name := range registered {
		if strings.HasPrefix(token, name+"_") {
			return true
		}
	}
	return false
}

// readContractEvalToolTokens extracts the lowercase saker_* tokens from an eval
// source. Go files are parsed and only string literals are scanned, skipping
// struct field tags: tags such as `json:"saker_facts_paged"` are metric field
// names, not tool references, and comments are not references either. Other
// text formats are scanned directly.
func readContractEvalToolTokens(t *testing.T, rel string, raw []byte) []string {
	t.Helper()
	if !strings.HasSuffix(rel, ".go") {
		return readContractToolTokens(string(raw))
	}
	file, err := parser.ParseFile(token.NewFileSet(), rel, raw, 0)
	if err != nil {
		t.Fatalf("parse eval Go source %s: %v", rel, err)
	}
	tagPositions := map[token.Pos]bool{}
	ast.Inspect(file, func(node ast.Node) bool {
		structure, ok := node.(*ast.StructType)
		if !ok || structure.Fields == nil {
			return true
		}
		for _, field := range structure.Fields.List {
			if field.Tag != nil {
				tagPositions[field.Tag.Pos()] = true
			}
		}
		return true
	})
	seen := map[string]bool{}
	var out []string
	ast.Inspect(file, func(node ast.Node) bool {
		literal, ok := node.(*ast.BasicLit)
		if !ok || literal.Kind != token.STRING {
			return true
		}
		if tagPositions[literal.Pos()] {
			return true
		}
		value, err := strconv.Unquote(literal.Value)
		if err != nil {
			value = literal.Value
		}
		for _, match := range readContractToolTokens(value) {
			if seen[match] {
				continue
			}
			seen[match] = true
			out = append(out, match)
		}
		return true
	})
	sort.Strings(out)
	return out
}

// TestReadContractToolNamesInSkillsPromptsAndEval checks the discovery and
// evaluation surfaces against the registered native tool set:
//
//   - the surfaces the model reads to discover tools (commander/collaborate
//     Skills, the dispatch prompt and its golden fixture) may name only
//     registered tools and must name every registered tool;
//   - commander.go names a subset (it says "等") and must not invent names;
//   - eval sources may reference the layered A/B arm's saker_help (and the P4
//     evaluator's saker_bin bash heuristic or a metric name derived from a
//     tool name), but no unregistered tool name.
func TestReadContractToolNamesInSkillsPromptsAndEval(t *testing.T) {
	snapshot := readContractLoadSnapshot(t)
	repoRoot := readContractRepoRoot(t)
	registered := map[string]bool{}
	for _, name := range readContractSnapshotToolNames(snapshot) {
		registered[name] = true
	}
	registeredList := readContractSortedStrings(readContractSnapshotToolNames(snapshot))

	discoverySources := []string{
		"internal/skills/assets/commander/SKILL.md",
		"internal/skills/assets/collaborate/SKILL.md",
		"internal/api/prompt.go",
		"internal/api/testdata/prompt-golden/dispatch-and-commander.json",
	}
	for _, rel := range discoverySources {
		t.Run("discovery/"+rel, func(t *testing.T) {
			tokens := readContractToolTokens(readContractRepoFile(t, repoRoot, rel))
			for _, token := range tokens {
				if !registered[token] {
					t.Errorf("%s references %s, which is not a registered native read tool %v", rel, token, registeredList)
				}
			}
			for _, name := range registeredList {
				if !slices.Contains(tokens, name) {
					t.Errorf("%s does not name registered native read tool %s; the model discovers read tools from this surface", rel, name)
				}
			}
		})
	}

	// commander.go is an environment summary, not the tool discovery list: it
	// names a subset ("saker_board、saker_wake、saker_facts 等"). Only the
	// no-invented-names half applies there.
	t.Run("subset/internal/api/commander.go", func(t *testing.T) {
		rel := "internal/api/commander.go"
		for _, token := range readContractToolTokens(readContractRepoFile(t, repoRoot, rel)) {
			if !registered[token] {
				t.Errorf("%s references %s, which is not a registered native read tool %v", rel, token, registeredList)
			}
		}
	})

	evalSources := readContractEvalSources(t, repoRoot)
	for _, rel := range evalSources {
		raw, err := os.ReadFile(filepath.Join(repoRoot, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("read eval source %s: %v", rel, err)
		}
		for _, token := range readContractEvalToolTokens(t, rel, raw) {
			if readContractEvalTokenAllowed(token, registered) {
				continue
			}
			t.Errorf("%s references %s, which is not a registered native read tool %v or an allowed eval name (%s, %s, %s, or a <tool>_* metric field)",
				rel, token, registeredList, readContractLayeredHelpTool, readContractSakerBinToken, readContractEvalToolsFieldToken)
		}
	}
	t.Logf("scanned %d eval sources for native tool names", len(evalSources))
}

// ---- Skill pagination, trailer protocol and CLI fallback ----

// readContractExtractVerbs pulls the verb list out of a fallback sentence and
// checks every verb is a real CLI verb and a registered native read tool.
func readContractCheckFallbackList(t *testing.T, rel, list string, separator string, snapshot readContractSnapshot) {
	t.Helper()
	native := map[string]bool{}
	for _, tool := range snapshot.Tools {
		native[tool.Verb] = true
	}
	verbs := strings.Split(list, separator)
	if len(verbs) == 0 {
		t.Errorf("%s fallback list %q is empty", rel, list)
	}
	for _, verb := range verbs {
		verb = strings.TrimSpace(verb)
		if verb == "" {
			continue
		}
		if !cliVerbNames[verb] {
			t.Errorf("%s CLI fallback names %q, which is not a CLI verb", rel, verb)
		}
		if !native[verb] {
			t.Errorf("%s CLI fallback names %q, which has no registered native read tool in the snapshot", rel, verb)
		}
	}
}

// TestReadContractSkillPaginationAndFallback verifies the duplicated read
// protocol in the Skills against the snapshot and the real CLI:
//
//   - "board/wake/readiness 不分页" matches schemas without limit/cursor, and
//     the other three verbs (focus/facts/changes) do carry limit+cursor;
//   - both Skills state the trailer split (truncation empties next_cursor;
//     a complete page passes it through; a clipped page retries with a smaller
//     limit) and name all four trailer fields;
//   - the CLI fallback verb lists in the Skills and prompts are real CLI read
//     verbs, not stale or invented commands.
func TestReadContractSkillPaginationAndFallback(t *testing.T) {
	snapshot := readContractLoadSnapshot(t)
	repoRoot := readContractRepoRoot(t)
	commander := readContractRepoFile(t, repoRoot, "internal/skills/assets/commander/SKILL.md")
	collaborate := readContractRepoFile(t, repoRoot, "internal/skills/assets/collaborate/SKILL.md")

	// The exact claims, one in each Skill. Both name the same three verbs.
	claims := []struct {
		rel   string
		body  string
		claim string
	}{
		{"commander", commander, "`saker_board`、`saker_wake`、`saker_readiness` 不分页"},
		{"collaborate", collaborate, "`board`、`wake`、`readiness` 不分页"},
	}
	nonPaged := []string{"board", "wake", "readiness"}
	paged := []string{"focus", "facts", "changes", "playbooks"}
	for _, c := range claims {
		if !strings.Contains(c.body, c.claim) {
			t.Errorf("%s SKILL.md lost the non-pagination claim %q", c.rel, c.claim)
		}
	}
	for _, verb := range nonPaged {
		tool := readContractSnapshotTool(t, snapshot, verb)
		if tool.Pagination.ServerPaged || tool.Pagination.LimitArg || tool.Pagination.CursorArg {
			t.Errorf("%s (%s): Skills say it 不分页, but snapshot pagination = %+v", tool.Name, verb, tool.Pagination)
		}
		for _, property := range tool.Properties {
			if property == "limit" || property == "cursor" {
				t.Errorf("%s (%s): Skills say it 不分页, but schema has property %q", tool.Name, verb, property)
			}
		}
	}
	for _, verb := range paged {
		tool := readContractSnapshotTool(t, snapshot, verb)
		if !tool.Pagination.ServerPaged || !tool.Pagination.LimitArg || !tool.Pagination.CursorArg {
			t.Errorf("%s (%s): snapshot says paged, but pagination = %+v", tool.Name, verb, tool.Pagination)
		}
		hasLimit, hasCursor := false, false
		for _, property := range tool.Properties {
			if property == "limit" {
				hasLimit = true
			}
			if property == "cursor" {
				hasCursor = true
			}
		}
		if !hasLimit || !hasCursor {
			t.Errorf("%s (%s): snapshot says paged, but schema properties %v lack limit/cursor", tool.Name, verb, tool.Properties)
		}
	}
	// The claim must not be contradicted for the paged verbs elsewhere in the
	// same Skill bodies.
	for rel, body := range map[string]string{"commander": commander, "collaborate": collaborate} {
		for _, verb := range paged {
			for _, phrase := range []string{"`saker_" + verb + "` 不分页", "`" + verb + "` 不分页"} {
				if strings.Contains(body, phrase) {
					t.Errorf("%s SKILL.md claims paged verb %s does not paginate (%q)", rel, verb, phrase)
				}
			}
		}
	}

	// The trailer split is stated in both Skills with the same four fields and
	// the same two rules the CLI trailer test above verifies.
	for rel, body := range map[string]string{"commander": commander, "collaborate": collaborate} {
		for _, field := range snapshot.Trailer.Fields {
			if !strings.Contains(body, field) {
				t.Errorf("%s SKILL.md does not name trailer field %q", rel, field)
			}
		}
		for _, want := range []string{"`next_cursor` 为空", "原样传给 `cursor`", "换小 `limit` 重试"} {
			if !strings.Contains(body, want) {
				t.Errorf("%s SKILL.md lost the trailer rule %q", rel, want)
			}
		}
	}

	// CLI fallback verbs: the Skills and prompts may only send the model to
	// real read verbs, and the Skills must keep the full fallback list so a
	// model without native tools can still find every read command.
	fallbackPatterns := []struct {
		rel       string
		re        *regexp.Regexp
		separator string
		complete  bool
	}{
		{"internal/skills/assets/commander/SKILL.md", regexp.MustCompile(`"\$SAKER_BIN" ([a-z|]+)`), "|", true},
		{"internal/api/prompt.go", regexp.MustCompile(`的 ((?:[a-z]+/)+[a-z]+) 或读`), "/", true},
		{"internal/api/commander.go", regexp.MustCompile(`的 ((?:[a-z]+/)+[a-z]+) 读命令`), "/", false},
	}
	for _, fallback := range fallbackPatterns {
		raw := readContractRepoFile(t, repoRoot, fallback.rel)
		matches := fallback.re.FindAllStringSubmatch(raw, -1)
		if len(matches) == 0 {
			t.Errorf("%s: CLI fallback verb list not found (pattern %s); update the parity pattern if the wording changed", fallback.rel, fallback.re)
			continue
		}
		seen := map[string]bool{}
		for _, match := range matches {
			readContractCheckFallbackList(t, fallback.rel, match[1], fallback.separator, snapshot)
			for _, verb := range strings.Split(match[1], fallback.separator) {
				seen[verb] = true
			}
		}
		if fallback.complete {
			for _, tool := range snapshot.Tools {
				if !seen[tool.Verb] {
					t.Errorf("%s: CLI fallback list does not include read verb %q; a session without native tools would not discover it", fallback.rel, tool.Verb)
				}
			}
		}
	}
}

// ---- facts single-id detail protocol ----

// TestReadContractFactsDetailProtocol pins the field names the P4 single-fact
// paging contract shares between the harness tool description and the Saker
// CLI renderer. The full record layout is owned by cli_facts_detail_test.go;
// this is the cross-repo name check so a rename on one side does not leave the
// other side promising a field that no longer exists.
func TestReadContractFactsDetailProtocol(t *testing.T) {
	snapshot := readContractLoadSnapshot(t)
	repoRoot := readContractRepoRoot(t)
	facts := readContractSnapshotTool(t, snapshot, "facts")

	// The harness description must promise every detail-protocol name.
	for _, token := range []string{
		"fact_doc", "fact_evidence", "next_offset", "blocked=true", "withheld=true",
		"claim_version", "record_version", "doc_offset", "doc_limit", "evidence_offset", "evidence_limit",
		"has_more", "next_cursor",
	} {
		if !strings.Contains(facts.Description, token) {
			t.Errorf("%s description does not name the facts detail protocol token %q", facts.Name, token)
		}
	}
	// The Saker CLI renderer must actually emit those record types/fields and
	// continuation hints. Token-level check: the record builders write the
	// names as literals, and cli_facts_detail_test.go pins their behaviour.
	detailSource := readContractRepoFile(t, repoRoot, "cmd/saker/cli_facts_detail.go")
	for _, token := range []string{
		"type=fact_doc", "type=fact_evidence", "next_offset=", "blocked=true",
		"claim_version", "record_version", `"withheld"`, "doc_offset=", "evidence_offset=",
	} {
		if !strings.Contains(detailSource, token) {
			t.Errorf("cli_facts_detail.go no longer emits the protocol token %q; the harness facts description still promises it", token)
		}
	}
}

// TestReadContractV2RecordTokens pins the cross-repo names that the read
// contract v2 added beyond the P4 detail windows. The full field layout is
// pinned by cli_test.go / cli_facts_detail_test.go; this test only fails when
// one side renames a token while the other still promises it.
func TestReadContractV2RecordTokens(t *testing.T) {
	snapshot := readContractLoadSnapshot(t)
	repoRoot := readContractRepoRoot(t)
	tool := func(verb string) readContractTool {
		return readContractSnapshotTool(t, snapshot, verb)
	}

	// The harness description must name the new record types and continuation
	// tokens; without these the model cannot use the output.
	for verb, tokens := range map[string][]string{
		"facts":     {"type=page", "fact_meta", "type=evidence", "unavailable=true", "summary_truncated=true", "evidence_offset=<offset+1>", "整批原子", "record_version", "confidence_state", "proof_state", "claim_form 空=未声明", "refs_count", "refs=", "refs_truncated=true"},
		"focus":     {"withheld_reason", "withheld_note", "summary_truncated=true", "layer=focus", "cold", "record_version", "最多 240 字符"},
		"changes":   {"fields", "fields_truncated=true", "tx", "reason", "事件版本", "当前记录的 record_version"},
		"readiness": {"premises", "not_checked", "verify_bytes=1", "premise_out_of_scope", "refs_count", "refs_truncated"},
		"board":     {"type=limits", "generated_at", "capacity", "coordination", "run_attention", "progress", "premise_out_of_scope"},
		"wake":      {"type=notice section=", "dropped=", "saker_focus"},
	} {
		desc := tool(verb).Description
		for _, token := range tokens {
			if !strings.Contains(desc, token) {
				t.Errorf("%s description no longer states the v2 token %q", tool(verb).Name, token)
			}
		}
	}

	// The Saker CLI must actually emit the record types/fields it advertises.
	cliSource := readContractRepoFile(t, repoRoot, "cmd/saker/cli.go")
	for _, token := range []string{
		`cliRecord("page"`, `cliRecord("limits"`, "summary_truncated", "withheld_reason", "fields_truncated",
		"notice", "premises", "generated_at", "capacity", "coordination", "record_version",
		"run_attention", "progress", "refs_count", "refs_truncated",
	} {
		if !strings.Contains(cliSource, token) {
			t.Errorf("cmd/saker/cli.go no longer emits the v2 token %q; the harness description still promises it", token)
		}
	}
	detailSource := readContractRepoFile(t, repoRoot, "cmd/saker/cli_facts_detail.go")
	for _, token := range []string{
		"type=fact_meta", "type=evidence", "unavailable=true", "summary_truncated=",
		"evidence_offset=", "claim_form", "applies_to", "observed_at", "effective_at",
		"record_version", "confidence_state", "proof_state", "refs_count", "refs_truncated",
	} {
		if !strings.Contains(detailSource, token) {
			t.Errorf("cmd/saker/cli_facts_detail.go no longer emits the v2 token %q; the harness description still promises it", token)
		}
	}
}

// readContractSchemaProperty decodes one property of a snapshot tool schema.
func readContractSchemaProperty(t *testing.T, tool readContractTool, property string) (propertyType string, enum []string) {
	t.Helper()
	var schema struct {
		Properties map[string]struct {
			Type string   `json:"type"`
			Enum []string `json:"enum"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(tool.Schema, &schema); err != nil {
		t.Fatalf("%s snapshot schema: %v", tool.Name, err)
	}
	prop, ok := schema.Properties[property]
	if !ok {
		t.Fatalf("%s snapshot schema has no property %q", tool.Name, property)
	}
	return prop.Type, prop.Enum
}

// readContractSwitchCases returns the string literals a handler switches on
// for the named variable (for focus, `switch layerName { case "", "hot", ... }`).
func readContractSwitchCases(t *testing.T, repoRoot, handler, variable string) []string {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), filepath.Join(repoRoot, "cmd", "saker", "cli.go"), nil, 0)
	if err != nil {
		t.Fatalf("parse cli.go: %v", err)
	}
	fn := readContractFindFunc(t, file, handler)
	var cases []string
	found := false
	ast.Inspect(fn.Body, func(node ast.Node) bool {
		sw, ok := node.(*ast.SwitchStmt)
		if !ok {
			return true
		}
		ident, ok := sw.Tag.(*ast.Ident)
		if !ok || ident.Name != variable {
			return true
		}
		found = true
		for _, stmt := range sw.Body.List {
			clause, ok := stmt.(*ast.CaseClause)
			if !ok {
				continue
			}
			for _, expr := range clause.List {
				literal, ok := expr.(*ast.BasicLit)
				if !ok || literal.Kind != token.STRING {
					continue
				}
				value, err := strconv.Unquote(literal.Value)
				if err == nil && value != "" {
					cases = append(cases, value)
				}
			}
		}
		return true
	})
	if !found {
		t.Fatalf("cli.go handler %s has no switch on %q; update the enum parity guard", handler, variable)
	}
	return cases
}

// TestReadContractCLIArgumentShapes checks the argument value shapes that are
// not visible in the flag name set:
//
//   - focus.layer: the schema enum and the CLI's accepted switch values are the
//     same set (the harness rejects anything else before running the CLI);
//   - facts.ids: an array of strings in the schema crosses the CLI boundary as
//     one comma-separated --ids value;
//   - changes.since: a non-negative integer in the schema crosses as a string
//     that the CLI parses as uint64.
func TestReadContractCLIArgumentShapes(t *testing.T) {
	snapshot := readContractLoadSnapshot(t)
	repoRoot := readContractRepoRoot(t)
	cliSource := readContractRepoFile(t, repoRoot, "cmd/saker/cli.go")

	focus := readContractSnapshotTool(t, snapshot, "focus")
	layerType, layerEnum := readContractSchemaProperty(t, focus, "layer")
	if layerType != "string" {
		t.Errorf("%s layer schema type = %q, want string", focus.Name, layerType)
	}
	cli := readContractParseCLI(t)
	handler, ok := cli.handlers["focus"]
	if !ok {
		t.Fatal("runCLIWithIO has no dispatch case for focus")
	}
	cliEnum := readContractSwitchCases(t, repoRoot, handler, "layerName")
	if len(cliEnum) == 0 {
		t.Fatalf("cli.go handler %s accepts no layer values", handler)
	}
	if !readContractSameStringSet(layerEnum, cliEnum) {
		t.Errorf("focus layer enum: harness snapshot rejects/accepts %v, CLI switch accepts %v", readContractSortedStrings(layerEnum), readContractSortedStrings(cliEnum))
	}

	facts := readContractSnapshotTool(t, snapshot, "facts")
	idsType, _ := readContractSchemaProperty(t, facts, "ids")
	if idsType != "array" {
		t.Errorf("%s ids schema type = %q, want array", facts.Name, idsType)
	}
	var factsSchema struct {
		Properties map[string]struct {
			Items struct {
				Type string `json:"type"`
			} `json:"items"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(facts.Schema, &factsSchema); err != nil {
		t.Fatalf("%s snapshot schema: %v", facts.Name, err)
	}
	if got := factsSchema.Properties["ids"].Items.Type; got != "string" {
		t.Errorf("%s ids items type = %q, want string", facts.Name, got)
	}
	if !strings.Contains(cliSource, `strings.Split(*ids, ",")`) {
		t.Error(`cli.go no longer splits --ids on ","; the harness joins the ids array with ","`)
	}

	changes := readContractSnapshotTool(t, snapshot, "changes")
	sinceType, _ := readContractSchemaProperty(t, changes, "since")
	if sinceType != "integer" {
		t.Errorf("%s since schema type = %q, want integer", changes.Name, sinceType)
	}
	if !strings.Contains(cliSource, `strconv.ParseUint(s, 10, 64)`) {
		t.Error("cli.go no longer parses --since as an unsigned 64-bit decimal; the harness sends a non-negative integer")
	}
}
