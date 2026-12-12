package api

// A direction's two declarations — what it will change and what it needs to
// stay unchanged — are plan text: the registrant writes them, a peer reads them
// in its task book, and they freeze with the rest of the plan once a run exists.

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func createDeclared(t *testing.T, s *Server, body map[string]any) *model.Intent {
	t.Helper()
	rec := call(t, s, http.MethodPost, "/api/intents", body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create = %d %s", rec.Code, rec.Body.String())
	}
	var in model.Intent
	if err := json.Unmarshal(rec.Body.Bytes(), &in); err != nil {
		t.Fatal(err)
	}
	return &in
}

func TestCreateIntentCarriesBothDeclarations(t *testing.T) {
	s, _ := newBindingServer(t)
	in := createDeclared(t, s, map[string]any{
		"title": "改密后的登录面", "description": "d",
		"side_effects": "会改 /admin 的密码并让旧会话失效",
		"invariants":   "数据库只读账号和网络路径不变",
	})
	rec := call(t, s, http.MethodGet, "/api/intents/"+in.ID, nil)
	var out struct {
		Intent model.Intent `json:"intent"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Intent.SideEffects != "会改 /admin 的密码并让旧会话失效" {
		t.Fatalf("side_effects = %q", out.Intent.SideEffects)
	}
	if out.Intent.Invariants != "数据库只读账号和网络路径不变" {
		t.Fatalf("invariants = %q", out.Intent.Invariants)
	}
	// Either one alone is fine.
	only := createDeclared(t, s, map[string]any{"title": "只写一项", "side_effects": "只读请求"})
	got, _ := pStore(t, s).GetIntent(only.ID)
	if got.SideEffects != "只读请求" || got.Invariants != "" {
		t.Fatalf("single declaration = %+v", got)
	}
}

func TestCreateIntentBoundsEachDeclaration(t *testing.T) {
	s, _ := newBindingServer(t)
	over := strings.Repeat("字", 161)
	rec := call(t, s, http.MethodPost, "/api/intents", map[string]any{
		"title": "太长", "side_effects": over,
	})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "side_effects") ||
		!strings.Contains(rec.Body.String(), "160") {
		t.Fatalf("overlong side_effects = %d %s", rec.Code, rec.Body.String())
	}
	rec = call(t, s, http.MethodPost, "/api/intents", map[string]any{
		"title": "太长", "invariants": over,
	})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invariants") {
		t.Fatalf("overlong invariants = %d %s", rec.Code, rec.Body.String())
	}
	createDeclared(t, s, map[string]any{"title": "正好 160", "side_effects": strings.Repeat("字", 160)})
}

func TestEditIntentCarriesBothDeclarations(t *testing.T) {
	s, _ := newBindingServer(t)
	in := createDeclared(t, s, map[string]any{"title": "待改的意图"})
	rec := call(t, s, http.MethodPatch, "/api/intents/"+in.ID, map[string]any{
		"version": in.EditVersion, "side_effects": "会重启服务", "invariants": "配置目录不变",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("edit = %d %s", rec.Code, rec.Body.String())
	}
	var edited model.Intent
	if err := json.Unmarshal(rec.Body.Bytes(), &edited); err != nil {
		t.Fatal(err)
	}
	if edited.SideEffects != "会重启服务" || edited.Invariants != "配置目录不变" {
		t.Fatalf("edited = %+v", edited)
	}
	if edited.EditVersion != in.EditVersion+1 {
		t.Fatalf("edit_version = %d, want %d", edited.EditVersion, in.EditVersion+1)
	}

	// A stale version is refused the existing way, not applied.
	rec = call(t, s, http.MethodPatch, "/api/intents/"+in.ID, map[string]any{
		"version": in.EditVersion, "side_effects": "又来一次",
	})
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "intent_edit_conflict") {
		t.Fatalf("stale edit = %d %s", rec.Code, rec.Body.String())
	}

	// Overlong is a 400 naming the field.
	rec = call(t, s, http.MethodPatch, "/api/intents/"+in.ID, map[string]any{
		"version": edited.EditVersion, "invariants": strings.Repeat("字", 161),
	})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "invariants") {
		t.Fatalf("overlong edit = %d %s", rec.Code, rec.Body.String())
	}

	// Both 400s name the new fields.
	rec = call(t, s, http.MethodPatch, "/api/intents/"+in.ID, map[string]any{"title": "x"})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "side_effects") ||
		!strings.Contains(rec.Body.String(), "invariants") {
		t.Fatalf("missing version = %d %s", rec.Code, rec.Body.String())
	}
	rec = call(t, s, http.MethodPatch, "/api/intents/"+in.ID, map[string]any{"version": edited.EditVersion})
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "side_effects") ||
		!strings.Contains(rec.Body.String(), "invariants") {
		t.Fatalf("no fields = %d %s", rec.Code, rec.Body.String())
	}
}

func TestDeclarationsFreezeAfterARun(t *testing.T) {
	s, p := newBindingServer(t)
	in := createDeclared(t, s, map[string]any{"title": "跑过之后"})
	run, err := p.Store.AddRun(model.Run{IntentID: in.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.UpdateIntent(in.ID, func(i *model.Intent) { i.RunID = run.ID; i.Attempts = 1 }); err != nil {
		t.Fatal(err)
	}
	rec := call(t, s, http.MethodPatch, "/api/intents/"+in.ID, map[string]any{
		"version": in.EditVersion, "side_effects": "改不了",
	})
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "intent_not_editable") {
		t.Fatalf("edit after run = %d %s", rec.Code, rec.Body.String())
	}
}

// pStore reaches the store behind a test server. The project fixture keeps it in
// Server.Store, which is the same handle.
func pStore(t *testing.T, s *Server) *store.Store {
	t.Helper()
	if s.Store == nil {
		t.Fatal("server has no store")
	}
	return s.Store
}

// The task book lists each running direction with both declarations; an empty
// one reads 未声明, and the section keeps its old shapes for zero and overflow.
func TestPromptListsPeerDeclarations(t *testing.T) {
	db := store.DB{
		Intents: []model.Intent{
			{ID: "in_a", Title: "本轮"},
			{ID: "in_b", Title: "乙", Status: model.StatusRunning, SideEffects: "会改 /admin 的密码", Invariants: "数据库只读账号不变"},
			{ID: "in_c", Title: "丙", Status: model.StatusRunning},
			{ID: "in_done", Title: "已结束", Status: model.StatusDone},
		},
	}
	prompt := BuildPrompt(db, db.Intents[0], "", "", "", 0, false)
	want := `在跑的其他意图（相关联的先分工，避免重复；「会改」「依赖不变」是对方登记时写的，未声明不等于不改）：
- in_b 乙
  会改：会改 /admin 的密码
  依赖不变：数据库只读账号不变
- in_c 丙
  会改：未声明
  依赖不变：未声明
`
	if !strings.Contains(prompt, want) {
		t.Fatalf("task book does not list the declarations:\n%s", prompt)
	}
	if strings.Contains(prompt, "已结束") {
		t.Fatal("a settled direction was listed as running")
	}

	none := store.DB{Intents: []model.Intent{{ID: "in_a", Title: "本轮"}}}
	if got := BuildPrompt(none, none.Intents[0], "", "", "", 0, false); !strings.Contains(got, "在跑的其他意图") ||
		!strings.Contains(got, "（无）") {
		t.Fatalf("empty section = %s", got)
	}

	// More running directions than the list bound: the tail sentence stays.
	many := store.DB{Intents: []model.Intent{{ID: "in_a", Title: "本轮"}}}
	for i := 0; i < maxBriefItems+1; i++ {
		many.Intents = append(many.Intents, model.Intent{
			ID: "in_" + string(rune('b'+i)), Title: "同伴", Status: model.StatusRunning,
		})
	}
	if got := BuildPrompt(many, many.Intents[0], "", "", "", 0, false); !strings.Contains(got, "其余在跑意图见") {
		t.Fatalf("overflow tail missing:\n%s", got)
	}
}

// A declaration is free text; a newline inside it must not break the
// three-line block in the task book.
func TestPromptFoldsPeerDeclarationsToOneLine(t *testing.T) {
	db := store.DB{Intents: []model.Intent{
		{ID: "in_a", Title: "本轮"},
		{ID: "in_b", Title: "乙", Status: model.StatusRunning,
			SideEffects: "会改 A\n也会改 B", Invariants: "前提一\n前提二"},
	}}
	prompt := BuildPrompt(db, db.Intents[0], "", "", "", 0, false)
	want := "- in_b 乙\n  会改：会改 A 也会改 B\n  依赖不变：前提一 前提二\n"
	if !strings.Contains(prompt, want) {
		t.Fatalf("declarations were not folded to one line each:\n%s", prompt)
	}
}
