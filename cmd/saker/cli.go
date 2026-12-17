package main

// Native read-only status CLI for the control plane.
//
// The commander session used to read its own ledger with curl + python (each
// turn spent tokens and round-trips just to see the board). This file gives saker a
// small set of read verbs that print one formatted line per record, so a model
// can read the battlefield directly:
//
//	saker board
//	saker focus --intent in_x [--layer focus|hot|warm|cold] [--limit N] [--cursor C]
//	saker facts [--ids f_1,f_2] [--q 关键词] [--kind vuln] [--intent in_x] [--limit N] [--cursor C]
//	saker facts --ids f_1 [--doc-offset N] [--doc-limit N] [--evidence-offset N] [--evidence-limit N]
//	saker facts --ids f_1 [--claim-version N | --record-version M]
//	saker changes [--since N] [--cursor C] [--limit N]
//	saker readiness --intent in_x
//	saker reviews [--fact f_x]
//	saker wake [--intent in_x]
//
// Connection: $SAKER_BATTLE (the project API base exported by the session shell)
// and $SAKER_AUTH (one ready-made "Authorization: Bearer …" line), optionally
// overridden with --base/--token/--project. The token is never printed.
//
// Every record is one line of `key=value` fields separated by tabs, in a fixed
// order; the last four lines are always `truncated=…`, `dropped=…`, `has_more=…`
// and `next_cursor=…`. The two pairs answer different questions:
// `truncated`/`dropped` say this output was clipped by the display budget, while
// `has_more`/`next_cursor` are the server's pagination (false/empty for a
// non-paginated verb). A page is capped (16 KiB, wake 32 KiB) and the default
// page size is small enough to fit it; if a body is still clipped,
// `truncated=true`/`dropped>0` say so and `next_cursor` is left empty (the
// server cursor would skip the rows this writer dropped), while `has_more` keeps
// the server's answer, so the caller retries the same segment with a smaller
// --limit instead of skipping rows. A cursor is passed through verbatim when the
// body is complete. `facts --ids` has no server page: a single id's unbounded
// detail fields are windowed by the CLI (doc_offset/doc_limit for the body,
// evidence_offset/evidence_limit for evidence ids) so one large fact can be read
// to the end without splitting ids. These are read-only verbs: writing the
// ledger stays on the API/curl path.
//
// maybeRunCLI takes over only when the first arg is one of the read verbs;
// anything else (e.g. `saker --addr …`) returns false so the server flags keep
// working.

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/kksty/saker/internal/board"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/retrieval"
)

const (
	// cliMaxBytes bounds one read verb's whole output. It is deliberately larger
	// than the first 4 KiB draft: a page that overflows the cap must either be
	// small enough to fit or be reported as truncated with a retry hint. Silent
	// tail loss is worse than a slightly larger read.
	cliMaxBytes = 16 << 10
	// cliWakeMaxBytes is the one merged digest (`saker wake`); its sections have
	// their own budgets below.
	cliWakeMaxBytes = 32 << 10
	// cliDefaultRows is the server page size the CLI asks for when the caller
	// does not pass --limit. A page must fit cliMaxBytes, because the server
	// cursor is page-granular: the CLI cannot resume inside a page it dropped.
	cliDefaultRows = 10
	// cliFieldRunes is one short label field's cap (titles, ids, statuses).
	cliFieldRunes = 80
	// cliTextRunes is the cap for decision-carrying prose (messages, reasons,
	// fact bodies). A 500-character operator instruction must not become an
	// 80-rune stub.
	cliTextRunes = 400
	// cliRefsRunes bounds the compact `refs` field shared by facts list rows,
	// fact_meta and readiness premise rows. A refs list names places to verify
	// (a missing file, a URL, a tool artifact), not prose, but one URL can be
	// long; it uses the prose budget so a realistic URL stays whole. It is
	// deliberately the same value as cliTextRunes: the list and readiness rows
	// print refs through cliRecordProse's long-field slot, which clips at
	// cliTextRunes. refs_count always states the full count and
	// refs_truncated=true marks a cut, so a clipped list is never read as the
	// complete set.
	cliRefsRunes = cliTextRunes
	// cliFooterReserve is the space kept for the four trailer lines: the opaque
	// cursor has no fixed size, so the body budget is not the cap.
	cliFooterReserve = 420
	// cliHTTPTimeout bounds one request. The CLI talks to the loopback control
	// plane; a hung read must not hold the commander's shell.
	cliHTTPTimeout = 30 * time.Second
)

// cliVerbNames is the closed verb set. A first arg outside it is not ours.
var cliVerbNames = map[string]bool{
	"board":     true,
	"focus":     true,
	"facts":     true,
	"changes":   true,
	"playbooks": true,
	"readiness": true,
	"reviews":   true,
	"wake":      true,
	"declare":   true,
}

// maybeRunCLI runs a read verb when args[0] names one. It returns true after the
// command succeeded (the caller must then return instead of starting the
// server); unknown first args return false untouched. Failures exit with the
// CLI's status code (1 = API/transport, 2 = usage/config).
func maybeRunCLI(args []string) bool {
	if len(args) == 0 || !cliVerbNames[args[0]] {
		return false
	}
	if code := runCLI(args, os.Stdout, os.Stderr); code != 0 {
		os.Exit(code)
	}
	return true
}

// runCLI is the testable entry point: same behaviour, caller-owned streams.
func runCLI(args []string, stdout, stderr io.Writer) int {
	return runCLIWithEnv(args, stdout, stderr, os.Getenv)
}

// runCLIWithEnv injects the environment lookup so tests never touch the real
// session variables (and can run in parallel).
func runCLIWithEnv(args []string, stdout, stderr io.Writer, getenv func(string) string) int {
	return runCLIWithIO(args, os.Stdin, stdout, stderr, getenv)
}

// runCLIWithIO is runCLIWithEnv with caller-owned stdin. Only `declare` reads
// stdin (the declaration body); the read verbs never do.
func runCLIWithIO(args []string, stdin io.Reader, stdout, stderr io.Writer, getenv func(string) string) int {
	if len(args) == 0 || !cliVerbNames[args[0]] {
		fmt.Fprintln(stderr, "error=invalid_args 未知子命令（可用：board/focus/facts/changes/playbooks/readiness/reviews/wake/declare）")
		return 2
	}
	switch args[0] {
	case "board":
		return cliBoard(args[1:], stdout, stderr, getenv)
	case "focus":
		return cliFocus(args[1:], stdout, stderr, getenv)
	case "facts":
		return cliFacts(args[1:], stdout, stderr, getenv)
	case "changes":
		return cliChanges(args[1:], stdout, stderr, getenv)
	case "playbooks":
		return cliPlaybooks(args[1:], stdout, stderr, getenv)
	case "readiness":
		return cliReadinessCmd(args[1:], stdout, stderr, getenv)
	case "reviews":
		return cliReviews(args[1:], stdout, stderr, getenv)
	case "wake":
		return cliWake(args[1:], stdout, stderr, getenv)
	case "declare":
		return cliDeclare(args[1:], stdin, stdout, stderr, getenv)
	}
	return 2
}

// ---- connection ----

type cliConfig struct {
	base    string
	token   string
	project string
}

type cliConn struct {
	base   string
	token  string
	client *http.Client
}

// newCLIFlags creates the flag set every verb shares. Output is discarded:
// usage errors are printed by the CLI itself in its own key=value format.
func newCLIFlags(name string) (*flag.FlagSet, *cliConfig) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	cfg := &cliConfig{}
	fs.StringVar(&cfg.base, "base", "", "项目 API 基址（默认 $SAKER_BATTLE；也可给 SAKER_API 根地址）")
	fs.StringVar(&cfg.token, "token", "", "会话令牌（默认 $SAKER_AUTH；不会打印）")
	fs.StringVar(&cfg.project, "project", "", "项目 id（默认 $SAKER_PROJECT）")
	return fs, cfg
}

// cliParse parses flags and rejects stray positional arguments. ok=false means
// stop with the returned code (0 for help).
func cliParse(fs *flag.FlagSet, args []string, stdout, stderr io.Writer) (ok bool, code int) {
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintf(stdout, "usage=saker %s [--base URL] [--token TOKEN] [--project ID]\n", fs.Name())
			return false, 0
		}
		fmt.Fprintf(stderr, "error=invalid_args %s\n", cliClean(err.Error()))
		return false, 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "error=invalid_args 多余的参数：%s\n", cliClean(strings.Join(fs.Args(), " ")))
		return false, 2
	}
	return true, 0
}

// resolve finds the project API base and credential. A missing base or token is
// a configuration error (exit 2); neither message ever contains the credential.
func (c *cliConfig) resolve(getenv func(string) string) (cliConn, error) {
	project := strings.TrimSpace(c.project)
	if project == "" {
		project = strings.TrimSpace(getenv("SAKER_PROJECT"))
	}
	base := strings.TrimSpace(c.base)
	if base == "" {
		base = strings.TrimSpace(getenv("SAKER_BATTLE"))
	}
	if base == "" {
		if api := strings.TrimSpace(getenv("SAKER_API")); api != "" {
			if project == "" {
				return cliConn{}, errors.New("缺少项目：设置 SAKER_PROJECT 或用 --project 指定")
			}
			base = strings.TrimRight(api, "/") + "/p/" + project + "/api"
		}
	}
	if base == "" {
		return cliConn{}, errors.New("缺少控制面地址：设置 SAKER_BATTLE（或 SAKER_API + SAKER_PROJECT），或用 --base 指定")
	}
	base = strings.TrimRight(base, "/")
	if !strings.Contains(base, "/p/") {
		if project == "" {
			return cliConn{}, errors.New("基址需要 /p/<项目>/api：用 --project 指定项目")
		}
		base = base + "/p/" + project + "/api"
	}
	token := cliParseToken(c.token)
	if token == "" {
		token = cliParseToken(getenv("SAKER_AUTH"))
	}
	if token == "" {
		return cliConn{}, errors.New("缺少令牌：设置 SAKER_AUTH 或用 --token 指定")
	}
	return cliConn{
		base:   base,
		token:  token,
		client: &http.Client{Timeout: cliHTTPTimeout},
	}, nil
}

// resolveAgent finds the participant API base and credential. A declaration is
// a write on /agent/<project>/api, so it cannot reuse the project read base
// (which resolve builds as /p/<project>/api).
func (c *cliConfig) resolveAgent(getenv func(string) string) (cliConn, error) {
	project := strings.TrimSpace(c.project)
	if project == "" {
		project = strings.TrimSpace(getenv("SAKER_PROJECT"))
	}
	base := strings.TrimSpace(c.base)
	if base == "" {
		base = strings.TrimSpace(getenv("SAKER_AGENT"))
	}
	if base == "" {
		if api := strings.TrimSpace(getenv("SAKER_API")); api != "" {
			if project == "" {
				return cliConn{}, errors.New("缺少项目：设置 SAKER_PROJECT 或用 --project 指定")
			}
			base = strings.TrimRight(api, "/") + "/agent/" + project + "/api"
		}
	}
	if base == "" {
		return cliConn{}, errors.New("缺少参与者 API 基址：设置 SAKER_AGENT（或 SAKER_API + SAKER_PROJECT），或用 --base 指定")
	}
	token := cliParseToken(c.token)
	if token == "" {
		token = cliParseToken(getenv("SAKER_AUTH"))
	}
	if token == "" {
		return cliConn{}, errors.New("缺少令牌：设置 SAKER_AUTH 或用 --token 指定")
	}
	return cliConn{
		base:   strings.TrimRight(base, "/"),
		token:  token,
		client: &http.Client{Timeout: cliHTTPTimeout},
	}, nil
}

// cliParseToken accepts the three shapes the session may hand over: a raw
// token, "Bearer …", or the whole "Authorization: Bearer …" line from .saker/auth.
func cliParseToken(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if i := strings.Index(strings.ToLower(s), "authorization:"); i >= 0 {
		s = strings.TrimSpace(s[i+len("authorization:"):])
	}
	if len(s) >= 7 && strings.EqualFold(s[:7], "bearer ") {
		s = strings.TrimSpace(s[7:])
	}
	return s
}

// ---- HTTP ----

// cliAPIError is a non-2xx answer; its body is already clipped for printing.
type cliAPIError struct {
	status int
	body   string
}

func (e *cliAPIError) Error() string { return fmt.Sprintf("%d %s", e.status, e.body) }

// get performs one GET and returns the body. The Authorization header carries
// the session credential; it is never logged or returned in an error.
func (c cliConn) get(path string, query url.Values) ([]byte, error) {
	target := c.base + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	req, err := http.NewRequest(http.MethodGet, target, nil)
	if err != nil {
		return nil, fmt.Errorf("请求地址无效：%v", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("连不上控制面：%v", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return nil, fmt.Errorf("读取响应失败：%v", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, &cliAPIError{status: resp.StatusCode, body: cliClipRunes(cliClean(string(body)), 200)}
	}
	return body, nil
}

func cliDecode(body []byte, v any) error {
	if err := json.Unmarshal(body, v); err != nil {
		return fmt.Errorf("解析响应失败：%v", err)
	}
	return nil
}

// ---- errors ----

// cliFail prints a failed read. A direct API error keeps the `error=<status>
// <body>` shape; a wrapped one (for example "读取事实 f_x 失败：…") keeps its
// wrapper text, because that context is what tells the reader which id in a
// batch failed. The wrapped API error's own Error() still embeds "<status>
// <body>", so the status and body stay readable either way.
func cliFail(stderr io.Writer, err error) int {
	var apiErr *cliAPIError
	if errors.As(err, &apiErr) {
		if err == apiErr {
			fmt.Fprintf(stderr, "error=%d %s\n", apiErr.status, apiErr.body)
			return 1
		}
		fmt.Fprintf(stderr, "error=%s\n", cliClean(err.Error()))
		return 1
	}
	fmt.Fprintf(stderr, "error=request %s\n", cliClean(err.Error()))
	return 1
}

func cliInvalid(stderr io.Writer, msg string) int {
	fmt.Fprintf(stderr, "error=invalid_args %s\n", cliClean(msg))
	return 2
}

func cliConfigFail(stderr io.Writer, err error) int {
	fmt.Fprintf(stderr, "error=config %s\n", cliClean(err.Error()))
	return 2
}

// ---- output ----

// cliWriter is one command's bounded line writer. It stops accepting rows when
// the body budget is spent, remembers that it truncated, and always emits the
// four trailer lines.
type cliWriter struct {
	w         io.Writer
	maxBody   int
	used      int
	truncated bool
	dropped   int
}

func newCLIWriter(w io.Writer, limit int) *cliWriter {
	maxBody := limit - cliFooterReserve
	if maxBody < 256 {
		maxBody = 256
	}
	return &cliWriter{w: w, maxBody: maxBody}
}

func (o *cliWriter) line(s string) {
	if o.used+len(s)+1 > o.maxBody {
		o.truncated = true
		o.dropped++
		return
	}
	fmt.Fprintln(o.w, s)
	o.used += len(s) + 1
}

// cap temporarily lowers this writer's body budget so one wake section cannot
// starve the sections after it. The returned function restores the budget.
func (o *cliWriter) cap(bytes int) func() {
	old := o.maxBody
	if lim := o.used + bytes; lim < o.maxBody {
		o.maxBody = lim
	}
	return func() { o.maxBody = old }
}

func (o *cliWriter) finish(hasMore bool, nextCursor string) {
	// The trailer answers two separate questions: `truncated`/`dropped` describe
	// the display cut in this output, while `has_more` is the server's pagination
	// answer and is never rewritten here. A truncated body has no trustworthy
	// page cursor: the server cursor points after the page, which may include
	// rows this writer dropped. Leave next_cursor empty so the caller retries the
	// same segment with a smaller --limit instead of skipping rows; an intact
	// body passes the server cursor through verbatim.
	if o.truncated {
		nextCursor = ""
	}
	fmt.Fprintf(o.w, "truncated=%t\ndropped=%d\nhas_more=%t\nnext_cursor=%s\n",
		o.truncated, o.dropped, hasMore, nextCursor)
}

// cliRecord renders one line: `type=<kind>` then fixed-order key=value fields,
// tab separated. Values are cleaned (no newline/tab/ANSI) and clipped.
func cliRecord(kind string, pairs ...string) string {
	var b strings.Builder
	b.WriteString("type=")
	b.WriteString(kind)
	for i := 0; i+1 < len(pairs); i += 2 {
		b.WriteString("\t")
		b.WriteString(pairs[i])
		b.WriteString("=")
		b.WriteString(cliField(pairs[i+1]))
	}
	return b.String()
}

// cliRecordText is the same record with one long prose field. It keeps the
// fixed key=value shape but does not turn an instruction or a body into an
// 80-rune label.
func cliRecordText(kind, key, text string, pairs ...string) string {
	var b strings.Builder
	b.WriteString("type=")
	b.WriteString(kind)
	for i := 0; i+1 < len(pairs); i += 2 {
		b.WriteString("\t")
		b.WriteString(pairs[i])
		b.WriteString("=")
		b.WriteString(cliField(pairs[i+1]))
	}
	b.WriteString("\t")
	b.WriteString(key)
	b.WriteString("=")
	b.WriteString(cliLongField(text))
	return b.String()
}

// cliRecordProse is cliRecord with one long prose field at a chosen position:
// the values before it are clipped labels, the prose keeps cliLongField's
// 400-rune budget, and the values after it are labels again. The fixed field
// order of the record survives without forcing the prose to the end of the line.
func cliRecordProse(kind, key, prose string, before, after []string) string {
	var b strings.Builder
	b.WriteString("type=")
	b.WriteString(kind)
	writePairs := func(pairs []string) {
		for i := 0; i+1 < len(pairs); i += 2 {
			b.WriteString("\t")
			b.WriteString(pairs[i])
			b.WriteString("=")
			b.WriteString(cliField(pairs[i+1]))
		}
	}
	writePairs(before)
	b.WriteString("\t")
	b.WriteString(key)
	b.WriteString("=")
	b.WriteString(cliLongField(prose))
	writePairs(after)
	return b.String()
}

// cliField cleans one free-text value and clips it to cliFieldRunes runes
// (including the ellipsis).
func cliField(s string) string {
	return cliClipRunes(cliClean(s), cliFieldRunes)
}

// cliLongField is for prose the model must act on (message text, review notes,
// a fact body): longer than a label, still one line.
func cliLongField(s string) string {
	return cliClipRunes(cliClean(s), cliTextRunes)
}

// cliRefsText renders one compact refs value for the read rows: each wire ref
// becomes `<scheme>:<locator>` (file:/url:/artifact:), joined with commas in
// wire order. The joined value is cleaned item by item and clipped to
// cliRefsRunes; the bool reports whether that clip lost content so the caller
// can print refs_truncated=true. A refs list is citations the ledger has no
// bytes for, so it is printed as a reader-facing location list, never as raw
// JSON, and it is never filled in from pending_evidence/declared paths.
func cliRefsText(refs []model.Ref) (string, bool) {
	items := make([]string, 0, len(refs))
	for _, ref := range refs {
		items = append(items, cliClean(ref.Scheme+":"+ref.Locator))
	}
	joined := strings.Join(items, ",")
	return cliClipRunes(joined, cliRefsRunes), len([]rune(joined)) > cliRefsRunes
}

// cliClean makes a value safe for a one-line key=value record: no line breaks,
// no tabs, no other control bytes, no ANSI escape sequences.
func cliClean(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		c := s[i]
		if c == 0x1b {
			// Skip a CSI/OSC escape sequence; the CLI never emits ANSI itself,
			// but a ledger title may carry one copied from tool output.
			i++
			if i < len(s) && s[i] == '[' {
				i++
				for i < len(s) && (s[i] < 0x40 || s[i] > 0x7e) {
					i++
				}
				if i < len(s) {
					i++
				}
			}
			continue
		}
		if c == '\n' || c == '\r' || c == '\t' {
			b.WriteByte(' ')
			i++
			continue
		}
		if c < 0x20 || c == 0x7f {
			i++
			continue
		}
		b.WriteByte(c)
		i++
	}
	return strings.TrimSpace(b.String())
}

// cliClipRunes clips s to n runes inclusive of the ellipsis.
func cliClipRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	if n <= 1 {
		return string(r[:n])
	}
	return string(r[:n-1]) + "…"
}

func cliInt(n int) string     { return strconv.Itoa(n) }
func cliUint(n uint64) string { return strconv.FormatUint(n, 10) }
func cliBool(b bool) string   { return strconv.FormatBool(b) }

func cliTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format(time.RFC3339)
}

// cliPageQuery builds the shared read-page query values.
func cliPageQuery(values map[string]string, limit int) url.Values {
	q := url.Values{}
	for k, v := range values {
		if strings.TrimSpace(v) != "" {
			q.Set(k, v)
		}
	}
	if limit > 0 {
		q.Set("limit", cliInt(limit))
	}
	return q
}

// ---- board ----

type cliBoardResponse struct {
	board.View
	ProjectPaused    bool   `json:"project_paused"`
	ProjectPauseKind string `json:"project_pause_kind,omitempty"`
}

func cliBoard(args []string, stdout, stderr io.Writer, getenv func(string) string) int {
	fs, cfg := newCLIFlags("board")
	if ok, code := cliParse(fs, args, stdout, stderr); !ok {
		return code
	}
	conn, err := cfg.resolve(getenv)
	if err != nil {
		return cliConfigFail(stderr, err)
	}
	body, err := conn.get("/board", nil)
	if err != nil {
		return cliFail(stderr, err)
	}
	var resp cliBoardResponse
	if err := cliDecode(body, &resp); err != nil {
		return cliFail(stderr, err)
	}
	out := newCLIWriter(stdout, cliMaxBytes)
	renderBoard(out, &resp)
	out.finish(false, "")
	return 0
}

func renderBoard(out *cliWriter, resp *cliBoardResponse) {
	v := resp.View
	out.line(cliRecord("project",
		"paused", cliBool(resp.ProjectPaused),
		"pause_kind", resp.ProjectPauseKind,
		"generated_at", cliTime(v.GeneratedAt)))
	out.line(cliRecord("counts", "scope", "intents",
		"total", cliInt(v.Intents.Total),
		"pending", cliInt(v.Intents.Pending),
		"stopped", cliInt(v.Intents.Stopped),
		"running", cliInt(v.Intents.Running),
		"waiting", cliInt(v.Intents.Waiting),
		"done", cliInt(v.Intents.Done),
		"parked", cliInt(v.Intents.Parked)))
	out.line(cliRecord("counts", "scope", "facts",
		"total", cliInt(v.Facts.Total),
		"withdrawn", cliInt(v.Facts.Withdrawn),
		"with_evidence", cliInt(v.Facts.WithEvidence),
		"notes", cliInt(v.Facts.Notes)))
	out.line(cliRecord("counts", "scope", "runs",
		"total", cliInt(v.Runs.Total),
		"running", cliInt(v.Runs.Running),
		"done", cliInt(v.Runs.Done),
		"failed", cliInt(v.Runs.Failed),
		"canceled", cliInt(v.Runs.Canceled)))
	// Goal lists are capped at the server's top-N: open comes from the ledger
	// counters (total - met - closed), needs_review from the real stale-receipt
	// total, and closed is printed so the arithmetic can be checked. The lists
	// below keep their bounded rows; cliBoardLimits marks the cuts.
	out.line(cliRecord("counts", "scope", "goals",
		"total", cliInt(v.Goals.Total),
		"met", cliInt(v.Goals.Met),
		"closed", cliInt(v.Goals.Closed),
		"open", cliInt(cliGoalsOpenTotal(v.Goals)),
		"needs_review", cliInt(v.Goals.NeedsReviewTotal)))
	out.line(cliRecord("counts", "scope", "evidence", "total", cliInt(v.Evidence)))
	out.line(cliRecord("counts", "scope", "playbooks",
		"total", cliInt(v.Playbooks.Total),
		"confirmed", cliInt(v.Playbooks.Confirmed),
		"candidates", cliInt(v.Playbooks.Candidates)))
	out.line(cliRecord("counts", "scope", "redispatch",
		"directions", cliInt(v.Redispatch.Directions),
		"extra_attempts", cliInt(v.Redispatch.Total)))
	// The bounded readings sit between the ledger counts and the lists: a
	// reader sees how full the project is, who is on the same recorded entity,
	// which live sessions need a look, how the last counted round moved, and
	// which lists the server cut to its top-N before reading any list row.
	renderBoardReadings(out, v)
	// The goal statement is the anchor a cold-loaded commander has to see; the
	// count alone cannot say what "done" means.
	for _, g := range v.Goals.Open {
		out.line(cliRecordText("goal", "statement", g.Statement,
			"state", "open",
			"id", g.ID,
			"start", g.Start))
	}
	for _, g := range v.Goals.NeedsReview {
		out.line(cliRecordText("goal", "statement", g.Statement,
			"state", "needs_review",
			"id", g.ID,
			"changed_facts", strings.Join(g.ChangedFacts, ",")))
	}
	if v.Intents.Parked > 0 {
		out.line(cliRecord("notice", "text",
			fmt.Sprintf("parked=%d：board 只给计数；意图 id 用 /api/intents?status=parked", v.Intents.Parked)))
	}
	for _, it := range v.Open {
		pairs := []string{"status", "open",
			"id", it.ID,
			"title", it.Title,
			"attempts", cliInt(it.Attempts)}
		if it.CreatedBy != "" {
			pairs = append(pairs, "created_by_participant_id", it.CreatedBy)
		}
		out.line(cliRecord("intent", pairs...))
	}
	for _, it := range v.Stopped {
		pairs := []string{"status", "stopped",
			"id", it.ID,
			"title", it.Title,
			"attempts", cliInt(it.Attempts)}
		if it.CreatedBy != "" {
			pairs = append(pairs, "created_by_participant_id", it.CreatedBy)
		}
		out.line(cliRecord("intent", pairs...))
	}
	for _, it := range v.Waiting {
		pairs := []string{"status", "waiting",
			"id", it.ID,
			"title", it.Title,
			"attempts", cliInt(it.Attempts),
			"profile", it.Profile,
			"tier", it.Tier}
		if it.CreatedBy != "" {
			pairs = append(pairs, "created_by_participant_id", it.CreatedBy)
		}
		out.line(cliRecord("intent", pairs...))
	}
	// The frontier is the dispatch view: an open direction whose premise was
	// withdrawn is dead work, not pending work. The row also carries how the
	// previous attempt ended, how many facts it declared, and the latest
	// evaluator verdict: an unjudged direction omits eval_pass (absent is not
	// "failed"), and a cross-target premise is named without blocking dispatch.
	for _, f := range v.Frontier {
		pairs := []string{
			"id", f.ID,
			"title", f.Title,
			"status", f.Status,
			"ready", cliBool(f.Ready),
			"prerequisites", cliInt(f.Prerequisites),
			"no_premise", cliBool(f.NoPremise),
			"blocked", strings.Join(f.Blocked, ","),
			"premise_changed", strings.Join(f.PremiseChanged, ","),
			"premise_out_of_scope", strings.Join(f.PremiseOutOfScope, ","),
		}
		if f.EvalPass != nil {
			pairs = append(pairs, "eval_pass", cliBool(*f.EvalPass))
		}
		pairs = append(pairs,
			"eval_reason", f.EvalReason,
			"last_stop", f.LastStop,
			"declared", cliInt(f.Declared))
		if f.CreatedBy != "" {
			pairs = append(pairs, "created_by_participant_id", f.CreatedBy)
		}
		out.line(cliRecord("frontier", pairs...))
	}
	// Done titles only: the ledger has no detail row for them in the board.
	for _, title := range v.Done {
		out.line(cliRecord("done", "title", title))
	}
	for _, it := range v.Running {
		pairs := []string{"status", "running",
			"id", it.ID,
			"title", it.Title,
			"attempts", cliInt(it.Attempts),
			"latest_fact", it.LatestFactID}
		if it.CreatedBy != "" {
			pairs = append(pairs, "created_by_participant_id", it.CreatedBy)
		}
		out.line(cliRecord("intent", pairs...))
		if it.Pulse != nil {
			out.line(cliRecord("pulse",
				"intent", it.ID,
				"idle_seconds", cliInt(it.Pulse.IdleSeconds),
				"events", cliInt(it.Pulse.Events),
				"declared_facts", cliInt(it.Pulse.DeclaredFacts),
				"tool_failures", cliInt(it.Pulse.ToolFailures),
				"last_kind", it.Pulse.LastKind,
				"last_tool", it.Pulse.LastTool,
				"last_text", it.Pulse.LastText,
				"open_tools", cliInt(it.Pulse.OpenTools),
				"session_activity", it.Pulse.SessionActivity))
		}
	}
	for _, it := range v.RecentFindings {
		out.line(cliRecord("fact",
			"id", it.ID,
			"kind", it.Kind,
			"origin", it.Origin,
			"evidence", cliInt(it.Evidence),
			"intent", it.IntentID,
			"title", it.Title))
	}
	for _, it := range v.RecentNotes {
		out.line(cliRecord("note",
			"id", it.ID,
			"intent", it.IntentID,
			"title", it.Title,
			"tags", strings.Join(it.Tags, ",")))
	}
}

// renderBoardReadings prints the board's bounded readings before its lists:
// concurrency capacity, cross-direction coordination, session-health attention,
// the last counted round's progress counters, and one limits row for every list
// the server cut to its top-N. A limits row is the server's bound, not this
// writer's display truncation: truncated/dropped in the trailer stay separate.
func renderBoardReadings(out *cliWriter, v board.View) {
	// Capacity.Free is nil when the project is uncapped: the field is omitted
	// rather than printed as 0 or an empty value that could read as "no slot".
	if c := v.Capacity; c != nil {
		pairs := []string{"limit", cliInt(c.Limit), "running", cliInt(c.Running)}
		if c.Free != nil {
			pairs = append(pairs, "free", cliInt(*c.Free))
		}
		out.line(cliRecord("capacity", pairs...))
	}
	if c := v.Coordination; c != nil {
		out.line(cliRecord("coordination",
			"entities", cliInt(len(c.Entities)),
			"entity_total", cliInt(c.EntityTotal),
			"unreconciled", cliInt(len(c.Unreconciled)),
			"unreconciled_total", cliInt(c.UnreconciledTotal),
			"running_without_entity", cliInt(c.RunningWithoutEntityCount)))
		for _, e := range c.Entities {
			out.line(cliRecord("coordination_entity",
				"entity", e.EntityRef,
				"running", cliInt(e.Running),
				"intents", strings.Join(e.RunningIntents, ","),
				"facts", cliInt(e.Facts)))
		}
	}
	for _, a := range v.RunAttention {
		out.line(cliRecordText("run_attention", "detail", a.Detail,
			"run", a.Run,
			"intent", a.IntentID,
			"reasons", strings.Join(a.Reasons, ",")))
	}
	if p := v.Progress; p != nil {
		at := ""
		if p.At != nil {
			at = cliTime(*p.At)
		}
		out.line(cliRecord("progress",
			"activity", cliInt(p.Activity),
			"knowledge", cliInt(p.Knowledge),
			"acceptance", cliInt(p.Acceptance),
			"at", at))
	}
	for _, l := range cliBoardLimits(v) {
		out.line(cliRecord("limits",
			"list", l.list,
			"shown", cliInt(l.shown),
			"total", cliInt(l.total),
			"cut", "true"))
	}
}

// cliBoardLimit is one server-side cut list: the rows in the view versus the
// ledger total. Only shown < total is emitted, so an uncut list has no limits
// row and the reader never mistakes the bound for a display truncation.
type cliBoardLimit struct {
	list         string
	shown, total int
}

// cliBoardLimits derives the cut lists from the same counts the board prints
// (open = pending - stopped; findings = all facts - notes), so a limits total
// can never disagree with a counts row. Goals derive their open total the same
// way (total - met - closed) and their needs_review total from the ledger-wide
// count, because both goal lists are capped at the server's top-N.
// A limits list name is the prompt digest's list name: goals.open and
// goals.needs_review, never the bare open (which is the intent list).
func cliBoardLimits(v board.View) []cliBoardLimit {
	openTotal := v.Intents.Pending - v.Intents.Stopped
	if openTotal < 0 {
		openTotal = 0
	}
	findingsTotal := v.Facts.Total - v.Facts.Notes
	if findingsTotal < 0 {
		findingsTotal = 0
	}
	all := []cliBoardLimit{
		{"open", len(v.Open), openTotal},
		{"stopped", len(v.Stopped), v.Intents.Stopped},
		{"waiting", len(v.Waiting), v.Intents.Waiting},
		{"running", len(v.Running), v.Intents.Running},
		{"done", len(v.Done), v.Intents.Done},
		{"frontier", len(v.Frontier), v.Intents.Pending},
		{"findings", len(v.RecentFindings), findingsTotal},
		{"notes", len(v.RecentNotes), v.Facts.Notes},
		{"goals.open", len(v.Goals.Open), cliGoalsOpenTotal(v.Goals)},
		{"goals.needs_review", len(v.Goals.NeedsReview), v.Goals.NeedsReviewTotal},
	}
	out := make([]cliBoardLimit, 0, len(all))
	for _, l := range all {
		if l.shown < l.total {
			out = append(out, l)
		}
	}
	return out
}

// cliGoalsOpenTotal derives the ledger-wide count of open goals from the same
// counters the digest uses: total - met - closed. Neither goal list is the
// ledger count, because both are capped at the server's top-N. A negative
// derived value cannot describe a real ledger, so it clamps to zero instead of
// printing a negative count.
func cliGoalsOpenTotal(g board.GoalStats) int {
	n := g.Total - g.Met - g.Closed
	if n < 0 {
		return 0
	}
	return n
}

// ---- focus ----

func cliFocus(args []string, stdout, stderr io.Writer, getenv func(string) string) int {
	fs, cfg := newCLIFlags("focus")
	intent := fs.String("intent", "", "意图 id（缺省取 $SAKER_SELF）")
	layer := fs.String("layer", "", "focus|hot|warm|cold（缺省 focus = 热层+温层；cold 为冷层续读）")
	cursor := fs.String("cursor", "", "上一页返回的 next_cursor（原样透传）")
	limit := fs.Int("limit", 0, "每页条数（0 = CLI 默认页大小）")
	if ok, code := cliParse(fs, args, stdout, stderr); !ok {
		return code
	}
	if *limit < 0 {
		return cliInvalid(stderr, "--limit 必须是非负整数")
	}
	intentID := strings.TrimSpace(*intent)
	if intentID == "" {
		intentID = strings.TrimSpace(getenv("SAKER_SELF"))
	}
	if intentID == "" {
		return cliInvalid(stderr, "--intent 必填（或设置 SAKER_SELF）")
	}
	layerName := strings.TrimSpace(*layer)
	// "focus" is the task's default bounded layer (hot + warm); omitted and
	// focus are the same request. cold is the explicit continuation.
	switch layerName {
	case "", "focus", "hot", "warm", "cold":
	default:
		return cliInvalid(stderr, "--layer 只能是 focus/hot/warm/cold")
	}
	conn, err := cfg.resolve(getenv)
	if err != nil {
		return cliConfigFail(stderr, err)
	}
	if *limit == 0 {
		*limit = cliDefaultRows
	}
	q := cliPageQuery(map[string]string{"intent": intentID, "layer": layerName, "cursor": *cursor}, *limit)
	body, err := conn.get("/focus", q)
	if err != nil {
		return cliFail(stderr, err)
	}
	var page retrieval.FocusPage
	if err := cliDecode(body, &page); err != nil {
		return cliFail(stderr, err)
	}
	out := newCLIWriter(stdout, cliMaxBytes)
	renderFocus(out, &page, true)
	out.finish(page.HasMore, page.NextCursor)
	return 0
}

// renderFocus renders the focus counts and rows. pageRow appends the
// `focus_page` summary: `saker focus` prints it, while `wake` omits it because
// the digest's trailer already carries the focus page's has_more/next_cursor and
// a second cursor in the body could contradict a later display cut.
func renderFocus(out *cliWriter, page *retrieval.FocusPage, pageRow bool) {
	// The counts line names the frozen snapshot (epoch/seq) the page was read
	// at, so a reader can tell two pages of one projection from a projection
	// that moved between reads.
	out.line(cliRecord("counts", "scope", "focus",
		"intent", page.Intent,
		"layer", page.Layer,
		"hot", cliInt(page.Hot),
		"warm", cliInt(page.Warm),
		"cold", cliInt(page.Cold),
		"total", cliInt(page.Total),
		"epoch", page.Version.Epoch,
		"seq", cliUint(page.Version.Seq)))
	for _, f := range page.Facts {
		out.line(cliFocusFactRecord(f))
	}
	if !pageRow {
		return
	}
	// Print the page cursor only after the rows. A cursor printed before a
	// clipped body would let the caller jump past the rows this writer dropped;
	// when anything was clipped, the trailer reports truncated/dropped and leaves
	// next_cursor empty while has_more keeps the server's answer, so the caller
	// retries the same segment with a smaller --limit. The row's own cursor must
	// obey the same rule once the writer has dropped rows.
	cursor := page.NextCursor
	if out.truncated {
		cursor = ""
	}
	out.line(cliRecord("focus_page",
		"intent", page.Intent,
		"has_more", cliBool(page.HasMore),
		"next_cursor", cursor,
		"total", cliInt(page.Total)))
}

// cliFocusFactRecord renders one focus row. A visible row carries its assertion
// summary layer (claim version, record version, title, summary, scope and
// times); a withheld row carries only identity, state, heat and reasons plus why
// the content is absent, so a withheld row cannot be read as an empty fact.
// claim_version is the assertion version and is omitted when unknown (0), never
// printed as 0. record_version is the snapshot row's record/row revision and is
// omitted when the projection has no version for it. applies_to and the times
// are omitted when absent; summary_truncated appears only when the summary was
// actually clipped (by the projection or by this row's defensive 400-rune
// budget; the Focus projection itself clips to FocusSummaryRunes=240).
func cliFocusFactRecord(f retrieval.FocusFact) string {
	base := []string{
		"scope", "focus",
		"id", f.ID,
		"kind", f.Kind,
		"withdrawn", cliBool(f.Withdrawn),
		"missing", cliBool(f.Missing),
		"temperature", f.Temperature,
		"reasons", strings.Join(f.Reasons, ","),
	}
	if f.Withheld != nil {
		base = append(base,
			"withheld", "true",
			"withheld_reason", f.Withheld.Reason,
			"withheld_note", f.Withheld.Note)
		return cliRecord("fact", base...)
	}
	before := base
	if f.ClaimVersion != 0 {
		before = append(before, "claim_version", cliUint(f.ClaimVersion))
	}
	if f.RecordVersion != nil {
		before = append(before, "record_version", cliUint(*f.RecordVersion))
	}
	before = append(before, "title", f.Title)
	var after []string
	if f.SummaryTruncated || len([]rune(cliClean(f.Summary))) > cliTextRunes {
		after = append(after, "summary_truncated", "true")
	}
	if f.AppliesTo != nil {
		after = append(after, "applies_to", f.AppliesTo.Label())
	}
	if f.ObservedAt != nil {
		after = append(after, "observed_at", cliTime(*f.ObservedAt))
	}
	if f.EffectiveAt != nil {
		after = append(after, "effective_at", cliTime(*f.EffectiveAt))
	}
	return cliRecordProse("fact", "summary", f.Summary, before, after)
}

// ---- facts ----

func cliFacts(args []string, stdout, stderr io.Writer, getenv func(string) string) int {
	fs, cfg := newCLIFlags("facts")
	ids := fs.String("ids", "", "按 id 读取：f_1,f_2")
	query := fs.String("q", "", "关键词")
	kind := fs.String("kind", "", "事实类型")
	intent := fs.String("intent", "", "来源意图 id")
	cursor := fs.String("cursor", "", "上一页返回的 next_cursor（原样透传）")
	limit := fs.Int("limit", 0, "每页条数（0 = CLI 默认页大小）")
	docOffset := fs.Int("doc-offset", 0, "单个 id 的正文起始字节偏移（非负整数）")
	docLimit := fs.Int("doc-limit", 0, "单个 id 本次返回正文字节上限（0 = 按页面预算自动）")
	evidenceOffset := fs.Int("evidence-offset", 0, "单个 id 的证据 id 起始下标（非负整数）")
	evidenceLimit := fs.Int("evidence-limit", 0, "单个 id 本次返回证据 id 个数上限（0 = 按页面预算自动）")
	claimVersion := fs.String("claim-version", "", "按断言版本读取历史事实（从 1 开始；只允许单个 --ids；与 --record-version 互斥）")
	recordVersion := fs.String("record-version", "", "按记录版本读取历史事实（从 1 开始；只允许单个 --ids；与 --claim-version 互斥）")
	if ok, code := cliParse(fs, args, stdout, stderr); !ok {
		return code
	}
	if *limit < 0 {
		return cliInvalid(stderr, "--limit 必须是非负整数")
	}
	if *docOffset < 0 || *docLimit < 0 || *evidenceOffset < 0 || *evidenceLimit < 0 {
		return cliInvalid(stderr, "--doc-offset/--doc-limit/--evidence-offset/--evidence-limit 必须是非负整数")
	}
	if *limit == 0 {
		*limit = cliDefaultRows
	}

	var factIDs []string
	for _, id := range strings.Split(*ids, ",") {
		if id = strings.TrimSpace(id); id != "" {
			factIDs = append(factIDs, id)
		}
	}
	docMode, evidenceMode := false, false
	claimSet, recordSet := false, false
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "doc-offset", "doc-limit":
			docMode = true
		case "evidence-offset", "evidence-limit":
			evidenceMode = true
		case "claim-version":
			claimSet = true
		case "record-version":
			recordSet = true
		}
	})
	var wantClaim, wantRecord *uint64
	if claimSet && recordSet {
		return cliInvalid(stderr, "--claim-version 与 --record-version 互斥，只能给一个")
	}
	parseVersion := func(name, raw string) (*uint64, error) {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			return nil, fmt.Errorf("%s 必须是从 1 开始的整数（空值无效）", name)
		}
		v, parseErr := strconv.ParseUint(raw, 10, 64)
		if parseErr != nil || v == 0 {
			return nil, fmt.Errorf("%s 必须是从 1 开始的整数（得到 %q）", name, raw)
		}
		return &v, nil
	}
	if claimSet {
		v, err := parseVersion("--claim-version", *claimVersion)
		if err != nil {
			return cliInvalid(stderr, err.Error())
		}
		wantClaim = v
	}
	if recordSet {
		v, err := parseVersion("--record-version", *recordVersion)
		if err != nil {
			return cliInvalid(stderr, err.Error())
		}
		wantRecord = v
	}
	if docMode || evidenceMode {
		if len(factIDs) != 1 {
			return cliInvalid(stderr, "doc-offset/doc-limit/evidence-offset/evidence-limit 只能与恰好一个 --ids 一起使用；多个 id 请逐个读取，单条记录不能靠拆 ids 解决")
		}
	}
	if wantClaim != nil || wantRecord != nil {
		if len(factIDs) != 1 {
			return cliInvalid(stderr, "claim-version/record-version 只能与恰好一个 --ids 一起使用；多个 id 请逐个读取")
		}
	}
	conn, err := cfg.resolve(getenv)
	if err != nil {
		return cliConfigFail(stderr, err)
	}
	out := newCLIWriter(stdout, cliMaxBytes)

	if len(factIDs) > 0 {
		// The list endpoint cannot filter by id; one depth read per id is the
		// honest shape and keeps the total request count visible to the model.
		// The batch is atomic: any id that fails aborts the whole read with the
		// failing id in the error, and no partial rows are printed. A caller
		// that wants partial results reads the ids one at a time.
		facts := make([]cliFactState, 0, len(factIDs))
		recordVersions := make(map[string]uint64, len(factIDs))
		evidenceByID := make(map[string]model.Evidence)
		var versionInfo *factVersionInfo
		for _, id := range factIDs {
			query := url.Values{}
			if wantClaim != nil {
				query.Set("claim_version", strconv.FormatUint(*wantClaim, 10))
			}
			if wantRecord != nil {
				query.Set("record_version", strconv.FormatUint(*wantRecord, 10))
			}
			body, err := conn.get("/facts/"+url.PathEscape(id), query)
			if err != nil {
				return cliFail(stderr, fmt.Errorf("读取事实 %s 失败：%w", id, err))
			}
			var one struct {
				Fact     cliFact          `json:"fact"`
				Evidence []model.Evidence `json:"evidence"`
				// /api/facts/{id}'s top-level version is the current record
				// version, not the assertion's claim_version and not the
				// snapshot version. Keep it separate so both labels can be
				// printed without conflating the two counters.
				Version                *uint64 `json:"version"`
				RecordVersion          *uint64 `json:"record_version"`
				ClaimVersion           *uint64 `json:"claim_version"`
				CurrentRecordVersion   *uint64 `json:"current_record_version"`
				CurrentClaimVersion    *uint64 `json:"current_claim_version"`
				Historical             *bool   `json:"historical"`
				Selection              string  `json:"selection"`
				ClaimHash              string  `json:"claim_hash"`
				RequestedClaimVersion  *uint64 `json:"requested_claim_version"`
				RequestedRecordVersion *uint64 `json:"requested_record_version"`
			}
			if err := cliDecode(body, &one); err != nil {
				return cliFail(stderr, fmt.Errorf("读取事实 %s 失败：%w", id, err))
			}
			facts = append(facts, one.Fact.state())
			recordVersion := one.RecordVersion
			if recordVersion == nil {
				recordVersion = one.Version
			}
			if recordVersion != nil {
				recordVersions[one.Fact.ID] = *recordVersion
			}
			if wantClaim != nil || wantRecord != nil {
				if one.Selection == "" || one.Historical == nil || one.RecordVersion == nil || one.ClaimVersion == nil ||
					one.CurrentRecordVersion == nil || one.CurrentClaimVersion == nil {
					return cliFail(stderr, fmt.Errorf("读取事实 %s 失败：服务端没有返回版本选择信息（selection/historical/current versions）", id))
				}
				versionInfo = &factVersionInfo{
					FactID:                 one.Fact.ID,
					Historical:             *one.Historical,
					Selection:              one.Selection,
					ClaimVersion:           *one.ClaimVersion,
					RecordVersion:          *one.RecordVersion,
					CurrentClaimVersion:    *one.CurrentClaimVersion,
					CurrentRecordVersion:   *one.CurrentRecordVersion,
					ClaimHash:              one.ClaimHash,
					RequestedClaimVersion:  one.RequestedClaimVersion,
					RequestedRecordVersion: one.RequestedRecordVersion,
				}
			}
			for _, ev := range one.Evidence {
				evidenceByID[ev.ID] = ev
			}
		}
		versionRow := ""
		if versionInfo != nil {
			versionRow = factVersionRecord(*versionInfo)
		}
		renderFactDetails(out, facts, recordVersions, evidenceByID, factDetailOptions{
			docOffset:      *docOffset,
			docLimit:       *docLimit,
			evidenceOffset: *evidenceOffset,
			evidenceLimit:  *evidenceLimit,
			docMode:        docMode,
			evidenceMode:   evidenceMode,
			versionRow:     versionRow,
		})
		out.finish(false, "")
		return 0
	}

	q := cliPageQuery(map[string]string{
		"q": *query, "kind": *kind, "intent": *intent, "cursor": *cursor,
	}, *limit)
	body, err := conn.get("/facts", q)
	if err != nil {
		return cliFail(stderr, err)
	}
	var wire cliFactsPage
	if err := cliDecode(body, &wire); err != nil {
		return cliFail(stderr, err)
	}
	renderFacts(out, &wire, *query, *kind, *intent)
	out.finish(wire.HasMore, wire.NextCursor)
	return 0
}

// cliFact decodes both the current read projection (derived evidence and
// provenance fields, no pending_evidence) and the older wire shape that only
// carried the raw model.Fact fields and pending_evidence path set. It is only
// the decode shape; state reconstructs the stored-shape Fact the renderers
// work on.
//
// The wire-derived state fields are pointers on purpose: a current projection
// carries `withdrawn`, `confidence_state` and `proof_state` even when the row
// omits the stored fields they were derived from (a factView row has no
// `retracted_at`, a declared observed/dynamic row has no source), while old
// wire omits them and only has `retracted_at`/`confidence_source`/
// `proof_source`. Pointers keep "absent" distinct from false/empty, so the
// renderer prefers the wire value when it is present and falls back to the
// model-derived value only for old wire. Decoding the wire value is what keeps
// the facts list and detail from contradicting each other (P0-2).
type cliFact struct {
	model.Fact
	Evidence              int      `json:"evidence"`
	DeclaredEvidence      int      `json:"declared_evidence,omitempty"`
	DeclaredEvidencePaths []string `json:"declared_evidence_paths,omitempty"`
	EvidenceIncomplete    bool     `json:"evidence_incomplete,omitempty"`
	EvidenceNote          string   `json:"evidence_note,omitempty"`
	WithdrawnWire         *bool    `json:"withdrawn,omitempty"`
	ConfidenceStateWire   *string  `json:"confidence_state,omitempty"`
	ProofStateWire        *string  `json:"proof_state,omitempty"`
}

// cliFactState is one fact row as the renderers print it: the stored-shape Fact
// reconstructed from the read projection, plus the wire-derived read state. It
// overrides the three derived accessors so a value the wire carried always
// wins over the model derivation, while old wire rows fall through to the model
// derivation. The stored fields are never rewritten: withdrawn_at still comes
// only from a real retracted_at, never synthesized from a derived bit.
type cliFactState struct {
	model.Fact
	wireWithdrawn       *bool
	wireConfidenceState *string
	wireProofState      *string
}

// Withdrawn prefers the wire's derived withdrawal bit and falls back to the
// stored retraction fields on old wire.
func (f cliFactState) Withdrawn() bool {
	if f.wireWithdrawn != nil {
		return *f.wireWithdrawn
	}
	return f.Fact.Withdrawn()
}

// ConfidenceState prefers the wire's derived provenance class and falls back to
// the model derivation on old wire.
func (f cliFactState) ConfidenceState() string {
	if f.wireConfidenceState != nil {
		return *f.wireConfidenceState
	}
	return f.Fact.ConfidenceState()
}

// ProofState prefers the wire's derived provenance class and falls back to the
// model derivation on old wire.
func (f cliFactState) ProofState() string {
	if f.wireProofState != nil {
		return *f.wireProofState
	}
	return f.Fact.ProofState()
}

// state resolves one decoded wire row into the renderer's fact state. A
// current projection's declared_evidence_paths are the full declared set, so
// placing them in PendingEvidence yields the same registered/declared/
// incomplete readout the old raw pending_evidence shape produced. A truncated
// path list (context survey only, not this CLI) is never passed here.
func (f cliFact) state() cliFactState {
	out := cliFactState{
		Fact:                f.Fact,
		wireWithdrawn:       f.WithdrawnWire,
		wireConfidenceState: f.ConfidenceStateWire,
		wireProofState:      f.ProofStateWire,
	}
	if out.Fact.Withheld == nil && len(out.Fact.PendingEvidence) == 0 &&
		(f.EvidenceIncomplete || f.DeclaredEvidence > 0 || len(f.DeclaredEvidencePaths) > 0) {
		out.Fact.PendingEvidence = append([]string(nil), f.DeclaredEvidencePaths...)
	}
	return out
}

// cliFactsPage shadows FactPage.Facts so the wire projection decodes through
// cliFact, while the page envelope/cursor fields are promoted unchanged.
type cliFactsPage struct {
	retrieval.FactPage
	Facts []cliFact `json:"facts"`
}

// renderFacts prints the facts page header first — even for a zero-result query,
// so "the page was read and matched nothing" cannot look like a failed read —
// then one row per fact. The header echoes the filters and the snapshot
// epoch/seq the rows were read at. A row's summary is clipped to cliFieldRunes
// like every label; summary_truncated appears only when that clip actually
// happened (an exactly-80-rune summary or a short one ending in "…" is not
// marked). A withheld fact keeps its withheld identity record and gains no
// summary, refs or evidence fields. evidence is the registered evidence count.
// When the row retains a full declared original path set without confirmed
// complete preservation, declared_evidence=N (the whole declared count, not a
// pending count), evidence_incomplete=true and a plain-language evidence_note
// appear; the declared paths themselves stay out of the list. An evidence=0 row
// with declared_evidence>0 is not "no evidence", and the reader is never told
// that N-M paths are unregistered (the ledger does not record which).
// confidence_state/proof_state expose the provenance class of the raw values:
// explicit declaration, old compatibility default (legacy_unrecorded), or not
// recorded. proof is the raw value and is never defaulted to dynamic. The
// three derived values come from the wire projection when it carries them (the
// list row has no retracted_at/source to recompute from); old wire without them
// falls back to the model derivation, so list and detail print the same state.
//
// When the row carries refs (citations the ledger has no registered original
// for: a missing file, a URL or an artifact), refs_count=N and a compact
// refs=file:...,url:...,artifact:... list are appended after the summary
// fields; a clipped list adds refs_truncated=true. Withheld rows never carry
// refs, and pending/declared paths are never printed as refs.
func renderFacts(out *cliWriter, page *cliFactsPage, q, kind, intent string) {
	out.line(cliRecord("page",
		"scope", "facts",
		"q", q,
		"kind", kind,
		"intent", intent,
		"total", cliInt(page.Total),
		"epoch", page.Version.Epoch,
		"seq", cliUint(page.Version.Seq)))
	for _, wire := range page.Facts {
		f := wire.state()
		if f.Withheld != nil {
			out.line(factWithheldRecord(f))
			continue
		}
		evidence := f.EvidenceReadout()
		pairs := []string{
			"id", f.ID,
			"kind", f.Kind,
			"withdrawn", cliBool(f.Withdrawn()),
			"intent", f.IntentID,
			"origin", f.Origin,
			"declared_confidence", f.DeclaredConfidence,
			"confidence_state", f.ConfidenceState(),
			"proof", f.Proof,
			"proof_state", f.ProofState(),
			"evidence", cliInt(evidence.Evidence),
		}
		if evidence.EvidenceIncomplete {
			pairs = append(pairs,
				"declared_evidence", cliInt(evidence.DeclaredEvidence),
				"evidence_incomplete", "true")
			if evidence.EvidenceNote != "" {
				pairs = append(pairs, "evidence_note", evidence.EvidenceNote)
			}
		}
		pairs = append(pairs,
			"claim_version", cliUint(f.ClaimVersion),
			"title", f.Title,
			"summary", f.Summary,
		)
		if len([]rune(cliClean(f.Summary))) > cliFieldRunes {
			pairs = append(pairs, "summary_truncated", "true")
		}
		if len(f.Refs) > 0 {
			refsText, refsTruncated := cliRefsText(f.Refs)
			pairs = append(pairs, "refs_count", cliInt(len(f.Refs)))
			var after []string
			if refsTruncated {
				after = append(after, "refs_truncated", "true")
			}
			out.line(cliRecordProse("fact", "refs", refsText, pairs, after))
			continue
		}
		out.line(cliRecord("fact", pairs...))
	}
}

// ---- playbooks ----

// cliPlaybooks is the read-only knowledge surface. It has two list views and
// one detail view:
//
//   - --id reads one stored tactic by id, including its body and source facts;
//     the body is windowed so a long document can be read in full;
//   - --intent uses the project's experience recall (/api/experience), ranking
//     the recallable candidates for that direction;
//   - no --intent reads the whole project knowledge table (/api/playbooks),
//     with the table's q/tag/status/archived filters.
//
// The two list views answer different questions and must not be silently
// mixed: tag/status/archived belong to the table, while intent is a recall
// context. Detail mode rejects list flags too, so a caller cannot believe a
// list filter narrowed an id read.
func cliPlaybooks(args []string, stdout, stderr io.Writer, getenv func(string) string) int {
	fs, cfg := newCLIFlags("playbooks")
	id := fs.String("id", "", "按 id 读取一条战场知识详情及正文")
	intent := fs.String("intent", "", "按该意图召回/排序候选（不带时读取完整知识表）")
	q := fs.String("q", "", "关键词过滤")
	tag := fs.String("tag", "", "标签过滤（仅知识表模式）")
	status := fs.String("status", "", "状态过滤：confirmed/candidate/retired（仅知识表模式）")
	archived := fs.String("archived", "", "归档过滤：exclude/include/only（仅知识表模式；缺省 exclude）")
	cursor := fs.String("cursor", "", "上一页返回的 next_cursor（原样透传）")
	limit := fs.Int("limit", 0, "每页条数（0 = CLI 默认页大小；仅列表模式）")
	docOffset := fs.Int("doc-offset", 0, "单个 id 的正文起始字节偏移（非负整数；仅与 --id 一起用）")
	docLimit := fs.Int("doc-limit", 0, "单个 id 本次返回正文字节上限（0 = 按页面预算自动；仅与 --id 一起用）")
	if ok, code := cliParse(fs, args, stdout, stderr); !ok {
		return code
	}
	if *limit < 0 {
		return cliInvalid(stderr, "--limit 必须是非负整数")
	}
	if *docOffset < 0 || *docLimit < 0 {
		return cliInvalid(stderr, "--doc-offset/--doc-limit 必须是非负整数")
	}
	seen := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { seen[f.Name] = true })
	idValue := strings.TrimSpace(*id)
	intentValue := strings.TrimSpace(*intent)
	qValue := strings.TrimSpace(*q)
	tagValue := strings.TrimSpace(*tag)
	statusValue := strings.TrimSpace(*status)
	archivedValue := strings.TrimSpace(*archived)
	cursorValue := strings.TrimSpace(*cursor)
	if seen["id"] && idValue == "" {
		return cliInvalid(stderr, "--id 不能为空")
	}
	if idValue != "" {
		for _, name := range []string{"intent", "q", "tag", "status", "archived", "limit", "cursor"} {
			if seen[name] {
				return cliInvalid(stderr, fmt.Sprintf("--id 读取详情时不能同时给列表参数（冲突：--%s）", name))
			}
		}
	} else {
		if seen["doc-offset"] || seen["doc-limit"] {
			return cliInvalid(stderr, "--doc-offset/--doc-limit 只能与 --id 一起使用")
		}
		if intentValue != "" {
			if tagValue != "" || statusValue != "" || archivedValue != "" {
				return cliInvalid(stderr, "--intent 召回模式不使用 --tag/--status/--archived；去掉 --intent 读知识表")
			}
		} else {
			if archivedValue == "" {
				archivedValue = "exclude"
			}
			switch archivedValue {
			case "exclude", "include", "only":
			default:
				return cliInvalid(stderr, "--archived 只能是 exclude/include/only")
			}
			switch statusValue {
			case "", "confirmed", "candidate", "retired":
			default:
				return cliInvalid(stderr, "--status 只能是 confirmed/candidate/retired")
			}
		}
	}

	conn, err := cfg.resolve(getenv)
	if err != nil {
		return cliConfigFail(stderr, err)
	}
	if idValue != "" {
		// The detail read carries the body and source metadata, not the
		// structured pattern or append-only confirmation/curation history.
		body, err := conn.get("/playbooks/"+url.PathEscape(idValue), url.Values{"projection": {"read"}})
		if err != nil {
			return cliFail(stderr, fmt.Errorf("读取打法 %s 失败：%w", idValue, err))
		}
		var p model.Playbook
		if err := cliDecode(body, &p); err != nil {
			return cliFail(stderr, fmt.Errorf("解析打法 %s 失败：%w", idValue, err))
		}
		out := newCLIWriter(stdout, cliMaxBytes)
		for _, row := range planPlaybookDetail(p, *docOffset, *docLimit, out.maxBody) {
			out.line(row)
		}
		out.finish(false, "")
		return 0
	}
	if *limit == 0 {
		*limit = cliDefaultRows
	}
	if intentValue != "" {
		query := cliPageQuery(map[string]string{
			"intent":     intentValue,
			"q":          qValue,
			"cursor":     cursorValue,
			"projection": "index",
		}, *limit)
		body, err := conn.get("/experience", query)
		if err != nil {
			return cliFail(stderr, err)
		}
		var page retrieval.ExperiencePage
		if err := cliDecode(body, &page); err != nil {
			return cliFail(stderr, err)
		}
		out := newCLIWriter(stdout, cliMaxBytes)
		renderPlaybookRecallPage(out, &page, intentValue, qValue)
		out.finish(page.HasMore, page.NextCursor)
		return 0
	}
	query := cliPageQuery(map[string]string{
		"q":          qValue,
		"tag":        tagValue,
		"status":     statusValue,
		"archived":   archivedValue,
		"cursor":     cursorValue,
		"projection": "index",
	}, *limit)
	body, err := conn.get("/playbooks", query)
	if err != nil {
		return cliFail(stderr, err)
	}
	var page retrieval.PlaybookPage
	if err := cliDecode(body, &page); err != nil {
		return cliFail(stderr, err)
	}
	out := newCLIWriter(stdout, cliMaxBytes)
	renderPlaybookTablePage(out, &page, qValue, tagValue, statusValue, archivedValue)
	out.finish(page.HasMore, page.NextCursor)
	return 0
}

// ---- changes ----

func cliChanges(args []string, stdout, stderr io.Writer, getenv func(string) string) int {
	fs, cfg := newCLIFlags("changes")
	since := fs.String("since", "", "只看该 watermark 之后的变更（数字）")
	cursor := fs.String("cursor", "", "上一页返回的 next_cursor（原样透传）")
	limit := fs.Int("limit", 0, "每页条数（0 = CLI 默认页大小）")
	if ok, code := cliParse(fs, args, stdout, stderr); !ok {
		return code
	}
	if *limit < 0 {
		return cliInvalid(stderr, "--limit 必须是非负整数")
	}
	if *limit == 0 {
		*limit = cliDefaultRows
	}
	values := map[string]string{"cursor": *cursor}
	if s := strings.TrimSpace(*since); s != "" {
		if _, err := strconv.ParseUint(s, 10, 64); err != nil {
			return cliInvalid(stderr, "--since 必须是非负整数")
		}
		values["since"] = s
	}
	conn, err := cfg.resolve(getenv)
	if err != nil {
		return cliConfigFail(stderr, err)
	}
	q := cliPageQuery(values, *limit)
	body, err := conn.get("/changes", q)
	if err != nil {
		return cliFail(stderr, err)
	}
	var page retrieval.ChangePage
	if err := cliDecode(body, &page); err != nil {
		return cliFail(stderr, err)
	}
	out := newCLIWriter(stdout, cliMaxBytes)
	out.line(cliRecord("window",
		"epoch", page.HighWatermark.Epoch,
		"seq", cliUint(page.HighWatermark.Seq),
		"pending", cliInt(page.Pending)))
	for _, c := range page.Changes {
		// A change row carries identity and what changed, never the changed
		// values or row titles: a value may be withheld or large, and the row
		// is a pointer to the fact. fields/tx/reason appear only when recorded;
		// fields clipped to 80 runes is marked so a short list does not look
		// complete.
		pairs := []string{
			"seq", cliUint(c.Seq),
			"kind", c.Kind,
			"operation", c.Operation,
			"id", c.ID,
			"version", cliUint(c.Version),
			"at", cliTime(c.At),
		}
		if len(c.Fields) > 0 {
			joined := strings.Join(c.Fields, ",")
			pairs = append(pairs, "fields", joined)
			if len([]rune(cliClean(joined))) > cliFieldRunes {
				pairs = append(pairs, "fields_truncated", "true")
			}
		}
		if c.Transaction != "" {
			pairs = append(pairs, "tx", c.Transaction)
		}
		if c.Reason != "" {
			pairs = append(pairs, "reason", c.Reason)
		}
		out.line(cliRecord("change", pairs...))
	}
	out.finish(page.HasMore, page.NextCursor)
	return 0
}

// ---- readiness ----

type cliReadiness struct {
	IntentID         string   `json:"intent_id"`
	TargetEntityRefs []string `json:"target_entity_refs"`
	Premises         []struct {
		ID           string `json:"id"`
		Title        string `json:"title,omitempty"`
		ClaimVersion uint64 `json:"claim_version,omitempty"`
		Status       string `json:"status"`
		ObservedAt   string `json:"observed_at,omitempty"`
		// EffectiveAt is the document-declared effective time in the stored
		// zone; empty means the document did not provide one, never filled
		// from observed_at.
		EffectiveAt string `json:"effective_at,omitempty"`
		Reason      string `json:"reason,omitempty"`
		Notice      string `json:"notice,omitempty"`
		Integrity   string `json:"integrity"`
		// Evidence is the registered evidence count. DeclaredEvidence is the
		// size of the retained full declared original path set when preservation
		// is incomplete — not a pending count; paths may already be registered.
		// EvidenceIncomplete marks that retained set and EvidenceNote states the
		// uncertainty; declared paths themselves stay out of the readiness row.
		Evidence           int    `json:"evidence"`
		DeclaredEvidence   int    `json:"declared_evidence,omitempty"`
		EvidenceIncomplete bool   `json:"evidence_incomplete,omitempty"`
		EvidenceNote       string `json:"evidence_note,omitempty"`
		// Refs are the citations without a registered original (missing file,
		// URL or artifact) the readiness API exposes on recorded premises. The
		// CLI prints them only when the wire carries them and never derives them
		// from pending/declared paths; withdrawn and missing rows carry no refs
		// on the wire (the readiness surface decides visibility).
		Refs []model.Ref `json:"refs,omitempty"`
		// EntityRef/Scope position the premise against this direction's target
		// entity set (own|other|unknown); OutOfScope repeats "other" as a
		// non-blocking hint, never a dispatch refusal.
		EntityRef   string `json:"entity_ref,omitempty"`
		Scope       string `json:"scope,omitempty"`
		OutOfScope  bool   `json:"premise_out_of_scope,omitempty"`
		ReviewID    string `json:"review_id,omitempty"`
		VerifierRun string `json:"verifier_run,omitempty"`
	} `json:"premises"`
}

func cliReadinessCmd(args []string, stdout, stderr io.Writer, getenv func(string) string) int {
	fs, cfg := newCLIFlags("readiness")
	intent := fs.String("intent", "", "意图 id（缺省取 $SAKER_SELF）")
	if ok, code := cliParse(fs, args, stdout, stderr); !ok {
		return code
	}
	intentID := strings.TrimSpace(*intent)
	if intentID == "" {
		intentID = strings.TrimSpace(getenv("SAKER_SELF"))
	}
	if intentID == "" {
		return cliInvalid(stderr, "--intent 必填（或设置 SAKER_SELF）")
	}
	conn, err := cfg.resolve(getenv)
	if err != nil {
		return cliConfigFail(stderr, err)
	}
	body, err := conn.get("/intents/"+url.PathEscape(intentID)+"/readiness", nil)
	if err != nil {
		return cliFail(stderr, err)
	}
	var readiness cliReadiness
	if err := cliDecode(body, &readiness); err != nil {
		return cliFail(stderr, err)
	}
	out := newCLIWriter(stdout, cliMaxBytes)
	renderReadiness(out, &readiness)
	out.finish(false, "")
	return 0
}

// renderReadiness prints the readiness header, the top notice and one row per
// mounted premise. claim_version is omitted when unknown (0), never printed as
// 0; evidence is the registered count; declared_evidence/evidence_incomplete/
// evidence_note appear only when a declared path set has not been confirmed
// fully registered; effective_at/entity_ref/scope are always present (empty =
// unknown); premise_out_of_scope appears only when true; review_id/verifier_run
// only when a review record exists. When the readiness API carries refs on the
// premise (citations without a registered original), refs_count and a compact
// refs=file:...,url:...,artifact:... list appear after the evidence block and
// before observed_at, with refs_truncated=true when clipped; rows without refs
// keep the exact previous field order, and reason stays the trailing prose
// field.
func renderReadiness(out *cliWriter, r *cliReadiness) {
	out.line(cliRecord("readiness",
		"intent", r.IntentID,
		"target_entity_refs", strings.Join(r.TargetEntityRefs, ","),
		"premises", cliInt(len(r.Premises))))
	// readiness has no pagination: a clipped output cannot be continued with a
	// cursor, so the notice names the HTTP endpoint that returns every premise
	// and says what not_checked means (the native read does not hash originals;
	// ?verify_bytes=1 asks the HTTP path to check them).
	out.line(cliRecordText("notice", "text", cliReadinessNotice(r.IntentID),
		"intent", r.IntentID))
	for _, p := range r.Premises {
		pairs := []string{
			"id", p.ID,
			"status", p.Status,
			"integrity", p.Integrity,
			"evidence", cliInt(p.Evidence),
		}
		if p.ClaimVersion != 0 {
			pairs = append(pairs, "claim_version", cliUint(p.ClaimVersion))
		}
		if p.EvidenceIncomplete {
			pairs = append(pairs,
				"declared_evidence", cliInt(p.DeclaredEvidence),
				"evidence_incomplete", "true")
			if p.EvidenceNote != "" {
				pairs = append(pairs, "evidence_note", p.EvidenceNote)
			}
		}
		tail := []string{
			"observed_at", p.ObservedAt,
			"effective_at", p.EffectiveAt,
			"entity_ref", p.EntityRef,
			"scope", p.Scope,
		}
		if p.OutOfScope {
			tail = append(tail, "premise_out_of_scope", "true")
		}
		if p.ReviewID != "" {
			tail = append(tail, "review_id", p.ReviewID)
		}
		if p.VerifierRun != "" {
			tail = append(tail, "verifier_run", p.VerifierRun)
		}
		tail = append(tail,
			"notice", p.Notice,
			"title", p.Title)
		if len(p.Refs) > 0 {
			refsText, refsTruncated := cliRefsText(p.Refs)
			pairs = append(pairs, "refs_count", cliInt(len(p.Refs)))
			var after []string
			if refsTruncated {
				after = append(after, "refs_truncated", "true")
			}
			after = append(after, tail...)
			out.line(cliRecordProse("premise", "refs", refsText, pairs, after) + "\treason=" + cliLongField(p.Reason))
			continue
		}
		pairs = append(pairs, tail...)
		out.line(cliRecordText("premise", "reason", p.Reason, pairs...))
	}
}

// cliReadinessNotice is the top readiness row: no pagination, the complete read
// path, and the two integrity facts (native not_checked, HTTP ?verify_bytes=1).
func cliReadinessNotice(intentID string) string {
	path := "$SAKER_BATTLE/intents/" + url.PathEscape(intentID) + "/readiness"
	return "readiness 不分页（无 limit/cursor）；若本次输出 truncated=true 或 dropped>0，未展示的前提仍然存在，完整读取用 GET " + path +
		"；native 工具返回的 integrity=not_checked 表示未校验原件字节，需要字节校验时经 HTTP 请求同地址加 ?verify_bytes=1。"
}

// ---- reviews ----

func cliReviews(args []string, stdout, stderr io.Writer, getenv func(string) string) int {
	fs, cfg := newCLIFlags("reviews")
	fact := fs.String("fact", "", "只看某条事实的复核")
	if ok, code := cliParse(fs, args, stdout, stderr); !ok {
		return code
	}
	conn, err := cfg.resolve(getenv)
	if err != nil {
		return cliConfigFail(stderr, err)
	}
	factID := strings.TrimSpace(*fact)
	q := cliPageQuery(map[string]string{"fact": factID}, 0)
	body, err := conn.get("/reviews", q)
	var reviews struct {
		Reviews []model.Review `json:"reviews"`
	}
	if err != nil {
		// /api/reviews is the operator's review surface; a harness session's
		// per-round credential gets 404 there by design (the gate hides it). The
		// same verdict rows ride the fact depth read, which is on the session's
		// surface, so a per-fact query still answers instead of dead-ending.
		var apiErr *cliAPIError
		if factID == "" || !errors.As(err, &apiErr) || apiErr.status != http.StatusNotFound {
			return cliFail(stderr, err)
		}
		body, err = conn.get("/facts/"+url.PathEscape(factID), nil)
		if err != nil {
			return cliFail(stderr, err)
		}
	}
	if err := cliDecode(body, &reviews); err != nil {
		return cliFail(stderr, err)
	}
	out := newCLIWriter(stdout, cliMaxBytes)
	renderReviews(out, reviews.Reviews)
	out.finish(false, "")
	return 0
}

func renderReviews(out *cliWriter, reviews []model.Review) {
	for _, r := range reviews {
		out.line(cliRecordText("review", "notes", r.Notes,
			"id", r.ID,
			"fact", r.FactID,
			"verdict", r.Verdict,
			"claim_version", cliUint(r.ClaimVersion),
			"verifier_run", r.VerifierRun,
			"at", cliTime(r.CreatedAt)))
	}
}

// ---- wake ----

// cliWake is the one merged digest: it reads board and, when the caller's own
// direction is known, focus + readiness in a single invocation — one network
// round of reads, not four process calls. The sections are delimited with
// `## name`; each has its own budget inside cliWakeMaxBytes. The focus section
// omits its `focus_page` row: the digest's trailer carries the focus page's
// has_more/next_cursor, keeping the server's pagination answer while a display
// cut still empties next_cursor. When a section drops rows, a
// `type=notice section=<board|focus|readiness> dropped=<N>` row follows that
// section before the next header, so the cut is attributed to the section that
// lost rows without changing the trailer's cursor rule. Messages are IOA-native
// now and are read with the `ioa` tool, not through this digest.
func cliWake(args []string, stdout, stderr io.Writer, getenv func(string) string) int {
	fs, cfg := newCLIFlags("wake")
	intent := fs.String("intent", "", "意图 id（缺省取 $SAKER_SELF）")
	if ok, code := cliParse(fs, args, stdout, stderr); !ok {
		return code
	}
	intentID := strings.TrimSpace(*intent)
	if intentID == "" {
		intentID = strings.TrimSpace(getenv("SAKER_SELF"))
	}
	conn, err := cfg.resolve(getenv)
	if err != nil {
		return cliConfigFail(stderr, err)
	}

	// Read everything first: a failed read must print one error and no partial
	// digest, so the model never mistakes a truncated round for a whole board.
	boardBody, err := conn.get("/board", nil)
	if err != nil {
		return cliFail(stderr, err)
	}
	var focusPage *retrieval.FocusPage
	var readiness *cliReadiness
	if intentID != "" {
		focusQ := cliPageQuery(map[string]string{"intent": intentID}, cliDefaultRows)
		focusBody, err := conn.get("/focus", focusQ)
		if err != nil {
			return cliFail(stderr, err)
		}
		readinessBody, err := conn.get("/intents/"+url.PathEscape(intentID)+"/readiness", nil)
		if err != nil {
			return cliFail(stderr, err)
		}
		focusPage = &retrieval.FocusPage{}
		if err := cliDecode(focusBody, focusPage); err != nil {
			return cliFail(stderr, err)
		}
		readiness = &cliReadiness{}
		if err := cliDecode(readinessBody, readiness); err != nil {
			return cliFail(stderr, err)
		}
	}
	var boardResp cliBoardResponse
	if err := cliDecode(boardBody, &boardResp); err != nil {
		return cliFail(stderr, err)
	}

	out := newCLIWriter(stdout, cliWakeMaxBytes)
	// wakeNoticeReserve is held back from a section's budget so the notice that
	// reports that section's dropped rows can still be written after the cap is
	// restored. Without it a section that spent the whole output budget would
	// drop the very notice that says rows were lost. The notice is part of the
	// spare total budget, never the section's.
	const wakeNoticeReserve = 128
	writeSection := func(title string, budget int, render func()) {
		// Count drops from before the section header: if the header itself
		// could not be written, the section was cut too.
		before := out.dropped
		out.line("## " + title)
		limit := budget
		if spare := out.maxBody - out.used - wakeNoticeReserve; spare < limit {
			limit = spare
		}
		if limit < 0 {
			limit = 0
		}
		restore := out.cap(limit)
		render()
		restore()
		if lost := out.dropped - before; lost > 0 {
			out.line(cliRecord("notice", "section", title, "dropped", cliInt(lost)))
		}
	}
	writeSection("board", 8<<10, func() { renderBoard(out, &boardResp) })
	switch {
	case focusPage != nil:
		writeSection("focus", 8<<10, func() { renderFocus(out, focusPage, false) })
	default:
		writeSection("focus", 1<<10, func() {
			out.line(cliRecord("notice", "text", "未提供 --intent 或 SAKER_SELF：跳过焦点"))
		})
	}
	switch {
	case readiness != nil:
		writeSection("readiness", 6<<10, func() { renderReadiness(out, readiness) })
	default:
		writeSection("readiness", 1<<10, func() {
			out.line(cliRecord("notice", "text", "未提供 --intent 或 SAKER_SELF：跳过 readiness"))
		})
	}
	hasMore, cursor := false, ""
	if focusPage != nil {
		hasMore, cursor = focusPage.HasMore, focusPage.NextCursor
	}
	out.finish(hasMore, cursor)
	return 0
}
