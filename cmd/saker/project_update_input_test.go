package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/project"
)

func TestUpdateProjectRejectsUnknownFieldsAndTrailingValuesBeforeWriting(t *testing.T) {
	m, err := project.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p, err := m.Create("Acme", "acme.example")
	if err != nil {
		t.Fatal(err)
	}
	h := &hub{mgr: m, cfg: hubConfig{}, kits: map[string]*kit{}}

	put := func(body string) (int, map[string]any) {
		r := httptest.NewRequest(http.MethodPut, "/api/projects/"+p.ID, strings.NewReader(body))
		rec := httptest.NewRecorder()
		h.updateProject(rec, r, p.ID)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	for _, body := range []string{
		"null", "{}", "[]",
		`{"max_runs":2,"unknown":true}`,
		`{"max_runs":2} {}`,
		`{"max_runs":2} invalid`,
	} {
		code, out := put(body)
		if code != http.StatusBadRequest {
			t.Fatalf("%s = %d %v, want 400", body, code, out)
		}
		if msg, _ := out["error"].(string); msg == "" {
			t.Fatalf("%s rejection has no explanation: %v", body, out)
		}
	}
	if _, ok := m.Get(p.ID).MaxRunsOverride(); ok {
		t.Fatal("a rejected update changed the concurrency limit")
	}
}
