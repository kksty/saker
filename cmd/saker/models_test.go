package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/settings"
)

func TestListModelsOpenAI(t *testing.T) {
	var gotAuth string
	base := newInProcessHost(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			t.Errorf("path = %s", r.URL.Path)
		}
		gotAuth = r.Header.Get("Authorization")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{
				{"id": "gpt-4o", "max_output_tokens": 16384},
				{"id": "gpt-4o-mini"},
				{"id": "gpt-4o"},
			},
		})
	}))

	models, limits, err := listModels(context.Background(), settings.Model{
		BaseURL:  base + "/v1",
		APIKey:   "k",
		Provider: "openai",
	})
	if err != nil {
		t.Fatal(err)
	}
	if gotAuth != "Bearer k" {
		t.Fatalf("auth = %q", gotAuth)
	}
	if len(models) != 2 || models[0] != "gpt-4o" || models[1] != "gpt-4o-mini" {
		t.Fatalf("models = %v", models)
	}
	// The output ceiling is part of the catalogue: settings uses it to clamp
	// max_tokens so the decider and harness never ask for more than the model
	// accepts.
	if limits["gpt-4o"] != 16384 {
		t.Fatalf("limits = %v", limits)
	}
	if _, ok := limits["gpt-4o-mini"]; ok {
		t.Fatalf("a model without max_output_tokens must not get a fake limit: %v", limits)
	}
}

// The configured base is usually a bare host (the harness contract adds /v1).
// The model list has to follow chat completions there instead of asking the
// gateway for /models, which is why "检测" failed on such a profile.
func TestListModelsAddsV1LikeChat(t *testing.T) {
	base := newInProcessHost(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			t.Errorf("path = %s, want /v1/models", r.URL.Path)
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]string{{"id": "m1"}}})
	}))

	models, _, err := listModels(context.Background(), settings.Model{
		BaseURL: base, APIKey: "k", Provider: "openai",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 1 || models[0] != "m1" {
		t.Fatalf("models = %v", models)
	}
}

func TestListModelsAnthropic(t *testing.T) {
	base := newInProcessHost(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			t.Errorf("path = %s", r.URL.Path)
		}
		if r.Header.Get("x-api-key") != "ak" || r.Header.Get("anthropic-version") == "" {
			t.Errorf("headers = %v", r.Header)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]string{{"id": "claude-sonnet-4-5"}},
		})
	}))

	models, _, err := listModels(context.Background(), settings.Model{
		BaseURL:  base,
		APIKey:   "ak",
		Provider: "anthropic",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 1 || models[0] != "claude-sonnet-4-5" {
		t.Fatalf("models = %v", models)
	}
}

func TestListModelsReportsHTTPError(t *testing.T) {
	base := newInProcessHost(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":"bad key"}`, http.StatusUnauthorized)
	}))

	if _, _, err := listModels(context.Background(), settings.Model{
		BaseURL: base + "/v1",
		APIKey:  "k",
	}); err == nil {
		t.Fatal("expected an error for 401")
	}
}

// The detected catalogue's max_output_tokens caps an explicit setting; zero
// (not set) stays zero so the harness/provider default applies.
func TestClampMaxTokensUsesDetectedLimit(t *testing.T) {
	h := &hub{modelLimits: map[string]int{"kimi-k3-1": 32000}}

	got := h.clampMaxTokens(settings.Model{Model: "kimi-k3-1", MaxTokens: 40000})
	if got.MaxTokens != 32000 {
		t.Fatalf("clamped max_tokens = %d, want 32000", got.MaxTokens)
	}
	if got := h.clampMaxTokens(settings.Model{Model: "kimi-k3-1"}); got.MaxTokens != 0 {
		t.Fatalf("unset max_tokens must stay unset, got %d", got.MaxTokens)
	}
	if got := h.clampMaxTokens(settings.Model{Model: "unknown", MaxTokens: 40000}); got.MaxTokens != 40000 {
		t.Fatalf("unknown model must not be clamped, got %d", got.MaxTokens)
	}
}

// A draft used to need a save and an inference before the catalogue was
// reachable. Exercise both HTTP handlers against a different, unsaved URL.
func TestModelsDraftDoesNotSaveOrMixRequests(t *testing.T) {
	h, _ := singleModelHub(t)
	saved := h.settings.Effective()
	posts, gets := 0, 0
	url := newInProcessHost(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer draft-key" {
			t.Error("unexpected key")
		}
		switch r.URL.Path {
		case "/v1/models":
			gets++
			items := make([]modelLimitDoc, 350)
			for i := range items {
				items[i].ID = fmt.Sprintf("model-%03d", i)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": items})
		case "/v1/chat/completions":
			posts++
			fmt.Fprint(w, `{"model":"served","choices":[{"message":{"content":"OK"},"finish_reason":"stop"}]}`)
		default:
			t.Error(r.URL.Path)
		}
	}))
	call := func(handler http.HandlerFunc, model, key string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(settings.Model{BaseURL: url, APIKey: key, Model: model, Provider: "openai"})
		rec := httptest.NewRecorder()
		handler(rec, httptest.NewRequest("POST", "/", strings.NewReader(string(body))))
		return rec
	}
	for _, handler := range []http.HandlerFunc{h.serveModels, h.serveModelCheck} {
		if res := call(handler, "alias", ""); res.Code != 400 {
			t.Fatalf("reused stored key: %d", res.Code)
		}
	}
	if posts+gets != 0 {
		t.Fatal("sent a credential to an edited URL")
	}
	if res := call(h.serveModels, "", "draft-key"); res.Code != 200 || !strings.Contains(res.Body.String(), "model-349") || posts != 0 || gets != 1 {
		t.Fatalf("list truncated or coupled to inference: %d, %d/%d", res.Code, posts, gets)
	}
	if res := call(h.serveModelCheck, "alias", "draft-key"); res.Code != 200 || !strings.Contains(res.Body.String(), "served") || posts != 1 || gets != 1 {
		t.Fatalf("check: %s, %d/%d", res.Body, posts, gets)
	}
	if h.settings.Effective() != saved {
		t.Error("probe changed settings")
	}
}

// The output limit for an identically named model can differ by gateway,
// and a refreshed catalogue may no longer advertise a cap.
func TestModelLimitsBelongToEndpoint(t *testing.T) {
	h := &hub{}
	m := settings.Model{BaseURL: "https://one.test", Model: "route", MaxTokens: 80}
	h.rememberModelLimits(m, map[string]int{"route": 40})
	if h.clampMaxTokens(m).MaxTokens != 40 {
		t.Error("missing cap")
	}
	other := m
	other.BaseURL = "https://two.test"
	if h.clampMaxTokens(other).MaxTokens != 80 {
		t.Error("cap crossed endpoints")
	}
	h.rememberModelLimits(m, nil)
	if h.clampMaxTokens(m).MaxTokens != 80 {
		t.Error("obsolete cap")
	}
}

// List and inference errors can echo a key which isn't on disk yet.
func TestModelsDraftErrorsMaskKey(t *testing.T) {
	h, _ := singleModelHub(t)
	url := newInProcessHost(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "invalid draft-secret", 401)
	}))
	for _, handler := range []http.HandlerFunc{h.serveModels, h.serveModelCheck} {
		rec := httptest.NewRecorder()
		body, _ := json.Marshal(settings.Model{BaseURL: url, APIKey: "draft-secret", Model: "alias"})
		handler(rec, httptest.NewRequest("POST", "/", strings.NewReader(string(body))))
		if strings.Contains(rec.Body.String(), "draft-secret") || !strings.Contains(rec.Body.String(), "401") {
			t.Errorf("bad error: %s", rec.Body)
		}
	}
}
