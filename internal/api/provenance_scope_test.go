package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/board"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func TestPlaybookTacticReferenceRuleLivesInTheCollaborateSkill(t *testing.T) {
	collaborate := readSkillAsset(t, "collaborate")
	for _, want := range []string{"任务书不预选不列打法", "来源事实属于其他目标的只作打法参考", "saker_playbooks"} {
		if !strings.Contains(collaborate, want) {
			t.Fatalf("collaborate skill lost playbook guidance %q:\n%s", want, collaborate)
		}
	}
}

func TestPromptClassifiesFactsByIntentTargetEntity(t *testing.T) {
	db := store.DB{
		Intents: []model.Intent{{
			ID:                 "in_own",
			Title:              "本目标",
			Status:             model.StatusPending,
			InterestEntityRefs: []string{"host:own"},
			FromFactIDs:        []string{"f_own_premise"},
			ContextFactIDs:     []string{"f_own_ctx", "f_other_ctx", "f_unknown_ctx"},
		}},
		Facts: []model.Fact{
			{ID: "f_own_premise", Kind: "host", Title: "本目标前提", EntityRef: "host:own"},
			{ID: "f_own_ctx", Kind: "service", Title: "本目标参考", EntityRef: "host:own"},
			{ID: "f_other_ctx", Kind: "service", Title: "异目标参考", EntityRef: "host:other", Summary: "OTHER-SUMMARY"},
			{ID: "f_unknown_ctx", Kind: "note", Title: "无实体参考"},
		},
	}
	p := BuildPrompt(db, db.Intents[0], "", "", "", 0, false)

	if !strings.Contains(p, "实体：host:own · 本目标") {
		t.Fatalf("own-target fact is not classified as 本目标:\n%s", p)
	}
	if !strings.Contains(p, "实体：host:other · 其他目标（类比参考）") {
		t.Fatalf("cross-target fact is not classified as 其他目标（类比参考）:\n%s", p)
	}
	if !strings.Contains(p, "实体：未记录 · 未知目标") {
		t.Fatalf("fact without an entity is not classified as 未知目标:\n%s", p)
	}
	if !strings.Contains(p, "仅作类比，不构成本目标证据。") {
		t.Fatalf("cross-target reference is missing the analogy line:\n%s", p)
	}
	own := sectionBetween(p, "### f_own_ctx", "### f_other_ctx")
	if strings.Contains(own, "其他目标") || strings.Contains(own, "仅作类比") {
		t.Fatalf("own-target context fact carries the cross-target wording:\n%s", own)
	}
}

func TestPromptMarksCrossTargetPremiseOutOfScope(t *testing.T) {
	db := store.DB{
		Intents: []model.Intent{{
			ID:                 "in_own",
			Title:              "本目标",
			Status:             model.StatusPending,
			InterestEntityRefs: []string{"host:own"},
			FromFactIDs:        []string{"f_other_premise"},
		}},
		Facts: []model.Fact{{
			ID: "f_other_premise", Kind: "vuln", Title: "异目标前提", Summary: "CROSS-PREMISE", EntityRef: "host:other",
		}},
	}
	p := BuildPrompt(db, db.Intents[0], "", "", "", 0, false)
	for _, want := range []string{
		"## 派生自这些事实",
		"### f_other_premise · vuln · 异目标前提",
		"实体：host:other · 其他目标（类比参考）",
		"premise_out_of_scope",
		"仅作类比，不构成本目标证据。",
		"CROSS-PREMISE",
	} {
		if !strings.Contains(p, want) {
			t.Fatalf("brief missing %q:\n%s", want, p)
		}
	}
}

func sectionBetween(s, start, end string) string {
	i := strings.Index(s, start)
	if i < 0 {
		return ""
	}
	j := strings.Index(s[i:], end)
	if j < 0 {
		return s[i:]
	}
	return s[i : i+j]
}

func TestReadinessReportsPremiseOutOfScope(t *testing.T) {
	s, p := newBindingServer(t)
	own, err := p.Store.AddFact(model.Fact{Kind: "host", Title: "本目标前提", EntityRef: "host:own"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := p.Store.AddFact(model.Fact{Kind: "host", Title: "异目标前提", EntityRef: "host:other"})
	if err != nil {
		t.Fatal(err)
	}
	in, err := p.Store.CreateIntent(model.Intent{
		Title: "本目标", Status: model.StatusPending,
		InterestEntityRefs: []string{"host:own"},
		FromFactIDs:        []string{own.ID, other.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	out := s.readiness(p.Store.Snapshot(), in, false)
	if len(out.Premises) != 2 {
		t.Fatalf("premises = %d, want 2", len(out.Premises))
	}
	byID := map[string]premiseReadiness{}
	for _, row := range out.Premises {
		byID[row.ID] = row
	}
	if row := byID[own.ID]; row.Scope != board.EntityScopeOwn || row.OutOfScope {
		t.Fatalf("own-target premise = %+v", row)
	}
	if row := byID[other.ID]; row.Scope != board.EntityScopeOther || !row.OutOfScope || row.Status != premiseRecorded {
		t.Fatalf("cross-target premise = %+v, want recorded + scope other + out_of_scope", row)
	}
	if len(out.TargetEntityRefs) != 1 || out.TargetEntityRefs[0] != "host:own" {
		t.Fatalf("target entity refs = %v", out.TargetEntityRefs)
	}
}

func TestSayRendersCitedFactEntityAndScope(t *testing.T) {
	s, _, in := newSteerServer(t)
	writeSayMarker(t, filepath.Join(s.CaseRoot, in.ID))
	posts := installPostRecorder(s)
	if _, err := s.Store.UpdateIntent(in.ID, func(i *model.Intent) {
		i.InterestEntityRefs = []string{"host:own"}
	}); err != nil {
		t.Fatal(err)
	}
	own, err := s.Store.AddFact(model.Fact{Kind: "host", Title: "同目标事实", EntityRef: "host:own"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.Store.AddFact(model.Fact{Kind: "service", Title: "异目标事实", EntityRef: "host:other", Summary: "OTHER-DETAIL"})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := s.SayIntentWithRefs(context.Background(), in.ID, "按这两条判断", []string{own.ID, other.ID}, false); err != nil {
		t.Fatal(err)
	}
	post := posts.last()
	for _, want := range []string{
		"按这两条判断",
		"### " + own.ID + " · host · 同目标事实",
		"实体：host:own · 本目标",
		"### " + other.ID + " · service · 异目标事实",
		"实体：host:other · 其他目标（类比参考）",
		"仅作类比，不构成本目标证据。",
		"OTHER-DETAIL",
	} {
		if !strings.Contains(post.Text, want) {
			t.Fatalf("say text missing %q:\n%s", want, post.Text)
		}
	}
	if strings.Contains(post.Text, "未附本目标证据") {
		t.Fatalf("a cited say was marked as missing evidence:\n%s", post.Text)
	}
	if len(post.FactRefs) != 2 || post.FactRefs[0] != own.ID || post.FactRefs[1] != other.ID {
		t.Fatalf("say fact refs = %v", post.FactRefs)
	}

	if _, err := s.SayIntent(context.Background(), in.ID, "直接下判断", "", false); err != nil {
		t.Fatal(err)
	}
	if got := posts.last().Text; !strings.Contains(got, "未附本目标证据") {
		t.Fatalf("uncited say was not marked: %s", got)
	}
}

func TestSayUnknownRefFactReturns400(t *testing.T) {
	s, _, in := newSteerServer(t)
	writeSayMarker(t, filepath.Join(s.CaseRoot, in.ID))
	posts := installPostRecorder(s)
	req := httptest.NewRequest(http.MethodPost, "/api/intents/"+in.ID+"/say",
		strings.NewReader(`{"text":"看这条","ref_fact_ids":["f_missing"]}`))
	rec := serveMux(t, s, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown ref say = %d %s, want 400", rec.Code, rec.Body.String())
	}
	if got := posts.all(); len(got) != 0 {
		t.Fatalf("a rejected say still wrote %d message(s)", len(got))
	}
}

func TestSteerUnknownRefFactReturns400(t *testing.T) {
	s, _, in := newSteerServer(t)
	req := httptest.NewRequest(http.MethodPost, "/api/intents/"+in.ID+"/steer",
		strings.NewReader(`{"note":"继续","ref_fact_ids":["f_missing"]}`))
	rec := serveMux(t, s, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown ref steer = %d %s, want 400", rec.Code, rec.Body.String())
	}
	if got, _ := s.Store.GetIntent(in.ID); got.Status != model.StatusRunning {
		t.Fatalf("rejected steer changed the intent to %s", got.Status)
	}
}
