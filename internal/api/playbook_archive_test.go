package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/retrieval"
	"github.com/kksty/saker/internal/store"
)

func TestArchivedExperienceHasStablePagesHistoryAndExplicitRestore(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "ledger.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	first, _, _ := st.UpsertPlaybook(model.Playbook{Title: "first", Origin: model.PlaybookFromExecutor})
	_, _, _ = st.UpsertPlaybook(model.Playbook{Title: "second", Origin: model.PlaybookFromExecutor})
	s := New(st, nil, dir, dir)
	mux := http.NewServeMux()
	s.Register(mux)
	call := func(method, path, body string) *httptest.ResponseRecorder {
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, httptest.NewRequest(method, path, strings.NewReader(body)))
		return rr
	}
	rr := call("GET", "/api/playbooks?limit=1", "")
	var page retrieval.PlaybookPage
	if err = json.Unmarshal(rr.Body.Bytes(), &page); err != nil || page.Total != 2 || !page.HasMore {
		t.Fatal(rr.Body.String())
	}
	body, _ := json.Marshal(map[string]any{"archived": true, "updated_at": first.UpdatedAt})
	rr = call("POST", "/api/playbooks/"+first.ID+"/archive", string(body))
	if rr.Code != 200 {
		t.Fatal(rr.Body.String())
	}
	saved, _ := st.PlaybookByID(first.ID)
	omitted, _ := json.Marshal(map[string]any{"updated_at": saved.UpdatedAt})
	if rr = call("POST", "/api/playbooks/"+first.ID+"/archive", string(omitted)); rr.Code != 400 {
		t.Fatal("omitted archive state was treated as restore")
	}
	if rr = call("POST", "/api/playbooks/"+first.ID+"/archive", string(body)); rr.Code != 409 {
		t.Fatal("stale archive accepted")
	}
	rr = call("GET", "/api/playbooks?archived=only", "")
	if !strings.Contains(rr.Body.String(), first.ID) {
		t.Fatal("archive missing")
	}
	rr = call("GET", "/api/playbooks/"+first.ID+"/history", "")
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), "archived") {
		t.Fatal("history missing")
	}
	rr = call("GET", "/api/playbooks?limit=1&cursor="+page.NextCursor, "")
	if rr.Code != 200 || !strings.Contains(rr.Body.String(), first.ID) || strings.Contains(rr.Body.String(), `"archived":true`) {
		t.Fatal("snapshot changed during curation")
	}
}

// Archival is curation of visibility, not of evidence: archive and restore keep
// the source relations, the confirmation receipts (with their content binding)
// and the curations, and the restored row is still confirmed for the content it
// was confirmed for. This is the wire shape the console reads.
func TestArchiveRestoreKeepsProvenanceReceiptsAndLabelOnTheWire(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "ledger.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ev, err := st.AddEvidence(model.Evidence{URI: "in_1/proof.txt", Name: "proof.txt"})
	if err != nil {
		t.Fatal(err)
	}
	src, err := st.AddFact(model.Fact{Kind: "vuln", Title: "已核验来源", EvidenceIDs: []string{ev.ID}})
	if err != nil {
		t.Fatal(err)
	}
	p, _, err := st.UpsertPlaybook(model.Playbook{
		Title: "归档保全", When: "当条件 A", Origin: model.PlaybookFromExecutor,
		FromFactIDs: []string{src.ID}, SourceRunID: "run_1",
	})
	if err != nil {
		t.Fatal(err)
	}
	s := New(st, nil, dir, dir)
	mux := http.NewServeMux()
	s.Register(mux)
	call := func(method, path, body string) *httptest.ResponseRecorder {
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, httptest.NewRequest(method, path, strings.NewReader(body)))
		return rr
	}
	archivedBody, _ := json.Marshal(map[string]any{"archived": true, "updated_at": p.UpdatedAt})
	rr := call("POST", "/api/playbooks/"+p.ID+"/archive", string(archivedBody))
	if rr.Code != 200 {
		t.Fatalf("archive: %d %s", rr.Code, rr.Body.String())
	}
	var archived model.Playbook
	if err := json.Unmarshal(rr.Body.Bytes(), &archived); err != nil {
		t.Fatal(err)
	}
	restoreBody, _ := json.Marshal(map[string]any{"archived": false, "updated_at": archived.UpdatedAt})
	rr = call("POST", "/api/playbooks/"+p.ID+"/archive", string(restoreBody))
	if rr.Code != 200 {
		t.Fatalf("restore: %d %s", rr.Code, rr.Body.String())
	}
	var restored model.Playbook
	if err := json.Unmarshal(rr.Body.Bytes(), &restored); err != nil {
		t.Fatal(err)
	}
	if restored.Archived || restored.ContentVersion != p.ContentVersion ||
		!sameReceiptWire(restored.Confirmations, p.Confirmations) ||
		!reflect.DeepEqual(restored.FromFactIDs, p.FromFactIDs) ||
		!reflect.DeepEqual(restored.FromFactClaims, p.FromFactClaims) {
		t.Fatalf("archive/restore rewrote the row: %+v", restored)
	}
	if restored.Status != model.PlaybookConfirmed || len(restored.Confirmations) != 1 ||
		restored.Confirmations[0].ContentHash != restored.ContentDigest() {
		t.Fatalf("restored row lost its bound confirmation: %+v", restored)
	}
	if len(restored.Curations) != 2 || restored.Curations[0].Action != model.PlaybookCurateArchive ||
		restored.Curations[1].Action != model.PlaybookCurateRestore {
		t.Fatalf("archive/restore curations = %+v", restored.Curations)
	}
}

// sameReceiptWire compares confirmation receipts across a JSON round trip: the
// timestamp keeps the same instant but not the same time.Location value, so the
// time is compared with Equal and the rest field by field.
func sameReceiptWire(got, want []model.PlaybookConfirmation) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range want {
		a, b := got[i], want[i]
		if !a.At.Equal(b.At) || a.Origin != b.Origin || a.SourceRunID != b.SourceRunID ||
			a.ContentVersion != b.ContentVersion || a.ContentHash != b.ContentHash ||
			!reflect.DeepEqual(a.FromFactIDs, b.FromFactIDs) || !reflect.DeepEqual(a.FromFactClaims, b.FromFactClaims) {
			return false
		}
	}
	return true
}
