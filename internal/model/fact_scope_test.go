package model

import "testing"

func TestNormalizeScopeSupportsSourceScopes(t *testing.T) {
	cases := []struct {
		kind  string
		value string
		label string
	}{
		{ScopeRepo, "app", "repo:app"},
		{ScopeFile, "src/auth.go", "file:src/auth.go"},
		{ScopeCommit, "abc1234", "commit:abc1234"},
	}
	for _, tc := range cases {
		scope, reason := NormalizeScope(&FactScope{Kind: " " + tc.kind + " ", Value: " " + tc.value + " "})
		if reason != "" {
			t.Fatalf("NormalizeScope(%s) reason = %q", tc.kind, reason)
		}
		if scope.Kind != tc.kind || scope.Value != tc.value || scope.Label() != tc.label {
			t.Fatalf("NormalizeScope(%s) = %+v, label %q", tc.kind, scope, scope.Label())
		}
	}
}

func TestNormalizeScopeRejectsEmptySourceScopes(t *testing.T) {
	for _, kind := range []string{ScopeRepo, ScopeFile, ScopeCommit} {
		if _, reason := NormalizeScope(&FactScope{Kind: kind, Value: "  "}); reason == "" {
			t.Fatalf("empty %s scope must be rejected", kind)
		}
		if _, reason := NormalizeScope(&FactScope{Kind: kind, Value: "src/auth.go\nnext"}); reason == "" {
			t.Fatalf("multiline %s scope must be rejected", kind)
		}
	}
}
