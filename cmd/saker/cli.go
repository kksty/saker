package main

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
	"github.com/kksty/saker/internal/kb"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/retrieval"
)

const (
	cliMaxBytes      = 16 << 10
	cliWakeMaxBytes  = 32 << 10
	cliDefaultRows   = 10
	cliFieldRunes    = 80
	cliTextRunes     = 400
	cliRefsRunes     = cliTextRunes
	cliFooterReserve = 420
	cliHTTPTimeout   = 30 * time.Second
)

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
	"kb":        true,
	"time":      true,
}

func maybeRunCLI(args []string) bool {
	if len(args) == 0 || !cliVerbNames[args[0]] {
		return false
	}
	if code := runCLI(args, os.Stdout, os.Stderr); code != 0 {
		os.Exit(code)
	}
	return true
}

func runCLI(args []string, stdout, stderr io.Writer) int {
	return runCLIWithEnv(args, stdout, stderr, os.Getenv)
}

func runCLIWithEnv(args []string, stdout, stderr io.Writer, getenv func(string) string) int {
	return runCLIWithIO(args, os.Stdin, stdout, stderr, getenv)
}

func runCLIWithIO(args []string, stdin io.Reader, stdout, stderr io.Writer, getenv func(string) string) int {
	if len(args) == 0 || !cliVerbNames[args[0]] {
		fmt.Fprintln(stderr, "error=invalid_args 未知子命令（可用：board/focus/facts/changes/playbooks/readiness/reviews/wake/declare/kb/time）")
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
	case "kb":
		return cliKB(args[1:], stdout, stderr, getenv)
	case "time":
		return cliTimeCmd(args[1:], stdout, stderr, getenv)
	}
	return 2
}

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

func newCLIFlags(name string) (*flag.FlagSet, *cliConfig) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	cfg := &cliConfig{}
	fs.StringVar(&cfg.base, "base", "", "项目 API 基址（默认 $SAKER_BATTLE；也可给 SAKER_API 根地址）")
	fs.StringVar(&cfg.token, "token", "", "会话令牌（默认 $SAKER_AUTH；不会打印）")
	fs.StringVar(&cfg.project, "project", "", "项目 id（默认 $SAKER_PROJECT）")
	return fs, cfg
}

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

type cliAPIError struct {
	status int
	body   string
}

func (e *cliAPIError) Error() string { return fmt.Sprintf("%d %s", e.status, e.body) }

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

func (o *cliWriter) cap(bytes int) func() {
	old := o.maxBody
	if lim := o.used + bytes; lim < o.maxBody {
		o.maxBody = lim
	}
	return func() { o.maxBody = old }
}

func (o *cliWriter) finish(hasMore bool, nextCursor string) {
	if o.truncated {
		nextCursor = ""
	}
	fmt.Fprintf(o.w, "truncated=%t\ndropped=%d\nhas_more=%t\nnext_cursor=%s\n",
		o.truncated, o.dropped, hasMore, nextCursor)
}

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

func cliField(s string) string {
	return cliClipRunes(cliClean(s), cliFieldRunes)
}

func cliLongField(s string) string {
	return cliClipRunes(cliClean(s), cliTextRunes)
}

func cliRefsText(refs []model.Ref) (string, bool) {
	items := make([]string, 0, len(refs))
	for _, ref := range refs {
		items = append(items, cliClean(ref.Scheme+":"+ref.Locator))
	}
	joined := strings.Join(items, ",")
	return cliClipRunes(joined, cliRefsRunes), len([]rune(joined)) > cliRefsRunes
}

func cliClean(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		c := s[i]
		if c == 0x1b {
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
	renderBoardReadings(out, v)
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

func renderBoardReadings(out *cliWriter, v board.View) {
	if c := v.Capacity; c != nil {
		pairs := []string{"limit", cliInt(c.Limit), "running", cliInt(c.Running)}
		if c.Free != nil {
			pairs = append(pairs, "free", cliInt(*c.Free))
		}
		if c.InstanceLimit != nil {
			pairs = append(pairs, "instance_limit", cliInt(*c.InstanceLimit))
		}
		if c.InstanceRunning != nil {
			pairs = append(pairs, "instance_running", cliInt(*c.InstanceRunning))
		}
		if c.InstanceFree != nil {
			pairs = append(pairs, "instance_free", cliInt(*c.InstanceFree))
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

type cliBoardLimit struct {
	list         string
	shown, total int
}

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

func cliGoalsOpenTotal(g board.GoalStats) int {
	n := g.Total - g.Met - g.Closed
	if n < 0 {
		return 0
	}
	return n
}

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

func renderFocus(out *cliWriter, page *retrieval.FocusPage, pageRow bool) {
	fields := []string{"scope", "focus",
		"intent", page.Intent,
		"layer", page.Layer,
		"hot", cliInt(page.Hot),
		"warm", cliInt(page.Warm),
		"cold", cliInt(page.Cold),
		"total", cliInt(page.Total),
		"epoch", page.Version.Epoch,
		"seq", cliUint(page.Version.Seq)}
	if page.PremisesQuery != "" {
		fields = append(fields, "premises_query", page.PremisesQuery)
	}
	out.line(cliRecord("counts", fields...))
	for _, f := range page.Facts {
		out.line(cliFocusFactRecord(f))
	}
	if !pageRow {
		return
	}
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
		facts := make([]cliFact, 0, len(factIDs))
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
				Fact                   cliFact          `json:"fact"`
				Evidence               []model.Evidence `json:"evidence"`
				Version                *uint64          `json:"version"`
				RecordVersion          *uint64          `json:"record_version"`
				ClaimVersion           *uint64          `json:"claim_version"`
				CurrentRecordVersion   *uint64          `json:"current_record_version"`
				CurrentClaimVersion    *uint64          `json:"current_claim_version"`
				Historical             *bool            `json:"historical"`
				Selection              string           `json:"selection"`
				ClaimHash              string           `json:"claim_hash"`
				RequestedClaimVersion  *uint64          `json:"requested_claim_version"`
				RequestedRecordVersion *uint64          `json:"requested_record_version"`
			}
			if err := cliDecode(body, &one); err != nil {
				return cliFail(stderr, fmt.Errorf("读取事实 %s 失败：%w", id, err))
			}
			facts = append(facts, one.Fact)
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

type cliFact struct {
	model.Fact
	model.EvidenceReadout
	Withdrawn       *bool  `json:"withdrawn"`
	ConfidenceState string `json:"confidence_state"`
	ProofState      string `json:"proof_state"`
}

func (f cliFact) withdrawnText() string {
	if f.Withdrawn == nil {
		return ""
	}
	return cliBool(*f.Withdrawn)
}

type cliFactsPage struct {
	retrieval.FactPage
	Facts []cliFact `json:"facts"`
}

func renderFacts(out *cliWriter, page *cliFactsPage, q, kind, intent string) {
	out.line(cliRecord("page",
		"scope", "facts",
		"q", q,
		"kind", kind,
		"intent", intent,
		"total", cliInt(page.Total),
		"epoch", page.Version.Epoch,
		"seq", cliUint(page.Version.Seq)))
	for _, f := range page.Facts {
		if f.Withheld != nil {
			out.line(factWithheldRecord(f))
			continue
		}
		evidence := f.EvidenceReadout
		pairs := []string{
			"id", f.ID,
			"kind", f.Kind,
			"withdrawn", f.withdrawnText(),
			"intent", f.IntentID,
			"origin", f.Origin,
			"declared_confidence", f.DeclaredConfidence,
			"confidence_state", f.ConfidenceState,
			"proof", f.Proof,
			"proof_state", f.ProofState,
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

func cliPlaybooks(args []string, stdout, stderr io.Writer, getenv func(string) string) int {
	fs, cfg := newCLIFlags("playbooks")
	id := fs.String("id", "", "按 id 读取一条战场知识详情及正文")
	intent := fs.String("intent", "", "按该意图相关词与条件匹配排序参考条目（不是推荐；不带时读取完整知识表）")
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

func cliKB(args []string, stdout, stderr io.Writer, getenv func(string) string) int {
	fs, cfg := newCLIFlags("kb")
	id := fs.String("id", "", "按 id 读取一条知识的完整打法正文与元数据")
	q := fs.String("q", "", "多词检索（所有词都要命中；空=列出全部）")
	var tags cliRepeatedFlag
	fs.Var(&tags, "tag", "标签过滤（可重复或逗号分隔；多个标签为 AND）")
	limit := fs.Int("limit", 0, "每页条数（0 = 默认 5；最大 20）")
	offset := fs.Int("offset", 0, "起始偏移（非负整数；默认 0）")
	if ok, code := cliParse(fs, args, stdout, stderr); !ok {
		return code
	}
	if *limit < 0 {
		return cliInvalid(stderr, "--limit 必须是非负整数")
	}
	if *offset < 0 {
		return cliInvalid(stderr, "--offset 必须是非负整数")
	}
	seen := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { seen[f.Name] = true })
	idValue := strings.TrimSpace(*id)
	qValue := strings.TrimSpace(*q)
	tagValues := kb.ParseTags(tags)
	if seen["id"] {
		if idValue == "" {
			return cliInvalid(stderr, "--id 不能为空")
		}
		var conflicts []string
		if seen["q"] && qValue != "" {
			conflicts = append(conflicts, "--q")
		}
		if seen["tag"] && len(tagValues) > 0 {
			conflicts = append(conflicts, "--tag")
		}
		if seen["limit"] && *limit != 0 {
			conflicts = append(conflicts, "--limit")
		}
		if seen["offset"] && *offset != 0 {
			conflicts = append(conflicts, "--offset")
		}
		if len(conflicts) > 0 {
			return cliInvalid(stderr, fmt.Sprintf("--id 读取详情时不能同时给检索参数（冲突：%s）", strings.Join(conflicts, "、")))
		}
	}
	if *limit > kb.MaxSearchLimit {
		return cliInvalid(stderr, fmt.Sprintf("--limit 不能超过 %d，收到 %d", kb.MaxSearchLimit, *limit))
	}
	conn, err := cfg.resolve(getenv)
	if err != nil {
		return cliConfigFail(stderr, err)
	}
	if idValue != "" {
		body, err := conn.get("/kb", url.Values{"id": {idValue}})
		if err != nil {
			return cliFail(stderr, err)
		}
		var opened kb.Opened
		if err := cliDecode(body, &opened); err != nil {
			return cliFail(stderr, err)
		}
		out := newCLIWriter(stdout, cliMaxBytes)
		rows, bodyTruncated := planKBEntry(opened, out.maxBody)
		for _, row := range rows {
			out.line(row)
		}
		out.finish(bodyTruncated, "")
		return 0
	}
	if *limit == 0 {
		*limit = kb.DefaultSearchLimit
	}
	query := url.Values{}
	query.Set("limit", cliInt(*limit))
	if qValue != "" {
		query.Set("q", qValue)
	}
	for _, tag := range tagValues {
		query.Add("tags", tag)
	}
	if *offset > 0 {
		query.Set("offset", cliInt(*offset))
	}
	body, err := conn.get("/kb", query)
	if err != nil {
		return cliFail(stderr, err)
	}
	var page kb.HitList
	if err := cliDecode(body, &page); err != nil {
		return cliFail(stderr, err)
	}
	out := newCLIWriter(stdout, cliMaxBytes)
	hasMore := renderKBPage(out, &page, qValue, tagValues)
	out.finish(hasMore, "")
	return 0
}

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

type cliReadiness struct {
	IntentID         string   `json:"intent_id"`
	TargetEntityRefs []string `json:"target_entity_refs"`
	Premises         []struct {
		ID                 string      `json:"id"`
		Title              string      `json:"title,omitempty"`
		ClaimVersion       uint64      `json:"claim_version,omitempty"`
		Status             string      `json:"status"`
		ObservedAt         string      `json:"observed_at,omitempty"`
		EffectiveAt        string      `json:"effective_at,omitempty"`
		Reason             string      `json:"reason,omitempty"`
		Notice             string      `json:"notice,omitempty"`
		Integrity          string      `json:"integrity"`
		Evidence           int         `json:"evidence"`
		DeclaredEvidence   int         `json:"declared_evidence,omitempty"`
		EvidenceIncomplete bool        `json:"evidence_incomplete,omitempty"`
		EvidenceNote       string      `json:"evidence_note,omitempty"`
		Refs               []model.Ref `json:"refs,omitempty"`
		EntityRef          string      `json:"entity_ref,omitempty"`
		Scope              string      `json:"scope,omitempty"`
		OutOfScope         bool        `json:"premise_out_of_scope,omitempty"`
		ReviewID           string      `json:"review_id,omitempty"`
		VerifierRun        string      `json:"verifier_run,omitempty"`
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

func renderReadiness(out *cliWriter, r *cliReadiness) {
	out.line(cliRecord("readiness",
		"intent", r.IntentID,
		"target_entity_refs", strings.Join(r.TargetEntityRefs, ","),
		"premises", cliInt(len(r.Premises))))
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

func cliReadinessNotice(intentID string) string {
	path := "$SAKER_BATTLE/intents/" + url.PathEscape(intentID) + "/readiness"
	return "readiness 不分页（无 limit/cursor）；若本次输出 truncated=true 或 dropped>0，未展示的前提仍然存在，完整读取用 GET " + path +
		"；native 工具返回的 integrity=not_checked 表示未校验原件字节，需要字节校验时经 HTTP 请求同地址加 ?verify_bytes=1。"
}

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
	const wakeNoticeReserve = 128
	writeSection := func(title string, budget int, render func()) {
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
