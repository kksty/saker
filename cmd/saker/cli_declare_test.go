package main

// Tests for `saker declare`: the CLI merges the harness invocation identity into
// the observation and posts to the participant base, so the prompt never has to
// teach curl quoting or session ids.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type cliDeclareCapture struct {
	path string
	auth string
	body map[string]any
}

func cliDeclareEnv(base string) func(string) string {
	return func(key string) string {
		switch key {
		case "SAKER_AGENT":
			return base
		case "SAKER_AUTH":
			return "Authorization: Bearer tok-123"
		case "CYBER_INVOCATION_SESSION":
			return "sess-1"
		case "CYBER_INVOCATION_TURN":
			return "turn-1"
		case "CYBER_INVOCATION_CALL":
			return "call-1"
		}
		return ""
	}
}

func TestCLIDeclareMergesInvocationIdentity(t *testing.T) {
	captured := cliDeclareCapture{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		captured.path = r.URL.Path
		captured.auth = r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&captured.body)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"fact_id":"f_1","changed":true}`)
	}))
	defer srv.Close()

	var out, errOut bytes.Buffer
	// The body names a forged session id on purpose: the CLI must replace it
	// with the platform-owned identity from the tool environment.
	body := `{"kind":"vuln","title":"SQL 注入","session_id":"forged","call_id":"forged"}`
	code := runCLIWithIO([]string{"declare"}, strings.NewReader(body), &out, &errOut, cliDeclareEnv(srv.URL+"/agent/p1/api"))
	if code != 0 {
		t.Fatalf("declare exit = %d, stderr = %s", code, errOut.String())
	}
	if captured.path != "/agent/p1/api/declarations" || captured.auth != "Bearer tok-123" {
		t.Fatalf("request = path %q auth %q", captured.path, captured.auth)
	}
	for key, want := range map[string]string{
		"session_id": "sess-1", "turn_id": "turn-1", "call_id": "call-1",
		"kind": "vuln", "title": "SQL 注入",
	} {
		if got, _ := captured.body[key].(string); got != want {
			t.Fatalf("body[%s] = %v, want %q; body=%v", key, captured.body[key], want, captured.body)
		}
	}
	if !strings.Contains(out.String(), `"fact_id":"f_1"`) {
		t.Fatalf("response = %q", out.String())
	}
}

func TestCLIDeclareInlineJSONAndRefusal(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		fmt.Fprint(w, `{"error":"工具调用身份与运行记录不符","code":"invocation_mismatch"}`)
	}))
	defer srv.Close()

	var out, errOut bytes.Buffer
	code := runCLIWithIO([]string{"declare", "--json", `{"kind":"note","title":"观察"}`},
		strings.NewReader(""), &out, &errOut, cliDeclareEnv(srv.URL+"/agent/p1/api"))
	if code != 1 {
		t.Fatalf("refused declaration exit = %d, stderr = %s", code, errOut.String())
	}
	if !strings.Contains(errOut.String(), "invocation_mismatch") {
		t.Fatalf("refusal was not surfaced: %q", errOut.String())
	}
}

func TestCLIDeclareRequiresToolInvocation(t *testing.T) {
	env := func(key string) string {
		switch key {
		case "SAKER_AGENT":
			return "http://127.0.0.1:1/agent/p1/api"
		case "SAKER_AUTH":
			return "Bearer tok-123"
		}
		return ""
	}
	var out, errOut bytes.Buffer
	code := runCLIWithIO([]string{"declare", "--json", `{"kind":"note","title":"观察"}`},
		strings.NewReader(""), &out, &errOut, env)
	if code != 2 || !strings.Contains(errOut.String(), "CYBER_INVOCATION") {
		t.Fatalf("missing invocation = exit %d, stderr %q", code, errOut.String())
	}
}

func TestCLIDeclareRejectsNonObject(t *testing.T) {
	var out, errOut bytes.Buffer
	code := runCLIWithIO([]string{"declare", "--json", `[1,2]`},
		strings.NewReader(""), &out, &errOut, cliDeclareEnv("http://127.0.0.1:1/agent/p1/api"))
	if code != 2 || !strings.Contains(errOut.String(), "JSON 对象") {
		t.Fatalf("non-object = exit %d, stderr %q", code, errOut.String())
	}
}
