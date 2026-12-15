package api

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/retrieval"
)

// TestFactQueryEchoAndOrderValidation pins the API side of the semantic-session
// fix: order is parsed strictly (an unknown value is a 400-class error instead
// of silently meaning newest), the fact page echoes the effective filters, and
// the semantic mode echo reaches the HTTP payload.
func TestFactQueryEchoAndOrderValidation(t *testing.T) {
	req := httptest.NewRequest("GET", "/api/facts?mode=semantic&q=shared&kind=note&intent=in_1&status=active&tag=keep&sort=&order=oldest", nil)
	q, err := factQuery(req)
	if err != nil {
		t.Fatalf("factQuery: %v", err)
	}
	if !q.Ascending || q.Mode != "semantic" || q.Q != "shared" || q.Kind != "note" ||
		q.Intent != "in_1" || q.Status != "active" || q.Tag != "keep" {
		t.Fatalf("factQuery = %+v", q)
	}

	bad := httptest.NewRequest("GET", "/api/facts?order=sideways", nil)
	if _, err := factQuery(bad); err == nil || !strings.Contains(err.Error(), "order") {
		t.Fatalf("unknown order error = %v", err)
	}

	page := retrieval.FactPage{
		Facts: []model.Fact{},
		Query: &retrieval.AppliedQuery{
			Q: "shared", Kind: "note", Intent: "in_1", Status: "active", Tag: "keep",
			Mode: "semantic", Order: "semantic_rank",
		},
	}
	raw, err := json.Marshal(factPageView(page))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`"query":{`, `"q":"shared"`, `"kind":"note"`, `"intent":"in_1"`,
		`"status":"active"`, `"tag":"keep"`, `"mode":"semantic"`, `"order":"semantic_rank"`,
	} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("fact page JSON missing %q: %s", want, raw)
		}
	}
}
