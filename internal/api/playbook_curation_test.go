package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func curationServer(t *testing.T) (*Server, *store.Store, *http.ServeMux) {
	t.Helper()
	st, err := store.Open(t.TempDir() + "/ledger.sqlite")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	s := New(st, nil, t.TempDir(), t.TempDir())
	mux := http.NewServeMux()
	s.Register(mux)
	return s, st, mux
}

func curationPlaybook(t *testing.T, st *store.Store, title string) model.Playbook {
	t.Helper()
	src := proofFixture(t, st, model.Fact{Kind: "host", Title: title + "的来源", EvidenceIDs: []string{proofEvidence(t, st)}})
	p, _, err := st.UpsertPlaybook(model.Playbook{
		FromFactIDs: []string{src.ID},
		Title:       title, When: "当条件", Doc: "原来的正文", Tags: []string{"product:x"},
		Origin: model.PlaybookFromExecutor,
	})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func projectCall(mux *http.ServeMux, commander bool, method, path string, body []byte) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	if commander {
		req = req.WithContext(WithAgentSurface(req.Context()))
		req.Header.Set("X-Saker-Actor", collab.CommanderID)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func curationJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestPlaybookTextEditIsOpenToEveryWriter(t *testing.T) {
	s, st, mux := curationServer(t)
	for _, tc := range []struct {
		name string
		by   string
		call func(p model.Playbook) *httptest.ResponseRecorder
	}{
		{"operator", collab.OperatorID, func(p model.Playbook) *httptest.ResponseRecorder {
			return projectCall(mux, false, http.MethodPatch, "/api/playbooks/"+p.ID, curationJSON(t, map[string]any{
				"updated_at": p.UpdatedAt, "when": "操作员改的条件", "title": "不改标题",
			}))
		}},
		{"commander", collab.CommanderID, func(p model.Playbook) *httptest.ResponseRecorder {
			return projectCall(mux, true, http.MethodPatch, "/api/playbooks/"+p.ID, curationJSON(t, map[string]any{
				"updated_at": p.UpdatedAt, "doc": "指挥官改的正文",
			}))
		}},
		{"executor", "pt_in_1", func(p model.Playbook) *httptest.ResponseRecorder {
			return participantCall(t, s, collab.Identity{ParticipantID: "pt_in_1", IntentID: "in_1", RunID: "r_1"},
				http.MethodPatch, "/api/playbooks/"+p.ID, map[string]any{
					"updated_at": p.UpdatedAt, "tags": []string{}, "outcome": "dead_end",
				})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := curationPlaybook(t, st, "改写-"+tc.name)
			rec := tc.call(p)
			if rec.Code != http.StatusOK {
				t.Fatalf("patch: %d %s", rec.Code, rec.Body.String())
			}
			var got model.Playbook
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if got.Title != p.Title {
				t.Fatalf("title was rewritten to %q", got.Title)
			}
			if len(got.Curations) != 1 || got.Curations[0].Action != model.PlaybookCurateEdit || got.Curations[0].By != tc.by {
				t.Fatalf("curation = %+v, want one edit by %s", got.Curations, tc.by)
			}
		})
	}
}

func TestExecutorCuratesPlaybooksOnTheParticipantFace(t *testing.T) {
	s, st, _ := curationServer(t)
	id := collab.Identity{ParticipantID: "pt_in_1", IntentID: "in_1", RunID: "r_1", ProjectID: "p1"}
	edit := curationPlaybook(t, st, "执行者改写")
	rec := participantCall(t, s, id, http.MethodPatch, "/api/playbooks/"+edit.ID, map[string]any{
		"updated_at": edit.UpdatedAt, "doc": "执行者改的正文",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("executor patch: %d %s", rec.Code, rec.Body.String())
	}
	var got model.Playbook
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Doc != "执行者改的正文" || got.Status != model.PlaybookCandidate || got.ContentVersion != 1 {
		t.Fatalf("executor substantive edit = %+v", got)
	}
	if len(got.Confirmations) != 1 || got.Confirmations[0].ContentVersion != 0 {
		t.Fatalf("old receipt not preserved: %+v", got.Confirmations)
	}
	if len(got.Curations) != 1 || got.Curations[0].By != "pt_in_1" {
		t.Fatalf("curation = %+v", got.Curations)
	}

	archived := curationPlaybook(t, st, "执行者归档")
	if rec := participantCall(t, s, id, http.MethodPost, "/api/playbooks/"+archived.ID+"/archive", map[string]any{
		"archived": true, "updated_at": archived.UpdatedAt,
	}); rec.Code != http.StatusOK {
		t.Fatalf("executor archive: %d %s", rec.Code, rec.Body.String())
	}
	retired := curationPlaybook(t, st, "执行者退役")
	if rec := participantCall(t, s, id, http.MethodPost, "/api/playbooks/"+retired.ID+"/retire", map[string]any{
		"updated_at": retired.UpdatedAt, "reason": "入口已修，别再试",
	}); rec.Code != http.StatusOK {
		t.Fatalf("executor retire: %d %s", rec.Code, rec.Body.String())
	}
	saved, _ := st.PlaybookByID(retired.ID)
	last := saved.Curations[len(saved.Curations)-1]
	if saved.Status != model.PlaybookRetired || last.Action != model.PlaybookCurateRetire || last.Reason != "入口已修，别再试" {
		t.Fatalf("retired row = %+v", saved)
	}
}

func TestExecutorReconfirmsWithEvidenceOnTheParticipantFace(t *testing.T) {
	s, st, _ := curationServer(t)
	id := collab.Identity{ParticipantID: "pt_in_1", IntentID: "in_1", RunID: "r_1", ProjectID: "p1"}
	src := proofFixture(t, st, model.Fact{Kind: "vuln", Title: "已核验来源", EvidenceIDs: []string{proofEvidence(t, st)}})
	p, _, err := st.UpsertPlaybook(model.Playbook{
		Title: "执行者重新确认", When: "当条件 A", Doc: "旧正文",
		Origin: model.PlaybookFromExecutor, FromFactIDs: []string{src.ID}, SourceRunID: "run_1",
	})
	if err != nil {
		t.Fatal(err)
	}
	rec := participantCall(t, s, id, http.MethodPatch, "/api/playbooks/"+p.ID, map[string]any{
		"updated_at": p.UpdatedAt, "doc": "新正文", "from_fact_ids": []string{src.ID},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("re-confirm: %d %s", rec.Code, rec.Body.String())
	}
	var got model.Playbook
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Status != model.PlaybookConfirmed || got.ContentVersion != 1 || len(got.Confirmations) != 2 {
		t.Fatalf("re-confirmed row = %+v", got)
	}
	if got.Confirmations[1].ContentVersion != 1 || got.Confirmations[1].ContentHash != got.ContentDigest() ||
		got.Confirmations[1].FromFactClaims[src.ID] != src.ClaimVersion {
		t.Fatalf("new receipt binding = %+v", got.Confirmations[1])
	}

	note := proofFixture(t, st, model.Fact{Kind: "note", Title: "线索来源", EvidenceIDs: []string{proofEvidence(t, st)}})
	before, _ := st.PlaybookByID(got.ID)
	rec = participantCall(t, s, id, http.MethodPatch, "/api/playbooks/"+got.ID, map[string]any{
		"updated_at": got.UpdatedAt, "from_fact_ids": []string{note.ID},
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("note citation = %d %s", rec.Code, rec.Body.String())
	}
	after, _ := st.PlaybookByID(got.ID)
	if len(after.Curations) != len(before.Curations) || after.ContentVersion != before.ContentVersion || len(after.Confirmations) != len(before.Confirmations) {
		t.Fatalf("a refused citation wrote something: %+v -> %+v", before, after)
	}
}

func TestPlaybookPatchCannotRewriteConfirmationReceipts(t *testing.T) {
	_, st, mux := curationServer(t)
	src := proofFixture(t, st, model.Fact{Kind: "vuln", Title: "已核验来源", EvidenceIDs: []string{proofEvidence(t, st)}})
	p, _, err := st.UpsertPlaybook(model.Playbook{
		Title: "回执不可改", When: "当条件 A", Origin: model.PlaybookFromExecutor,
		FromFactIDs: []string{src.ID}, SourceRunID: "run_1",
	})
	if err != nil {
		t.Fatal(err)
	}
	forged := []map[string]any{{
		"content_version": 99,
		"content_hash":    "forged",
		"from_fact_ids":   []string{src.ID},
		"at":              time.Now().UTC().Format(time.RFC3339Nano),
	}}
	if rec := projectCall(mux, false, http.MethodPatch, "/api/playbooks/"+p.ID, curationJSON(t, map[string]any{
		"updated_at": p.UpdatedAt, "status": model.PlaybookConfirmed, "confirmations": forged,
	})); rec.Code != http.StatusBadRequest {
		t.Fatalf("receipt-only patch = %d %s", rec.Code, rec.Body.String())
	}
	if rec := projectCall(mux, false, http.MethodPatch, "/api/playbooks/"+p.ID, curationJSON(t, map[string]any{
		"updated_at": p.UpdatedAt, "tags": []string{"product:forged"}, "status": model.PlaybookRetired, "confirmations": forged,
	})); rec.Code != http.StatusOK {
		t.Fatalf("tag edit with forged receipts = %d %s", rec.Code, rec.Body.String())
	}
	stored, _ := st.PlaybookByID(p.ID)
	if stored.Status != model.PlaybookConfirmed || len(stored.Confirmations) != 1 ||
		stored.Confirmations[0].ContentVersion != 0 || stored.Confirmations[0].ContentHash != stored.ContentDigest() {
		t.Fatalf("forged receipt fields reached the row: %+v", stored)
	}
	if !reflect.DeepEqual(stored.Tags, []string{"product:forged"}) {
		t.Fatalf("legitimate tag change did not land: %+v", stored.Tags)
	}
}

func TestPlaybookPermissionMatrixPerFace(t *testing.T) {
	s, st, mux := curationServer(t)
	id := collab.Identity{ParticipantID: "pt_in_1", IntentID: "in_1", RunID: "r_1", ProjectID: "p1"}
	p := curationPlaybook(t, st, "权限面")
	deleted := participantCall(t, s, id, http.MethodDelete, "/api/playbooks/"+p.ID, map[string]any{"updated_at": p.UpdatedAt})
	if deleted.Code == http.StatusOK || deleted.Code == http.StatusNoContent {
		t.Fatalf("participant DELETE succeeded: %d %s", deleted.Code, deleted.Body.String())
	}
	if rec := participantCall(t, s, id, http.MethodPost, "/api/playbooks/"+p.ID+"/kb-candidate", map[string]any{"source_updated_at": p.UpdatedAt}); rec.Code != http.StatusNotFound {
		t.Fatalf("participant kb-candidate = %d %s, want 404 (route absent on the participant face)", rec.Code, rec.Body.String())
	}
	if _, ok := st.PlaybookByID(p.ID); !ok {
		t.Fatal("a refused participant route removed the entry")
	}
	if rec := projectCall(mux, false, http.MethodPost, "/api/playbooks/"+p.ID+"/kb-candidate", curationJSON(t, map[string]any{"source_updated_at": p.UpdatedAt})); rec.Code == http.StatusNotFound {
		t.Fatalf("operator kb-candidate route is missing: %d %s", rec.Code, rec.Body.String())
	}
	before := len(st.Playbooks())
	if rec := projectCall(mux, false, http.MethodDelete, "/api/playbooks/"+p.ID, curationJSON(t, map[string]any{"updated_at": p.UpdatedAt})); rec.Code != http.StatusOK {
		t.Fatalf("operator delete = %d %s", rec.Code, rec.Body.String())
	}
	if _, ok := st.PlaybookByID(p.ID); ok {
		t.Fatal("DELETE did not physically remove the entry")
	}
	if len(st.Playbooks()) != before-1 {
		t.Fatalf("row count %d -> %d", before, len(st.Playbooks()))
	}
}

func TestCommanderArchivesAndRestoresWithoutTouchingReceipts(t *testing.T) {
	_, st, mux := curationServer(t)
	src := proofFixture(t, st, model.Fact{Kind: "vuln", Title: "已核验来源", EvidenceIDs: []string{proofEvidence(t, st)}})
	p, _, err := st.UpsertPlaybook(model.Playbook{
		Title: "归档保全", When: "当条件 A", Origin: model.PlaybookFromExecutor,
		FromFactIDs: []string{src.ID}, SourceRunID: "run_1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if rec := projectCall(mux, true, http.MethodPost, "/api/playbooks/"+p.ID+"/archive", curationJSON(t, map[string]any{
		"archived": true, "updated_at": p.UpdatedAt,
	})); rec.Code != http.StatusOK {
		t.Fatalf("commander archive = %d %s", rec.Code, rec.Body.String())
	}
	saved, _ := st.PlaybookByID(p.ID)
	if rec := projectCall(mux, true, http.MethodPost, "/api/playbooks/"+p.ID+"/archive", curationJSON(t, map[string]any{
		"archived": false, "updated_at": saved.UpdatedAt,
	})); rec.Code != http.StatusOK {
		t.Fatalf("commander restore = %d %s", rec.Code, rec.Body.String())
	}
	restored, _ := st.PlaybookByID(p.ID)
	if restored.Archived || restored.ContentVersion != p.ContentVersion ||
		!reflect.DeepEqual(restored.Confirmations, p.Confirmations) ||
		!reflect.DeepEqual(restored.FromFactIDs, p.FromFactIDs) {
		t.Fatalf("archive/restore rewrote the row: %+v", restored)
	}
	if !restored.Confirmed(model.FactIndex(st.Snapshot().Facts)) {
		t.Fatal("a restored row lost its confirmed label")
	}
}

func TestPlaybookRetireRequiresVersionAndReasonForConsoleAndSessions(t *testing.T) {
	s, st, mux := curationServer(t)
	id := collab.Identity{ParticipantID: "pt_in_1", IntentID: "in_1", RunID: "r_1"}
	p := curationPlaybook(t, st, "会话退役")

	if rec := participantCall(t, s, id, http.MethodPost, "/api/playbooks/"+p.ID+"/retire", map[string]any{"reason": "理由"}); rec.Code != http.StatusBadRequest {
		t.Fatalf("missing updated_at = %d %s", rec.Code, rec.Body.String())
	}
	if rec := participantCall(t, s, id, http.MethodPost, "/api/playbooks/"+p.ID+"/retire", map[string]any{"updated_at": p.UpdatedAt}); rec.Code != http.StatusBadRequest {
		t.Fatalf("missing reason = %d %s", rec.Code, rec.Body.String())
	}
	if rec := participantCall(t, s, id, http.MethodPost, "/api/playbooks/"+p.ID+"/retire", map[string]any{"updated_at": p.UpdatedAt, "reason": " "}); rec.Code != http.StatusBadRequest {
		t.Fatalf("blank reason = %d %s", rec.Code, rec.Body.String())
	}
	if rec := projectCall(mux, true, http.MethodPost, "/api/playbooks/"+p.ID+"/retire", curationJSON(t, map[string]any{"updated_at": p.UpdatedAt})); rec.Code != http.StatusBadRequest {
		t.Fatalf("commander without reason = %d %s", rec.Code, rec.Body.String())
	}
	if rec := participantCall(t, s, id, http.MethodPost, "/api/playbooks/"+p.ID+"/retire", map[string]any{"updated_at": p.UpdatedAt, "reason": "理由"}); rec.Code != http.StatusOK {
		t.Fatalf("session retire = %d %s", rec.Code, rec.Body.String())
	}

	console := curationPlaybook(t, st, "控制台退役")
	path := "/api/playbooks/" + console.ID + "/retire"
	for _, body := range [][]byte{nil, curationJSON(t, map[string]any{"updated_at": console.UpdatedAt, "reason": " "}), curationJSON(t, map[string]any{"updated_at": "0001-01-01T00:00:00Z", "reason": "已过期"})} {
		if rec := projectCall(mux, false, http.MethodPost, path, body); rec.Code != http.StatusBadRequest {
			t.Fatalf("unchecked console retire = %d %s", rec.Code, rec.Body.String())
		}
	}
	if rec := projectCall(mux, false, http.MethodPost, path, curationJSON(t, map[string]any{"updated_at": console.UpdatedAt, "reason": " 已过期 "})); rec.Code != http.StatusOK {
		t.Fatalf("console retire = %d %s", rec.Code, rec.Body.String())
	}
	saved, _ := st.PlaybookByID(console.ID)
	if saved.Status != model.PlaybookRetired || len(saved.Curations) != 1 ||
		saved.Curations[0].By != collab.OperatorID || saved.Curations[0].Reason != "已过期" {
		t.Fatalf("console retire curation = %+v", saved.Curations)
	}
}

func TestPlaybookCurationVersionConflicts(t *testing.T) {
	s, st, mux := curationServer(t)
	id := collab.Identity{ParticipantID: "pt_in_1", IntentID: "in_1", RunID: "r_1"}
	stale := func() time.Time { return time.Now().Add(-time.Hour) }
	for _, tc := range []struct {
		name string
		call func(p model.Playbook) *httptest.ResponseRecorder
	}{
		{"edit", func(p model.Playbook) *httptest.ResponseRecorder {
			return projectCall(mux, false, http.MethodPatch, "/api/playbooks/"+p.ID, curationJSON(t, map[string]any{"updated_at": stale(), "doc": "x"}))
		}},
		{"archive", func(p model.Playbook) *httptest.ResponseRecorder {
			return participantCall(t, s, id, http.MethodPost, "/api/playbooks/"+p.ID+"/archive", map[string]any{"archived": true, "updated_at": stale()})
		}},
		{"retire", func(p model.Playbook) *httptest.ResponseRecorder {
			return projectCall(mux, true, http.MethodPost, "/api/playbooks/"+p.ID+"/retire", curationJSON(t, map[string]any{"updated_at": stale(), "reason": "旧版本"}))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := curationPlaybook(t, st, "冲突-"+tc.name)
			rec := tc.call(p)
			if rec.Code != http.StatusConflict {
				t.Fatalf("stale %s = %d %s", tc.name, rec.Code, rec.Body.String())
			}
			var body map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body["code"] != "playbook_changed" {
				t.Fatalf("conflict body = %s", rec.Body.String())
			}
			if saved, _ := st.PlaybookByID(p.ID); !saved.UpdatedAt.Equal(p.UpdatedAt) || len(saved.Curations) != 0 {
				t.Fatalf("refused %s changed the row: %+v", tc.name, saved)
			}
			missing := p
			missing.ID = "pb_missing"
			if rec := tc.call(missing); rec.Code != http.StatusNotFound {
				t.Fatalf("unknown %s = %d %s", tc.name, rec.Code, rec.Body.String())
			}
		})
	}
}

func TestPlaybookCurationsAppearInReadsAndHistory(t *testing.T) {
	_, st, mux := curationServer(t)
	p := curationPlaybook(t, st, "整理记录可见")
	if rec := projectCall(mux, false, http.MethodPatch, "/api/playbooks/"+p.ID, curationJSON(t, map[string]any{"updated_at": p.UpdatedAt, "doc": "改过"})); rec.Code != http.StatusOK {
		t.Fatalf("edit: %d %s", rec.Code, rec.Body.String())
	}
	rec := projectCall(mux, false, http.MethodGet, "/api/playbooks/"+p.ID, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"curations"`) || !strings.Contains(rec.Body.String(), `"action":"edit"`) {
		t.Fatalf("entry read = %d %s", rec.Code, rec.Body.String())
	}
	rec = projectCall(mux, false, http.MethodGet, "/api/playbooks/"+p.ID+"/history", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "curations") || !strings.Contains(rec.Body.String(), "edit") {
		t.Fatalf("history = %d %s", rec.Code, rec.Body.String())
	}
}
