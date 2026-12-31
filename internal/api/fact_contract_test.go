package api

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStructuredDeclarationRejectsServiceEndpointShape(t *testing.T) {
	f := newDeclarationFixture(t)
	rec := f.post(t, map[string]any{
		"session_id": "sess-root", "turn_id": "turn-1", "call_id": "call-1",
		"declaration_id": "svc-endpoint", "kind": "service",
		"title":      "10.0.0.5:443 WAF 拦截",
		"summary":    "端点行为被错误声明为 service",
		"claim_form": "observation",
		"applies_to": map[string]any{"kind": "endpoint", "value": "/admin"},
		"evidence":   []string{"raw/blocked.txt"},
		"confidence": "observed",
		"proof":      "dynamic",
	})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("service+endpoint declaration = %d %s, want 422", rec.Code, rec.Body.String())
	}
	for _, want := range []string{"kind=note", "applies_to", "result:*"} {
		if !strings.Contains(rec.Body.String(), want) {
			t.Fatalf("rejection %q does not point at %q", rec.Body.String(), want)
		}
	}
	if facts := f.server.Store.ListFacts("", 0); len(facts) != 0 {
		t.Fatalf("rejected declaration wrote facts: %+v", facts)
	}
}

func TestStructuredDeclarationAcceptsNoteEndpointObservation(t *testing.T) {
	f := newDeclarationFixture(t)
	if err := os.MkdirAll(filepath.Join(f.work, "raw"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.work, "raw", "blocked.txt"), []byte("403 WAF_BLOCKED"), 0o600); err != nil {
		t.Fatal(err)
	}
	rec := f.post(t, map[string]any{
		"session_id": "sess-root", "turn_id": "turn-1", "call_id": "call-1",
		"declaration_id": "note-endpoint", "kind": "note",
		"title":      "/admin WAF 拦截",
		"summary":    "匿名请求返回 403 WAF_BLOCKED",
		"claim_form": "observation",
		"applies_to": map[string]any{"kind": "endpoint", "value": "/admin"},
		"tags":       []string{"attempt", "result:blocked"},
		"evidence":   []string{"raw/blocked.txt"},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("note+endpoint declaration = %d %s, want 200", rec.Code, rec.Body.String())
	}
	var out struct {
		FactID string `json:"fact_id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	fact, ok := f.server.Store.FactByID(out.FactID)
	if !ok || fact.Kind != "note" || fact.AppliesTo == nil || fact.AppliesTo.Kind != "endpoint" {
		t.Fatalf("stored note fact = %+v", fact)
	}
}
