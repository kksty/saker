package api

import (
	"net/http"
	"testing"
)

func TestLegacyGoalDefinitionRoutesAreRetired(t *testing.T) {
	s, _ := newBindingServer(t)
	for _, tc := range []struct {
		path string
		body map[string]any
	}{
		{"/api/goals", map[string]any{"statement": "新的终点"}},
		{"/api/goals/g_1/update", map[string]any{"statement": "新的终点", "revision": 1}},
		{"/api/project/append-goal", map[string]any{"statement": "新的终点", "idempotency_key": "append-1"}},
	} {
		rec := call(t, s, http.MethodPost, tc.path, tc.body)
		if rec.Code != http.StatusMethodNotAllowed && rec.Code != http.StatusNotFound {
			t.Fatalf("POST %s = %d %s, want 404/405 for a retired definition route", tc.path, rec.Code, rec.Body.String())
		}
	}
	if goals := s.Store.Goals(); len(goals) != 0 {
		t.Fatalf("retired definition routes created goals: %+v", goals)
	}
	if task, ok := s.Store.Document("task"); ok {
		t.Fatalf("retired definition routes created a task document: %+v", task)
	}
	if list := call(t, s, http.MethodGet, "/api/goals", nil); list.Code != http.StatusOK {
		t.Fatalf("the read-only goal list should remain available: %d %s", list.Code, list.Body.String())
	}
}
