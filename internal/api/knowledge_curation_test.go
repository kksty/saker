package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/kb"
	"github.com/kksty/saker/internal/model"
)

func TestHumanPlaybookNominationDoesNotPublishAndDeletionDoesNotCascade(t *testing.T) {
	s, _ := newBindingServer(t)
	root := t.TempDir()
	if _, err := kb.Ensure(root); err != nil {
		t.Fatal(err)
	}
	var err error
	s.KB, err = kb.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	p, _, err := s.Store.UpsertPlaybook(model.Playbook{Title: "项目现场知识", When: "现场条件", Doc: "项目具体方法", Origin: model.PlaybookFromExecutor})
	if err != nil {
		t.Fatal(err)
	}
	path := "/api/playbooks/" + p.ID
	if r := call(t, s, http.MethodGet, path, nil); r.Code != 200 {
		t.Fatal(r.Body.String())
	}
	payload := map[string]any{"entry": kb.Entry{ID: "world-from-human", Title: "通用打法", Description: "触发情境", Detail: "人工提取的通用打法正文", Source: "核对后的规范"}, "reason": "通用、可迁移", "source_updated_at": p.UpdatedAt}
	payload["source_updated_at"] = time.Time{}
	if r := call(t, s, http.MethodPost, path+"/kb-candidate", payload); r.Code != 409 {
		t.Fatal("outdated source version accepted")
	}
	payload["source_updated_at"] = p.UpdatedAt
	r := call(t, s, http.MethodPost, path+"/kb-candidate", payload)
	if r.Code != 201 {
		t.Fatal(r.Body.String())
	}
	var c kb.Candidate
	if err := json.Unmarshal(r.Body.Bytes(), &c); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(c.Origin, p.ID) || !strings.HasPrefix(c.Origin, "operator ") {
		t.Fatal("source identity missing")
	}
	if len(s.KB.Search("人工提取", nil, 5)) != 0 {
		t.Fatal("human nomination automatically published")
	}
	if _, err := s.KB.Publish(c.ID, c.Version); err != nil {
		t.Fatal(err)
	}
	if r := call(t, s, http.MethodDelete, path, map[string]any{"updated_at": time.Time{}}); r.Code != 409 {
		t.Fatal("stale source deletion accepted")
	}
	revision := s.Store.Revision()
	if r := call(t, s, http.MethodDelete, path, map[string]any{"updated_at": p.UpdatedAt}); r.Code != 200 {
		t.Fatal(r.Body.String())
	}
	if s.Store.Revision() != revision {
		t.Fatal("curation changed the commander's wake revision")
	}
	if _, ok := s.Store.PlaybookByID(p.ID); ok {
		t.Fatal("playbook remains")
	}
	if len(s.KB.Search("人工提取", nil, 5)) != 1 {
		t.Fatal("source deletion removed world knowledge")
	}
	if r := call(t, s, http.MethodPost, path+"/kb-candidate", payload); r.Code != 404 {
		t.Fatal("deleted source nominated")
	}
}

func TestPlaybookDetailDerivesTheConfirmedLabel(t *testing.T) {
	s, _ := newBindingServer(t)
	unverified, err := s.Store.AddFact(model.Fact{Kind: "vuln", Title: "未核验来源"})
	if err != nil {
		t.Fatal(err)
	}
	verified := proofFixture(t, s.Store, model.Fact{Kind: "vuln", Title: "已核验来源", EvidenceIDs: []string{proofEvidence(t, s.Store)}})
	bad, _, err := s.Store.UpsertPlaybook(model.Playbook{
		Title: "来源未核验的打法", When: "w", Origin: model.PlaybookFromExecutor,
		Status: model.PlaybookConfirmed, FromFactIDs: []string{unverified.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	good, _, err := s.Store.UpsertPlaybook(model.Playbook{
		Title: "已核验的打法", When: "w", Origin: model.PlaybookFromExecutor,
		Status: model.PlaybookConfirmed, FromFactIDs: []string{verified.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	get := func(id string) model.Playbook {
		t.Helper()
		r := call(t, s, http.MethodGet, "/api/playbooks/"+id, nil)
		if r.Code != http.StatusOK {
			t.Fatalf("get %s: %d %s", id, r.Code, r.Body.String())
		}
		var p model.Playbook
		if err := json.Unmarshal(r.Body.Bytes(), &p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	if got := get(bad.ID); got.Status != model.PlaybookCandidate {
		t.Fatalf("detail of an unverified source = %q, want candidate", got.Status)
	}
	if got := get(good.ID); got.Status != model.PlaybookConfirmed {
		t.Fatalf("detail of a verified source = %q, want confirmed", got.Status)
	}
	if stored, ok := s.Store.PlaybookByID(bad.ID); !ok || stored.Status != model.PlaybookCandidate || len(stored.Confirmations) != 0 {
		t.Fatalf("unqualified source must stay unconfirmed: %+v", stored)
	}
}

func TestPlaybookReadsExposeContentAndSourceChanges(t *testing.T) {
	s, _ := newBindingServer(t)
	src := proofFixture(t, s.Store, model.Fact{Kind: "vuln", Title: "已核验来源", EvidenceIDs: []string{proofEvidence(t, s.Store)}})
	rewritten, _, err := s.Store.UpsertPlaybook(model.Playbook{
		Title: "内容已改写", When: "当条件 A", Origin: model.PlaybookFromExecutor,
		FromFactIDs: []string{src.ID}, SourceRunID: "run_1",
	})
	if err != nil {
		t.Fatal(err)
	}
	corrected, _, err := s.Store.UpsertPlaybook(model.Playbook{
		Title: "来源已更正", When: "当条件 A", Origin: model.PlaybookFromExecutor,
		FromFactIDs: []string{src.ID}, SourceRunID: "run_2",
	})
	if err != nil {
		t.Fatal(err)
	}
	if r := call(t, s, http.MethodPatch, "/api/playbooks/"+rewritten.ID, map[string]any{
		"updated_at": rewritten.UpdatedAt, "when": "当条件 B（实质改写）",
	}); r.Code != http.StatusOK {
		t.Fatalf("rewrite: %d %s", r.Code, r.Body.String())
	}
	if _, err := s.Store.UpdateFact(src.ID, func(f *model.Fact) { f.Summary = "更正后的断言" }); err != nil {
		t.Fatal(err)
	}
	get := func(id string) model.Playbook {
		t.Helper()
		r := call(t, s, http.MethodGet, "/api/playbooks/"+id, nil)
		if r.Code != http.StatusOK {
			t.Fatalf("get %s: %d %s", id, r.Code, r.Body.String())
		}
		var p model.Playbook
		if err := json.Unmarshal(r.Body.Bytes(), &p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	content := get(rewritten.ID)
	if content.Status != model.PlaybookCandidate || !content.ContentChanged || content.ContentChange == "" {
		t.Fatalf("rewritten entry read = %+v", content)
	}
	if len(content.Confirmations) != 1 || content.Confirmations[0].ContentVersion != 0 {
		t.Fatalf("the old receipt did not survive the rewrite: %+v", content.Confirmations)
	}
	source := get(corrected.ID)
	if !source.SourceChanged || source.SourceChange == "" || source.Status != model.PlaybookCandidate {
		t.Fatalf("source-corrected entry read = %+v", source)
	}
	if stored, ok := s.Store.PlaybookByID(corrected.ID); !ok || stored.Status != model.PlaybookConfirmed {
		t.Fatalf("the detail read rewrote the stored declaration: %+v", stored)
	}
	r := call(t, s, http.MethodGet, "/api/playbooks", nil)
	if r.Code != http.StatusOK {
		t.Fatalf("list: %d %s", r.Code, r.Body.String())
	}
	var page struct {
		Playbooks []model.Playbook `json:"playbooks"`
		Counts    map[string]int   `json:"counts"`
	}
	if err := json.Unmarshal(r.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	if page.Counts[model.PlaybookCandidate] != 2 || page.Counts[model.PlaybookConfirmed] != 0 {
		t.Fatalf("list counts = %v, want both rows candidate", page.Counts)
	}
	for _, row := range page.Playbooks {
		switch row.ID {
		case rewritten.ID:
			if !row.ContentChanged || row.SourceChanged {
				t.Fatalf("list lost content_changed or invented source_changed: %+v", row)
			}
		case corrected.ID:
			if !row.SourceChanged || row.ContentChanged {
				t.Fatalf("list lost source_changed or invented content_changed: %+v", row)
			}
		}
	}
}
