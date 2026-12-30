package main

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"html"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kksty/saker/internal/api"
	"github.com/kksty/saker/internal/collab"
)

type consoleAuth struct {
	key      []byte
	sessions sessionResolver
	ttl      time.Duration
	limiter  *loginLimiter
	bearer   *loginLimiter
	read     readOnlyResolver
}

type sessionResolver interface {
	Resolve(string) (collab.Identity, bool)
}

type readOnlyResolver interface {
	ResolveReadOnly(string) (collab.ReadOnlyCredential, bool)
}

type consoleRole int

const (
	roleOperator consoleRole = iota
	roleAgent
	roleVerifier
)

const (
	consoleCookie = "saker_session"
	consoleTTL    = 12 * time.Hour

	loginMaxFailures = 8
	loginWindow      = 10 * time.Minute
)

type loginLimiter struct {
	mu     sync.Mutex
	window time.Duration
	max    int
	fails  map[string][]time.Time
}

func newLoginLimiter(max int, window time.Duration) *loginLimiter {
	if max <= 0 {
		max = loginMaxFailures
	}
	if window <= 0 {
		window = loginWindow
	}
	return &loginLimiter{window: window, max: max, fails: make(map[string][]time.Time)}
}

func (l *loginLimiter) retryAfter(ip string, now time.Time) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	cutoff := now.Add(-l.window)
	kept := l.fails[ip][:0]
	for _, at := range l.fails[ip] {
		if at.After(cutoff) {
			kept = append(kept, at)
		}
	}
	if len(kept) == 0 {
		delete(l.fails, ip)
		return 0
	}
	l.fails[ip] = kept
	if len(kept) < l.max {
		return 0
	}
	return kept[0].Add(l.window).Sub(now)
}

func (l *loginLimiter) fail(ip string, now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.fails[ip] = append(l.fails[ip], now)
}

func (l *loginLimiter) reset(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.fails, ip)
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (a *consoleAuth) throttled(w http.ResponseWriter, retry time.Duration, wantsJSON bool) {
	seconds := int(retry.Seconds() + 0.5)
	if seconds < 1 {
		seconds = 1
	}
	w.Header().Set("Retry-After", strconv.Itoa(seconds))
	if wantsJSON {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":"尝试过多，请稍后再试"}`))
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusTooManyRequests)
	_, _ = w.Write([]byte(renderLogin("", `<div class="err">尝试过多，请稍后再试</div>`)))
}

func newConsoleAuth(token string, sessions sessionResolver) *consoleAuth {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil
	}
	sum := sha256.Sum256([]byte(token))
	a := &consoleAuth{
		key:      sum[:],
		sessions: sessions,
		ttl:      consoleTTL,
		limiter:  newLoginLimiter(loginMaxFailures, loginWindow),
		bearer:   newLoginLimiter(loginMaxFailures, loginWindow),
	}
	if rd, ok := sessions.(readOnlyResolver); ok {
		a.read = rd
	}
	return a
}

func (a *consoleAuth) issue(w http.ResponseWriter) {
	exp := time.Now().Add(a.ttl).Unix()
	value := fmt.Sprintf("%d.%s", exp, a.sign(exp))
	http.SetCookie(w, &http.Cookie{
		Name:     consoleCookie,
		Value:    value,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(a.ttl.Seconds()),
	})
}

func (a *consoleAuth) sign(exp int64) string {
	mac := hmac.New(sha256.New, a.key)
	fmt.Fprintf(mac, "saker-session:%d", exp)
	return hex.EncodeToString(mac.Sum(nil))
}

type sessionScope struct {
	project   string
	commander bool
	identity  collab.Identity
}

func (a *consoleAuth) authorize(r *http.Request) (consoleRole, sessionScope, bool) {
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
		got := strings.TrimSpace(strings.TrimPrefix(h, "Bearer "))
		sum := sha256.Sum256([]byte(got))
		if subtle.ConstantTimeCompare(sum[:], a.key) == 1 {
			return roleOperator, sessionScope{}, true
		}
		if a.sessions != nil {
			if ident, ok := a.sessions.Resolve(got); ok {
				return roleAgent, sessionScope{
					project:   ident.ProjectID,
					commander: ident.ParticipantID == collab.CommanderID,
					identity:  ident,
				}, true
			}
		}
		if a.read != nil {
			if cred, ok := a.read.ResolveReadOnly(got); ok {
				return roleVerifier, sessionScope{project: cred.ProjectID}, true
			}
		}
	}
	c, err := r.Cookie(consoleCookie)
	if err != nil {
		return roleOperator, sessionScope{}, false
	}
	parts := strings.SplitN(c.Value, ".", 2)
	if len(parts) != 2 {
		return roleOperator, sessionScope{}, false
	}
	exp, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || time.Now().Unix() > exp {
		return roleOperator, sessionScope{}, false
	}
	want := a.sign(exp)
	if subtle.ConstantTimeCompare([]byte(parts[1]), []byte(want)) == 1 {
		return roleOperator, sessionScope{}, true
	}
	return roleOperator, sessionScope{}, false
}

func pathProject(path string) string {
	rest, ok := strings.CutPrefix(path, "/p/")
	if !ok {
		return ""
	}
	id, _, ok := strings.Cut(rest, "/")
	if !ok || id == "" {
		return ""
	}
	return id
}

func isCommanderInboxPath(path string) bool {
	i := strings.Index(path, "/api/")
	if i < 0 {
		return false
	}
	seg, _, _ := strings.Cut(path[i+len("/api/"):], "/")
	return seg == "operator-requests" || seg == "instructions"
}

func isStatePath(path string) bool {
	return strings.HasPrefix(path, "/p/") && strings.HasSuffix(path, "/api/state")
}

func isCommanderDeadlinePath(path string) bool {
	return strings.HasPrefix(path, "/p/") && strings.HasSuffix(path, "/api/commander/deadline")
}

func hostEnv(modelEnv []string, sessionEnv string) []string {
	out := append([]string{}, modelEnv...)
	out = withExcludedTools(out, os.Getenv("CYBER_EXCLUDE_TOOLS"))
	out = withAgentRole(out, "embedded")
	if path := strings.TrimSpace(sessionEnv); path != "" {
		path = filepath.ToSlash(path)
		out = append(out, "BASH_ENV="+path, "ENV="+path)
	}
	out = withDefaultEnv(out, "PYTHONUTF8", "1")
	out = withDefaultEnv(out, "PYTHONIOENCODING", "utf-8")
	if strings.TrimSpace(os.Getenv("SAKER_READ_HELP")) == "" {
		out = withDefaultEnv(out, "SAKER_READ_HELP", "layered")
	}
	return out
}

func withExcludedTools(env []string, inherited string) []string {
	seen := map[string]bool{}
	var names []string
	add := func(raw string) {
		for _, part := range strings.Split(raw, ",") {
			name := strings.TrimSpace(part)
			key := strings.ToLower(name)
			if name == "" || key == "benchmark" || seen[key] {
				continue
			}
			seen[key] = true
			names = append(names, name)
		}
	}
	add(inherited)
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok && strings.EqualFold(strings.TrimSpace(k), "CYBER_EXCLUDE_TOOLS") {
			add(v)
		}
	}
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		if k, _, ok := strings.Cut(kv, "="); ok && strings.EqualFold(strings.TrimSpace(k), "CYBER_EXCLUDE_TOOLS") {
			continue
		}
		out = append(out, kv)
	}
	if len(names) == 0 {
		return out
	}
	return append(out, "CYBER_EXCLUDE_TOOLS="+strings.Join(names, ","))
}

func withAgentRole(env []string, role string) []string {
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		if k, _, ok := strings.Cut(kv, "="); ok && strings.EqualFold(strings.TrimSpace(k), "CYBER_AGENT_ROLE") {
			continue
		}
		out = append(out, kv)
	}
	return append(out, "CYBER_AGENT_ROLE="+role)
}

func withDefaultEnv(env []string, key, value string) []string {
	prefix := key + "="
	for _, kv := range env {
		if strings.HasPrefix(kv, prefix) {
			return env
		}
	}
	return append(env, prefix+value)
}

func hubAccessToken(consoleToken, dataDir string) string {
	mac := hmac.New(sha256.New, []byte(consoleToken))
	_, _ = mac.Write([]byte("saker/harness-hub/v1\x00" + filepath.Clean(dataDir)))
	return hex.EncodeToString(mac.Sum(nil))
}

var sessionWriteRoutes = map[string]bool{
	"POST /api/instructions/*/ack":   true,
	"POST /api/intents":              true,
	"PATCH /api/intents/*":           true,
	"POST /api/intents/*/run":        true,
	"POST /api/intents/*/handoff":    true,
	"POST /api/intents/*/steer":      true,
	"POST /api/intents/*/say":        true,
	"POST /api/intents/*/park":       true,
	"POST /api/intents/*/cancel":     true,
	"POST /api/intents/*/retry":      true,
	"POST /api/intents/*/reopen":     true,
	"POST /api/intents/*/settle":     true,
	"POST /api/intents/*/continue":   true,
	"POST /api/intents/*/operator":   true,
	"PUT /api/intents/*/context":     true,
	"PUT /api/intents/*/parent":      true,
	"POST /api/context/ack":          true,
	"POST /api/retrieval/index":      true,
	"POST /api/goals/*/close":        true,
	"POST /api/goals/*/complete":     true,
	"POST /api/goals/*/reopen":       true,
	"POST /api/playbooks/nominate":   true,
	"PATCH /api/playbooks/*":         true,
	"POST /api/playbooks/*/archive":  true,
	"POST /api/playbooks/*/retire":   true,
	"POST /api/messages":             true,
	"PUT /api/state":                 true,
	"POST /api/project/standby":      true,
	"POST /api/operator-requests":    true,
	"PUT /api/operator-requests/*":   true,
	"POST /api/kb/candidates":        true,
	"PUT /api/commander/deadline":    true,
	"DELETE /api/commander/deadline": true,
}

func sessionWriteAllowed(method, path string) bool {
	if i := strings.Index(path, "/api/"); i >= 0 && sessionWriteRoutes[method+" "+path[i:]] {
		return true
	}
	return sessionWriteRoutes[method+" "+normalizeSessionPath(path)]
}

func goalWriteCarriesRunIdentity(method, path string) bool {
	if method == http.MethodGet {
		return false
	}
	if !strings.Contains(path, "/api/goals/") {
		return false
	}
	return strings.HasSuffix(path, "/close") || strings.HasSuffix(path, "/complete") ||
		strings.HasSuffix(path, "/reopen")
}

func normalizeSessionPath(path string) string {
	i := strings.Index(path, "/api/")
	if i < 0 {
		return path
	}
	segs := strings.Split(strings.Trim(path[i:], "/"), "/")
	if len(segs) < 2 {
		return path
	}
	switch segs[1] {
	case "instructions":
		if len(segs) == 4 && segs[3] == "ack" {
			segs[2] = "*"
		}
	case "intents":
		if len(segs) == 3 || len(segs) == 4 {
			segs[2] = "*"
		}
	case "goals":
		if len(segs) == 4 {
			segs[2] = "*"
		}
	case "playbooks":
		if len(segs) == 3 || len(segs) == 4 {
			segs[2] = "*"
		}
	case "messages":
		if len(segs) == 4 && segs[3] == "retract" {
			segs[2] = "*"
		}
	case "operator-requests":
		if len(segs) == 3 {
			segs[2] = "*"
		}
	}
	return "/" + strings.Join(segs, "/")
}

func agentRouteHidden(path string) bool {
	if strings.HasPrefix(path, "/api/kb/") {
		return true
	}
	i := strings.Index(path, "/api/")
	if i < 0 {
		return false
	}
	rest := path[i+len("/api/"):]
	if parts := strings.Split(rest, "/"); len(parts) == 3 && parts[0] == "playbooks" && parts[2] == "kb-candidate" {
		return true
	}
	if strings.HasSuffix(rest, "/operator/complete") {
		return true
	}
	if rest == "project/standby" {
		return false
	}
	seg := rest
	if strings.HasPrefix(rest, "traffic/") {
		return rest != "traffic/flows" && rest != "traffic/flow"
	}
	if j := strings.IndexByte(rest, '/'); j >= 0 {
		seg = rest[:j]
	}
	switch seg {
	case "instructions":
		return false
	case "changes", "context", "experience", "focus", "resources", "communication", "time":
		return false
	case "graph":
		return rest != "graph"
	case "retrieval":
		return rest != "retrieval/status" && rest != "retrieval/index"
	case "board", "intents", "facts", "goals", "playbooks",
		"runs", "messages", "participants", "kb", "access", "artifacts", "operator-requests", "actions":
		if seg != "facts" {
			return false
		}
		if rest == "facts/verify-pending" {
			return true
		}
		parts := strings.Split(rest, "/")
		return len(parts) == 3 && (parts[2] == "verify" || parts[2] == "review" || parts[2] == "history")
	default:
		return true
	}
}

func verifierReadAllowed(method, path string) bool {
	if method != http.MethodGet {
		return false
	}
	if !strings.HasPrefix(path, "/p/") {
		return false
	}
	i := strings.Index(path, "/api/")
	if i < 0 {
		return false
	}
	parts := strings.Split(strings.Trim(path[i+len("/api/"):], "/"), "/")
	if len(parts) == 0 {
		return false
	}
	switch parts[0] {
	case "facts":
		if len(parts) == 2 && parts[1] == "verify-pending" {
			return false
		}
		return len(parts) == 1 || len(parts) == 2 ||
			(len(parts) == 3 && parts[2] == "history")
	case "evidence":
		return len(parts) == 1 || len(parts) == 2
	case "runs":
		return len(parts) == 3 && parts[2] == "events"
	}
	return false
}

func (a *consoleAuth) wrap(next http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /login", a.loginPage)
	mux.HandleFunc("POST /login", a.loginSubmit)
	mux.HandleFunc("GET /logout", a.logout)
	mux.Handle("/healthz", next)
	mux.Handle("/static/", next)
	mux.Handle("/agent/", next)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if role, scope, ok := a.authorize(r); ok {
			ip := clientIP(r)
			a.limiter.reset(ip)
			a.bearer.reset(ip)
			if role == roleVerifier {
				if named := pathProject(r.URL.Path); named != "" && named != scope.project {
					http.NotFound(w, r)
					return
				}
				if !verifierReadAllowed(r.Method, r.URL.Path) {
					http.NotFound(w, r)
					return
				}
				r = r.WithContext(api.WithReviewerSurface(r.Context()))
				next.ServeHTTP(w, r)
				return
			}
			if role == roleAgent {
				if named := pathProject(r.URL.Path); scope.project != "" && named != "" && named != scope.project {
					http.NotFound(w, r)
					return
				}
				if !scope.commander && isCommanderInboxPath(r.URL.Path) {
					http.NotFound(w, r)
					return
				}
				if r.Method == http.MethodGet {
					hidden := agentRouteHidden(r.URL.Path)
					if isStatePath(r.URL.Path) || isCommanderDeadlinePath(r.URL.Path) {
						hidden = !scope.commander
					}
					if hidden {
						http.NotFound(w, r)
						return
					}
				} else if !scope.commander || !sessionWriteAllowed(r.Method, r.URL.Path) {
					http.NotFound(w, r)
					return
				}
				if scope.commander {
					r.Header.Set("X-Saker-Actor", collab.CommanderID)
					goalDefinition := goalWriteCarriesRunIdentity(r.Method, r.URL.Path)
					if isStatePath(r.URL.Path) || goalDefinition || r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/api/messages") {
						r = r.WithContext(api.WithIdentity(r.Context(), scope.identity))
					}
				} else if scope.identity.IntentID != "" {
					r = r.WithContext(api.WithIdentity(r.Context(), scope.identity))
				}
				r = r.WithContext(api.WithAgentSurface(r.Context()))
			}
			next.ServeHTTP(w, r)
			return
		}
		if attempt := strings.HasPrefix(strings.ToLower(r.Header.Get("Authorization")), "bearer "); attempt {
			ip := clientIP(r)
			if retry := a.bearer.retryAfter(ip, time.Now()); retry > 0 {
				a.throttled(w, retry, wantsJSON(r))
				return
			}
			a.bearer.fail(ip, time.Now())
		}
		if wantsJSON(r) {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(http.StatusUnauthorized)
			msg := "需要登录：打开 /login 输入控制台令牌"
			if strings.HasPrefix(strings.ToLower(r.Header.Get("Authorization")), "bearer ") {
				msg = "Bearer 无效或已过期：用 -H \"$SAKER_AUTH\" 重试（脚本里可用 -H \"$(cat .saker/auth)\"）；操作员请用控制台令牌"
			}
			_, _ = w.Write([]byte(`{"error":"` + msg + `"}`))
			return
		}
		target := "/login"
		if r.Method == http.MethodGet && r.URL.Path != "/" {
			target += "?next=" + urlEscape(r.URL.RequestURI())
		}
		http.Redirect(w, r, target, http.StatusFound)
	})
	return mux
}

func wantsJSON(r *http.Request) bool {
	if strings.HasPrefix(r.URL.Path, "/api/") || strings.Contains(r.URL.Path, "/api/") {
		return true
	}
	return strings.Contains(r.Header.Get("Accept"), "application/json")
}

func (a *consoleAuth) loginPage(w http.ResponseWriter, r *http.Request) {
	next := safeNext(r.URL.Query().Get("next"))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(renderLogin(next, "")))
}

func (a *consoleAuth) loginSubmit(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r)
	if retry := a.limiter.retryAfter(ip, time.Now()); retry > 0 {
		a.throttled(w, retry, false)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "表单读不出来", http.StatusBadRequest)
		return
	}
	next := safeNext(r.FormValue("next"))
	got := strings.TrimSpace(r.FormValue("token"))
	want := string(a.key)
	sum := sha256.Sum256([]byte(got))
	if subtle.ConstantTimeCompare(sum[:], []byte(want)) != 1 {
		a.limiter.fail(ip, time.Now())
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(renderLogin(next, `<div class="err">令牌不正确，请检查后重试。</div>`)))
		return
	}
	a.limiter.reset(ip)
	a.issue(w)
	http.Redirect(w, r, next, http.StatusFound)
}

func (a *consoleAuth) logout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: consoleCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true})
	http.Redirect(w, r, "/login", http.StatusFound)
}

func safeNext(next string) string {
	if next == "" || strings.HasPrefix(next, "//") {
		return "/"
	}
	if strings.ContainsAny(next, "\\\r\n\x00") {
		return "/"
	}
	u, err := url.Parse(next)
	if err != nil || u.Scheme != "" || u.Host != "" || !strings.HasPrefix(u.Path, "/") {
		return "/"
	}
	return next
}

func urlEscape(s string) string {
	return strings.NewReplacer("%", "%25", " ", "%20", "?", "%3F", "&", "%26", "#", "%23").Replace(s)
}

func withSecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Permissions-Policy", "geolocation=(), microphone=(), camera=()")
		next.ServeHTTP(w, r)
	})
}

func withConsoleAuth(next http.Handler, token string, sessions sessionResolver) http.Handler {
	auth := newConsoleAuth(token, sessions)
	if auth == nil {
		log.Fatal("控制台令牌为空：拒绝以未授权方式启动")
	}
	log.Printf("控制台登录：已启用（令牌 %d 字节，会话 %s）", len(token), consoleTTL)
	return auth.wrap(next)
}

func ensureConsoleToken(dataDir, inline, file string) (token, path string, generated bool, err error) {
	t, err := resolveConsoleToken(inline, file)
	if err != nil {
		return "", "", false, err
	}
	if t != "" {
		return t, "", false, nil
	}
	path = filepath.Join(dataDir, "console.token")
	if b, err := os.ReadFile(path); err == nil {
		if v := strings.TrimSpace(string(b)); v != "" {
			return v, path, false, nil
		}
	}
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", "", false, err
	}
	t = hex.EncodeToString(buf)
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return "", "", false, err
	}
	if err := os.WriteFile(path, []byte(t+"\n"), 0o600); err != nil {
		return "", "", false, err
	}
	return t, path, true, nil
}

func resolveConsoleToken(inline, file string) (string, error) {
	if v := strings.TrimSpace(inline); v != "" {
		return v, nil
	}
	if file != "" {
		data, err := os.ReadFile(file)
		if err != nil {
			return "", err
		}
		return strings.TrimSpace(string(data)), nil
	}
	return strings.TrimSpace(os.Getenv("SAKER_CONSOLE_TOKEN")), nil
}

const loginHTML = `<!doctype html>
<html lang="zh-CN" class="dark"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="theme-color" content="#0c0e13">
<title>Saker · 登录</title>
<link rel="icon" type="image/svg+xml" href="/static/saker-favicon.svg">
<link rel="stylesheet" href="/static/saker-login.css">
</head><body>
<header class="brand">
  <img src="/static/saker-favicon.svg" width="42" height="42" alt="">
  <img class="wordmark" src="/static/saker-wordmark.svg" width="132" height="29" alt="Saker">
</header>
<div class="art" aria-hidden="true">
  <svg class="orbits" viewBox="-400 -400 800 800" fill="none">
    <g stroke="#ff8368">
      <circle r="205" opacity=".24"/><circle r="215" stroke-dasharray="1 8" stroke-width="5" opacity=".32"/>
      <circle r="288" opacity=".12"/><circle r="365" opacity=".09"/>
      <path d="M-205 0a205 205 0 0 1 120-187M205 0a205 205 0 0 1-120 187" opacity=".8" stroke-width="2"/>
      <g transform="rotate(-31)">
        <ellipse rx="460" ry="134" opacity=".36"/><ellipse rx="476" ry="139" opacity=".13"/>
        <path d="M-500 0H500" opacity=".15" stroke-dasharray="3 7"/>
        <g fill="#ff7056" stroke="none">
          <circle cx="-288" r="4"/><circle cx="365" r="3"/>
          <circle cx="230" cy="-116" r="5"/><circle cx="-325" cy="95" r="4"/>
          <circle cx="230" cy="-116" r="13" opacity=".16"/><circle cx="-325" cy="95" r="11" opacity=".16"/>
        </g>
      </g>
    </g>
    <path d="M0-332v105M0 227v105M-332 0h105M227 0h105" stroke="#ffb398" opacity=".22"/>
    <path d="M-6-288h12M-6 288H6M-288-6V6M288-6V6" stroke="#ffb398" opacity=".9"/>
  </svg>
  <img class="crest" alt="" src="/static/saker-favicon.svg">
  <div class="caption">SAKER &nbsp; / &nbsp; SECURITY CONSOLE</div>
</div>
<main>
<form method="post" action="/login">
  <h1>登录控制台</h1>
  <p>输入 Saker 控制台令牌，会话有效期为 12 小时。</p>
  <input type="hidden" name="next" value="{{next}}">
  <label for="token">控制台令牌</label>
  <div class="field">
    <svg aria-hidden="true" width="19" height="19" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linejoin="round">
      <path d="M10 13a7 7 0 1 1 4 4l-2 2H9v3H2v-5l7-7"/><circle cx="17" cy="7" r="1.5"/>
    </svg>
    <input id="token" name="token" type="password" autofocus autocomplete="current-password"
           required autocapitalize="none" spellcheck="false" placeholder="输入或粘贴令牌" aria-describedby="err">
    <button type="button" id="reveal" aria-label="显示令牌" title="显示令牌" aria-pressed="false" hidden>
      <svg aria-hidden="true" width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7">
        <path d="M2 12Q12-4 22 12Q12 28 2 12Z"/><circle cx="12" cy="12" r="3.5"/><line x1="3" y1="3" x2="21" y2="21"/>
      </svg>
    </button>
  </div>
  <div id="err" role="alert">{{err}}</div>
  <button type="submit">进入控制台
    <svg aria-hidden="true" width="19" height="19" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
      <path d="M4 12h16m-7-7 7 7-7 7"/>
    </svg>
  </button>
  <details>
    <summary>在哪里找到令牌？<svg aria-hidden="true" width="14" height="14" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6"><path d="m3 6 5 5 5-5"/></svg></summary>
    自动生成的令牌保存在数据目录的 <code>console.token</code> 文件里，启动日志会显示文件路径。<br>
    如果启动时指定了令牌，请查看 <code>--console-token</code>、<code>--console-token-file</code> 或环境变量 <code>SAKER_CONSOLE_TOKEN</code>。
  </details>
</form>
</main>
<script>
const field = document.getElementById('token')
const reveal = document.getElementById('reveal')
reveal.hidden = false
function showToken(show) {
  field.type = show ? 'text' : 'password'
  reveal.setAttribute('aria-pressed', String(show))
  reveal.title = show ? '隐藏令牌' : '显示令牌'
}
reveal.addEventListener('click', () => showToken(field.type === 'password'))
field.form.addEventListener('submit', () => showToken(false))
window.addEventListener('pagehide', () => showToken(false))
</script>
</body></html>`

func renderLogin(next, errBlock string) string {
	return strings.NewReplacer(
		"{{next}}", html.EscapeString(next),
		"{{err}}", errBlock,
	).Replace(loginHTML)
}
