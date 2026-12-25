package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/board"
	"github.com/kksty/saker/internal/decider"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

type documentsBody struct {
	Documents map[string]documentView `json:"documents"`
}

func getDocuments(t *testing.T, s *Server) documentsBody {
	t.Helper()
	rec := call(t, s, http.MethodGet, "/api/documents", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET documents = %d %s", rec.Code, rec.Body.String())
	}
	var out documentsBody
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestTaskDocumentSaveConflictsHistoryAndGoalSync(t *testing.T) {
	s, p := newBindingServer(t)
	s.SetProjectSettings("侦察并打通 example.com", "不要删除或修改真实数据。")

	docs := getDocuments(t, s)
	if docs.Documents[store.DocumentTask].Text != "侦察并打通 example.com" {
		t.Fatalf("task document = %+v", docs.Documents[store.DocumentTask])
	}
	if _, exists := docs.Documents[store.DocumentGoal]; exists {
		t.Fatal("the documents view still exposes a separate goal document")
	}
	if docs.Documents[store.DocumentConstraints].Revision != 0 {
		t.Fatalf("a never-saved constraints document must report revision 0: %+v", docs.Documents[store.DocumentConstraints])
	}

	rec := call(t, s, http.MethodPut, "/api/documents/task", map[string]any{
		"text": "对 example.com 外网门户取得可执行命令的立足点并留下原始证据", "revision": 0,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("save = %d %s", rec.Code, rec.Body.String())
	}
	var saved struct {
		Revision uint64 `json:"revision"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &saved); err != nil || saved.Revision != 1 {
		t.Fatalf("save receipt = %+v, %v", saved, err)
	}
	if got := getDocuments(t, s).Documents[store.DocumentTask]; got.Revision != 1 || !strings.Contains(got.Text, "立足点") {
		t.Fatalf("task after save = %+v", got)
	}
	if s.scopeText() != getDocuments(t, s).Documents[store.DocumentTask].Text {
		t.Fatalf("prompt did not follow the task document: %q", s.scopeText())
	}
	goal, _, ok := p.Store.CurrentGoal()
	if !ok || goal.Statement != getDocuments(t, s).Documents[store.DocumentTask].Text {
		t.Fatalf("task document and open goal diverged: goal=%+v ok=%v", goal, ok)
	}

	stale := call(t, s, http.MethodPut, "/api/documents/task", map[string]any{
		"text": "stale", "revision": 0,
	})
	if stale.Code != http.StatusConflict || !strings.Contains(stale.Body.String(), `"code":"document_conflict"`) {
		t.Fatalf("stale save = %d %s", stale.Code, stale.Body.String())
	}
	if !strings.Contains(stale.Body.String(), `"revision":1`) {
		t.Fatalf("conflict receipt lost the current revision: %s", stale.Body.String())
	}
	if got := getDocuments(t, s).Documents[store.DocumentTask]; got.Text == "stale" {
		t.Fatal("stale save overwrote the newer task text")
	}

	hist := call(t, s, http.MethodGet, "/api/documents/task/history", nil)
	if hist.Code != http.StatusOK {
		t.Fatalf("history = %d %s", hist.Code, hist.Body.String())
	}
	var h struct {
		Revisions []documentView `json:"revisions"`
	}
	if err := json.Unmarshal(hist.Body.Bytes(), &h); err != nil {
		t.Fatal(err)
	}
	if len(h.Revisions) != 1 || h.Revisions[0].Revision != 1 {
		t.Fatalf("history = %+v", h.Revisions)
	}
	if rec := call(t, s, http.MethodPut, "/api/documents/whatever", map[string]any{"text": "x", "revision": 0}); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown kind = %d", rec.Code)
	}
}

func TestCommanderAndExecutorReadTaskAndConstraints(t *testing.T) {
	s, p := newBindingServer(t)
	s.SetProjectSettings("对 example.com 拿到可执行命令的立足点", "不要删除或修改真实数据。")
	docs := s.CommanderDocs()
	for _, want := range []string{"## 任务文档\n对 example.com 拿到可执行命令的立足点", "## 内置约束\n不要删除或修改真实数据。"} {
		if strings.Count(docs, want) != 1 {
			t.Fatalf("commander documents missing or duplicating %q:\n%s", want, docs)
		}
	}
	if strings.Index(docs, "## 任务文档") > strings.Index(docs, "## 内置约束") {
		t.Fatalf("task document should come before constraints:\n%s", docs)
	}
	prompt := decider.CommanderRoundPrompt(board.BuildFromDB(p.Store.Snapshot(), 0), "", docs, decider.ContextStatus{}, decider.RoundContext{})
	if strings.Count(prompt, docs) != 1 {
		t.Fatalf("commander round does not render the documents verbatim:\n%s", prompt)
	}
	in, err := p.Store.CreateIntent(model.Intent{Title: "验证一条可利用路径"})
	if err != nil {
		t.Fatal(err)
	}
	worker := buildDispatchPrompt(p.Store.Snapshot(), in, docs, "", "", 0, false, false, "", "")
	if strings.Count(worker, "## 任务文档\n对 example.com 拿到可执行命令的立足点") != 1 ||
		strings.Count(worker, "## 内置约束\n不要删除或修改真实数据。") != 1 {
		t.Fatalf("executor prompt lost the shared task or constraints:\n%s", worker)
	}
}

func TestLegacyDocumentsAreNotEditable(t *testing.T) {
	s, p := newBindingServer(t)
	if _, err := p.Store.AddGoal(model.Goal{Statement: "旧目标"}); err != nil {
		t.Fatal(err)
	}
	rec := call(t, s, http.MethodPut, "/api/documents/goal", map[string]any{"text": "换目标", "revision": 1})
	if rec.Code != http.StatusNotFound {
		t.Fatalf("legacy goal document save = %d %s", rec.Code, rec.Body.String())
	}
	if got := getDocuments(t, s); func() bool { _, ok := got.Documents[store.DocumentGoal]; return ok }() {
		t.Fatalf("goal document reappeared in documents view: %+v", got)
	}
}

func TestDocumentExplicitFields(t *testing.T) {
	s, _ := newBindingServer(t)
	for _, body := range []map[string]any{
		{"revision": 0}, {"text": "x"}, {"text": nil, "revision": 0}, {"text": "x", "revision": nil},
	} {
		rec := call(t, s, http.MethodPut, "/api/documents/task", body)
		if rec.Code != http.StatusBadRequest || getDocuments(t, s).Documents[store.DocumentTask].Revision != 0 {
			t.Fatalf("%v: %d %s", body, rec.Code, rec.Body)
		}
	}
	if rec := call(t, s, http.MethodPut, "/api/documents/task", map[string]any{"text": "   ", "revision": 0}); rec.Code != http.StatusBadRequest {
		t.Fatalf("blank task = %d %s", rec.Code, rec.Body)
	}
}

func TestDocumentRejectsTrailingValue(t *testing.T) {
	s, _ := newBindingServer(t)
	mux := http.NewServeMux()
	s.Register(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/api/documents/task", strings.NewReader(`{"text":"x","revision":0}{}`)))
	if rec.Code != http.StatusBadRequest || getDocuments(t, s).Documents[store.DocumentTask].Revision != 0 {
		t.Fatal(rec.Code, rec.Body)
	}
}
