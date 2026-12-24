package api

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

const (
	testAPIKey      = "sk-live-0123456789abcdef" // gitleaks:allow -- deliberately fictional redaction fixture
	testConsoleTok  = "console-token-abcdef0123456789"
	testWeirdSecret = `we"ird-key-0123456789`
)

func redactTestServer(t *testing.T) (*Server, *store.Store) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	s := New(st, nil, dir, filepath.Join(dir, "cases"))
	s.Secrets = func() []string {
		return []string{testAPIKey, testConsoleTok, testWeirdSecret, "short"}
	}
	return s, st
}

func readJournalLines(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	trimmed := strings.TrimRight(string(data), "\n")
	if trimmed == "" {
		return nil
	}
	lines := strings.Split(trimmed, "\n")
	for i, line := range lines {
		if !json.Valid([]byte(line)) {
			t.Fatalf("journal line %d is not valid JSON after redaction: %s", i, line)
		}
	}
	return lines
}

func TestJournalRedactsKnownSecrets(t *testing.T) {
	s, st := redactTestServer(t)
	run, err := st.AddRun(model.Run{Node: "local"})
	if err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(s.DataDir, "runs", run.ID+".jsonl")
	if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := s.openJournal(run.ID, logPath); err != nil {
		t.Fatal(err)
	}
	raw := json.RawMessage(`{"request":{"authorization":"Bearer ` + testAPIKey + `"},"console":"` + testConsoleTok + `"}`)
	if err := s.appendRunEvent(run.ID, executor.Event{
		Kind: executor.KindError,
		Tool: "shell",
		Text: "provider rejected key " + testAPIKey + " (token " + testConsoleTok + ")",
		Raw:  raw,
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.appendRunEvent(run.ID, executor.Event{
		Kind: executor.KindMessage, Role: "assistant", Text: "token is " + testWeirdSecret,
	}); err != nil {
		t.Fatal(err)
	}
	s.appendCollabEvent(run.ID, model.Message{ID: "m1", Text: "forwarded " + testConsoleTok}, "in", "accepted")
	s.noteRunEvent(run.ID, time.Now(), executor.KindError, "", "leak "+testAPIKey)
	s.closeJournal(run.ID)

	lines := readJournalLines(t, logPath)
	if len(lines) != 3 {
		t.Fatalf("lines = %d, want 3: %v", len(lines), lines)
	}
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	content := string(data)
	for _, secret := range []string{testAPIKey, testConsoleTok, testWeirdSecret} {
		if strings.Contains(content, secret) {
			t.Fatalf("journal kept secret %q:\n%s", secret, content)
		}
	}
	if escaped := strings.Trim(string(mustJSON(t, testWeirdSecret)), `"`); strings.Contains(content, escaped) {
		t.Fatalf("journal kept the escaped form of the weird secret:\n%s", content)
	}
	if !strings.Contains(content, "***") {
		t.Fatalf("journal has no redaction marker:\n%s", content)
	}
	if strings.Contains(content, "sh***") || strings.Contains(content, "shor") {
		t.Fatalf("short non-secret value was redacted:\n%s", content)
	}

	got, ok := st.GetRun(run.ID)
	if !ok {
		t.Fatal("run disappeared")
	}
	if strings.Contains(got.LastEventText, testAPIKey) {
		t.Fatalf("pulse kept the key: %q", got.LastEventText)
	}
	if !strings.Contains(got.LastEventText, "***") {
		t.Fatalf("pulse was not redacted: %q", got.LastEventText)
	}
}

func TestJournalWithoutSecretProviderKeepsText(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	s := New(st, nil, dir, filepath.Join(dir, "cases"))
	run, err := st.AddRun(model.Run{Node: "local"})
	if err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(s.DataDir, "runs", run.ID+".jsonl")
	if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := s.openJournal(run.ID, logPath); err != nil {
		t.Fatal(err)
	}
	if err := s.appendRunEvent(run.ID, executor.Event{Kind: executor.KindError, Text: "normal text"}); err != nil {
		t.Fatal(err)
	}
	s.closeJournal(run.ID)
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "normal text") {
		t.Fatalf("unconfigured server altered the journal: %s", data)
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	encoded, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return encoded
}

func redactServerWithSecrets(t *testing.T, secrets ...string) (*Server, *store.Store) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	s := New(st, nil, dir, filepath.Join(dir, "cases"))
	s.Secrets = func() []string { return append([]string(nil), secrets...) }
	return s, st
}

func newJournalRun(t *testing.T, s *Server, st *store.Store) (model.Run, string) {
	t.Helper()
	run, err := st.AddRun(model.Run{Node: "local"})
	if err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(s.DataDir, "runs", run.ID+".jsonl")
	if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := s.openJournal(run.ID, logPath); err != nil {
		t.Fatal(err)
	}
	return run, logPath
}

func TestJournalRedactsTruncatedSecretPrefixes(t *testing.T) {
	key := "sk-test-key-30" + "abcdefghijklmnopqrstuvwxyz0123456789"
	s, st := redactServerWithSecrets(t, key)
	run, logPath := newJournalRun(t, s, st)

	for _, n := range []int{12, 16, 30} {
		if err := s.appendRunEvent(run.ID, executor.Event{
			Kind: executor.KindToolResult, Tool: "shell",
			Text: "clipped tool_result tail: " + key[:n],
		}); err != nil {
			t.Fatal(err)
		}
	}
	s.noteRunEvent(run.ID, time.Now(), executor.KindToolResult, "shell", "pulse "+key[:30])
	s.closeJournal(run.ID)

	lines := readJournalLines(t, logPath)
	if len(lines) != 3 {
		t.Fatalf("lines = %d, want 3", len(lines))
	}
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	content := string(data)
	for _, n := range []int{12, 16, 30} {
		if strings.Contains(content, key[:n]) {
			t.Fatalf("journal kept the %d-byte prefix %q:\n%s", n, key[:n], content)
		}
	}
	if !strings.Contains(content, redactedValue) {
		t.Fatalf("no placeholder in:\n%s", content)
	}
	got, ok := st.GetRun(run.ID)
	if !ok {
		t.Fatal("run disappeared")
	}
	if strings.Contains(got.LastEventText, key[:12]) {
		t.Fatalf("pulse kept the truncated prefix: %q", got.LastEventText)
	}
}

func TestJournalRedactsWeirdSecretPrefixes(t *testing.T) {
	secret := `sk-"weird\key-0123456789abcdefghij`
	s, st := redactServerWithSecrets(t, secret)
	run, logPath := newJournalRun(t, s, st)
	for _, n := range []int{12, 16, 20} {
		prefix := secret[:n]
		if err := s.appendRunEvent(run.ID, executor.Event{
			Kind: executor.KindError, Text: "prefix -> " + prefix,
		}); err != nil {
			t.Fatal(err)
		}
	}
	s.closeJournal(run.ID)
	lines := readJournalLines(t, logPath)
	if len(lines) != 3 {
		t.Fatalf("lines = %d", len(lines))
	}
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	content := string(data)
	for _, n := range []int{12, 16, 20} {
		prefix := secret[:n]
		if strings.Contains(content, prefix) || strings.Contains(content, jsonEscapedInner(prefix)) {
			t.Fatalf("journal kept the %d-byte weird prefix:\n%s", n, content)
		}
	}
	if !strings.Contains(content, redactedValue) {
		t.Fatalf("no placeholder in:\n%s", content)
	}
}

func TestJournalPrefixRuleIgnoresShorterFragments(t *testing.T) {
	key := "sk-test-key-30" + "abcdefghijklmnopqrstuvwxyz0123456789"
	s, st := redactServerWithSecrets(t, key)
	run, logPath := newJournalRun(t, s, st)
	if err := s.appendRunEvent(run.ID, executor.Event{
		Kind: executor.KindMessage, Text: "ordinary text " + key[:11] + " remains",
	}); err != nil {
		t.Fatal(err)
	}
	s.closeJournal(run.ID)
	content := string(readFile(t, logPath))
	if !strings.Contains(content, key[:11]) {
		t.Fatalf("an 11-byte fragment (below the prefix floor) was redacted:\n%s", content)
	}
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestPlainToolArgumentsBecomeRedactable(t *testing.T) {
	key := "sk-live-arguments-abcdef0123456789"
	s, st := redactServerWithSecrets(t, key)
	run, logPath := newJournalRun(t, s, st)

	command := `{"command":"curl -H 'Authorization: Bearer ` + key + `' https://10.0.0.5/"}`
	encoded := base64.StdEncoding.EncodeToString([]byte(command))
	harness := json.RawMessage(`{"tool_call":{"id":"c1","name":"bash","arguments":{"data":"` + encoded + `","media_type":"application/json"}}}`)
	if strings.Contains(string(harness), key) {
		t.Fatal("fixture is wrong: the harness shape is supposed to hide the key in base64")
	}

	plain, problem := executor.PlainToolArguments(harness)
	if problem != "" {
		t.Fatalf("a decodable harness payload reported %q", problem)
	}
	if err := s.appendRunEvent(run.ID, executor.Event{
		Kind: executor.KindToolCall, Tool: "bash",
		Raw: plain,
	}); err != nil {
		t.Fatal(err)
	}
	s.closeJournal(run.ID)

	content := string(readFile(t, logPath))
	if strings.Contains(content, key) {
		t.Fatalf("journal kept the key from the arguments:\n%s", content)
	}
	if !strings.Contains(content, redactedValue) {
		t.Fatalf("no redaction marker: the key was not seen at all:\n%s", content)
	}
	if !strings.Contains(content, `"name":"bash"`) {
		t.Fatalf("the rewritten call lost its identity:\n%s", content)
	}
}

func TestUndecodableArgumentsAreTextAndNamed(t *testing.T) {
	s, st := redactServerWithSecrets(t, "sk-live-unused-0000000000")
	run, logPath := newJournalRun(t, s, st)

	ev := executor.ParseLine(`{"tool_call":{"id":"c9","name":"bash","arguments":{"data":"not base64!!"}}}`)
	if ev.Kind != executor.KindToolCall || ev.Warning == "" {
		t.Fatalf("fixture is wrong: parse = %+v", ev)
	}
	if err := s.appendRunEvent(run.ID, ev); err != nil {
		t.Fatal(err)
	}
	s.closeJournal(run.ID)
	content := string(readFile(t, logPath))
	if strings.Contains(content, `"arguments":{`) {
		t.Fatalf("the journal kept the undecodable object shape:\n%s", content)
	}
	if !strings.Contains(content, `"warning":"`) {
		t.Fatalf("the anomaly left no warning in the journal:\n%s", content)
	}
}
