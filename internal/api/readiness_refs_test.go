package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/model"
)

// readinessRows decodes the premise rows of one readiness body keyed by fact id.
func readinessRows(t *testing.T, body []byte) map[string]map[string]any {
	t.Helper()
	var out struct {
		Premises []map[string]any `json:"premises"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("readiness is not JSON: %v\n%s", err, body)
	}
	rows := make(map[string]map[string]any, len(out.Premises))
	for _, row := range out.Premises {
		id, _ := row["id"].(string)
		rows[id] = row
	}
	return rows
}

// rowRefList decodes one premise row's refs back into model.Ref, so assertions
// compare the {scheme,locator} pairs rather than JSON object key order.
func rowRefList(t *testing.T, row map[string]any) []model.Ref {
	t.Helper()
	raw, err := json.Marshal(row["refs"])
	if err != nil {
		t.Fatal(err)
	}
	var out []model.Ref
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("refs is not a [{scheme,locator}] array: %v\n%s", err, raw)
	}
	return out
}

func refsEqual(got, want []model.Ref) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range want {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

// Readiness is a current-status view: a recorded premise whose fact carries
// citations without a registered original (missing file, URL, artifact) must
// expose them in the same {scheme,locator} shape as the agent fact view, so the
// reader can see the citation exists even though it is not evidence. A
// withdrawn row is not a current premise and a missing mount has no fact to
// read, so neither newly exposes refs (operator and session alike), and the
// retained declared path set still never travels in readiness.
func TestReadinessExposesRefsOnlyOnRecordedRows(t *testing.T) {
	s, p := newBindingServer(t)
	recorded, err := p.Store.AddFact(model.Fact{
		Kind: "vuln", Title: "只有引用无原件",
		Refs: []model.Ref{
			{Scheme: model.RefFile, Locator: "raw/missing.txt"},
			{Scheme: model.RefURL, Locator: "https://target.example/admin"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	mixed, err := p.Store.AddFact(model.Fact{
		Kind: "vuln", Title: "一条证据加一条缺失引用", EvidenceIDs: []string{"e_ok"},
		PendingEvidence: []string{"raw/declared-a.txt"},
		Refs:            []model.Ref{{Scheme: model.RefFile, Locator: "raw/gone.txt"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	withdrawn, err := p.Store.AddFact(model.Fact{
		Kind: "vuln", Title: "已撤回的引用",
		Refs: []model.Ref{{Scheme: model.RefFile, Locator: "raw/old.txt"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Withdrawal is recorded through the store's own operation (AddFact does
	// not accept an authored retraction field).
	if _, err := p.Store.WithdrawFact(withdrawn.ID, collab.OperatorID, "", "测试撤回：不再作为当前前提"); err != nil {
		t.Fatal(err)
	}
	in, err := p.Store.CreateIntent(model.Intent{
		Title:       "挂载四类前提",
		FromFactIDs: []string{recorded.ID, mixed.ID, withdrawn.ID, "f_missing"},
	})
	if err != nil {
		t.Fatal(err)
	}

	wantRecorded := []model.Ref{
		{Scheme: model.RefFile, Locator: "raw/missing.txt"},
		{Scheme: model.RefURL, Locator: "https://target.example/admin"},
	}
	wantMixed := []model.Ref{{Scheme: model.RefFile, Locator: "raw/gone.txt"}}
	check := func(name string, rows map[string]map[string]any) {
		t.Helper()
		if got := rowRefList(t, rows[recorded.ID]); !refsEqual(got, wantRecorded) {
			t.Fatalf("%s recorded refs = %+v, want %+v", name, got, wantRecorded)
		}
		if rows[recorded.ID]["evidence"] != float64(0) {
			t.Fatalf("%s refs-only evidence count = %v", name, rows[recorded.ID]["evidence"])
		}
		if got := rowRefList(t, rows[mixed.ID]); !refsEqual(got, wantMixed) {
			t.Fatalf("%s mixed refs = %+v, want %+v", name, got, wantMixed)
		}
		if rows[mixed.ID]["evidence"] != float64(1) || rows[mixed.ID]["declared_evidence"] != float64(1) {
			t.Fatalf("%s mixed counts = %v", name, rows[mixed.ID])
		}
		for _, id := range []string{withdrawn.ID, "f_missing"} {
			row, ok := rows[id]
			if !ok {
				t.Fatalf("%s missing row %s", name, id)
			}
			if _, present := row["refs"]; present {
				t.Fatalf("%s newly exposed refs on %s row: %v", name, row["status"], row)
			}
		}
		if rows[withdrawn.ID]["status"] != premiseWithdrawn || rows["f_missing"]["status"] != premiseMissing {
			t.Fatalf("%s statuses = withdrawn:%v missing:%v", name, rows[withdrawn.ID]["status"], rows["f_missing"]["status"])
		}
	}

	// Direct projection.
	got := s.readiness(p.Store.Snapshot(), in, false)
	projected := map[string]map[string]any{}
	for _, row := range got.Premises {
		raw, _ := json.Marshal(row)
		var obj map[string]any
		if err := json.Unmarshal(raw, &obj); err != nil {
			t.Fatal(err)
		}
		projected[row.ID] = obj
	}
	check("projection", projected)

	// Operator HTTP.
	op := call(t, s, http.MethodGet, "/api/intents/"+in.ID+"/readiness", nil)
	if op.Code != http.StatusOK {
		t.Fatalf("operator readiness = %d %s", op.Code, op.Body.String())
	}
	check("operator", readinessRows(t, op.Body.Bytes()))
	for _, leaked := range []string{"raw/declared-a.txt", "pending_evidence"} {
		if strings.Contains(op.Body.String(), leaked) {
			t.Fatalf("operator readiness leaked declared path %q: %s", leaked, op.Body.String())
		}
	}

	// Session HTTP: the same rows, refs only on recorded premises; the session
	// redaction still clears the withdrawn title and adds no refs.
	id := collab.Identity{ProjectID: p.ID, ParticipantID: "executor:readiness-test"}
	req := httptest.NewRequest(http.MethodGet, "/api/intents/"+in.ID+"/readiness", nil)
	req = req.WithContext(WithIdentity(req.Context(), id))
	rec := httptest.NewRecorder()
	s.AgentHandler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("session readiness = %d %s", rec.Code, rec.Body.String())
	}
	session := readinessRows(t, rec.Body.Bytes())
	check("session", session)
	if title, _ := session[withdrawn.ID]["title"].(string); title != "" {
		t.Fatalf("session withdrawn row exposed title %q", title)
	}
}
