package reading

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

var baseTime = time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)

func sampleMaterials() []Material {
	return []Material{
		{ID: "doc:task", Category: CategoryTask, Title: "项目原文", Source: "documents/task", Version: "rev 1", Order: 10, Text: "任务文档原文", State: StateVisible},
		{ID: "doc:constraints", Category: CategoryConstraints, Title: "内置约束", Source: "documents/constraints", Version: "rev 1", Order: 20, Text: "只读约束", State: StateVisible},
		{ID: "auth:scope", Category: CategoryAuthorization, Title: "授权边界", Source: "operator-scope.jsonl", Version: "operator-scope v1 · 1 条", Order: 30, Text: "授权条目", State: StateVisible},
		{ID: "intent:in_1", Category: CategoryIntent, Title: "本轮意图与验收", Source: "intent:in_1", Version: "edit v1 · context v1", Order: 40, Text: "意图与验收", State: StateVisible},
		{ID: "original:e_1", Category: CategoryOriginal, Title: "scope.txt", Source: "evidence:e_1 · in_1/scope.txt", Version: "sha256:abc", Order: 100, Text: "原件正文：范围不含 10.20.0.7", State: StateVisible, EvidenceID: "e_1", Verified: true, CitedBy: []string{"pt_in_a"}, CitedFacts: []string{"f_1"}},
		{ID: "judgment:fact:f_1@v1", Category: CategoryJudgment, Title: "范围结论", Source: "fact:f_1", Version: "claim v1", Order: 500, Text: "已有判断：范围是 10.20.0.0/24", State: StateVisible, Author: "pt_in_a", FactID: "f_1"},
		{ID: "judgment:note:in_1:1", Category: CategoryJudgment, Title: "意图笔记", Source: "intent:in_1:notes", Version: "note 1", Order: 510, Text: "便签：不要漏了排除项", State: StateVisible, Author: "未记录"},
	}
}

func startSpec(view View) StartSpec {
	return StartSpec{
		Reader: "pt_in_1", Recipient: "pt_in_1", IntentID: "in_1", FactIDs: []string{"f_1"},
		Materials: sampleMaterials(),
		Watched:   []WatchedFact{{FactID: "f_1", Title: "范围结论", ClaimVersion: 1, MaterialID: "judgment:fact:f_1@v1"}},
		View:      view,
	}
}

func categories(materials []MaterialView) []Category {
	out := make([]Category, 0, len(materials))
	for _, m := range materials {
		out = append(out, m.Category)
	}
	return out
}

func TestReadingSelectionAndDisplayAreSeparateAndJudgmentsDeferred(t *testing.T) {
	s := NewSession("rd_sel00001", startSpec(""), baseTime)
	if s.View != "" || len(s.Displays) != 0 || len(s.Materials) != 7 {
		t.Fatalf("new session must not show material before a reading operation: view=%q displays=%d materials=%d", s.View, len(s.Displays), len(s.Materials))
	}
	empty := BuildView(s, baseTime)
	if len(empty.Materials) != 0 || empty.DeferredJudgmentCount != 2 {
		t.Fatalf("empty view = %d materials, deferred=%d; want 0 and 2", len(empty.Materials), empty.DeferredJudgmentCount)
	}
	if empty.FirstJudgmentState != FirstJudgmentUnknown || empty.BlindRead.Claimed || empty.BlindRead.State != BlindReadNotClaimed {
		t.Fatalf("fresh session must not claim first judgment or blind read: %+v", empty)
	}
	if empty.PriorDisplays != PriorDisplaysUnknown {
		t.Fatalf("prior displays = %q, want unknown", empty.PriorDisplays)
	}

	atOriginals := baseTime.Add(time.Minute)
	if err := s.Reveal(ViewOriginals, nil, atOriginals); err != nil {
		t.Fatalf("reveal originals: %v", err)
	}
	view := BuildView(s, atOriginals)
	wantCats := []Category{CategoryTask, CategoryConstraints, CategoryAuthorization, CategoryIntent, CategoryOriginal}
	if got := categories(view.Materials); len(got) != len(wantCats) || got[0] != wantCats[0] || got[4] != wantCats[4] {
		t.Fatalf("originals view categories = %v, want %v", got, wantCats)
	}
	raw, _ := json.Marshal(view)
	if strings.Contains(string(raw), "已有判断：范围是") || strings.Contains(string(raw), "便签：不要漏了排除项") {
		t.Fatalf("originals view leaked deferred judgment text:\n%s", raw)
	}
	if view.DeferredJudgmentCount != 2 {
		t.Fatalf("deferred judgments = %d, want 2", view.DeferredJudgmentCount)
	}
	if len(view.Displays) != 5 {
		t.Fatalf("display records = %d, want 5", len(view.Displays))
	}
	for i, d := range view.Displays {
		if d.Seq != i+1 || d.Category != wantCats[i] || !d.ShownAt.Equal(atOriginals) || d.Trigger != "reveal" {
			t.Fatalf("display %d = %+v; want seq=%d cat=%s at=%s trigger=reveal", i, d, i+1, wantCats[i], atOriginals)
		}
	}
	if len(view.Selections) != 1 || view.Selections[0].Kind != "view" || view.Selections[0].View != ViewOriginals || !view.Selections[0].At.Equal(atOriginals) {
		t.Fatalf("selection not recorded separately: %+v", view.Selections)
	}
	if view.Materials[0].ShownState != ShownStateShown || view.Materials[0].FirstShownAt == nil || !view.Materials[0].FirstShownAt.Equal(atOriginals) || view.Materials[0].ShownOrder != 1 {
		t.Fatalf("shown material view = %+v", view.Materials[0])
	}

	atJudgments := baseTime.Add(2 * time.Minute)
	if err := s.Reveal(ViewJudgments, nil, atJudgments); err != nil {
		t.Fatalf("reveal judgments: %v", err)
	}
	all := BuildView(s, atJudgments)
	if all.DeferredJudgmentCount != 0 || len(all.Materials) != 7 {
		t.Fatalf("judgments view materials=%d deferred=%d, want 7/0", len(all.Materials), all.DeferredJudgmentCount)
	}
	if len(all.Displays) != 7 {
		t.Fatalf("display records after judgments = %d, want 7", len(all.Displays))
	}
	for i, d := range all.Displays[:5] {
		if !d.ShownAt.Equal(atOriginals) || d.Seq != i+1 {
			t.Fatalf("earlier display changed after view switch: %+v", d)
		}
	}
	for i, d := range all.Displays[5:] {
		if d.Category != CategoryJudgment || !d.ShownAt.Equal(atJudgments) || d.Seq != i+6 || d.Trigger != "reveal" {
			t.Fatalf("appended judgment display = %+v", d)
		}
	}
	if len(all.Selections) != 2 || all.Selections[1].View != ViewJudgments || !all.Selections[1].At.Equal(atJudgments) {
		t.Fatalf("view switch selection = %+v", all.Selections)
	}
	if len(all.JudgmentGroups) != 2 || all.JudgmentGroups[0].Author != "pt_in_a" || all.JudgmentGroups[1].Author != "未记录" {
		t.Fatalf("judgment groups = %+v", all.JudgmentGroups)
	}

	atBack := baseTime.Add(3 * time.Minute)
	if err := s.Reveal(ViewOriginals, nil, atBack); err != nil {
		t.Fatalf("switch back: %v", err)
	}
	back := BuildView(s, atBack)
	if len(back.Materials) != 7 || back.DeferredJudgmentCount != 0 {
		t.Fatalf("shown judgments must stay visible after switching back: materials=%d deferred=%d", len(back.Materials), back.DeferredJudgmentCount)
	}
	if len(back.Displays) != 7 {
		t.Fatalf("switching back must not duplicate or erase display records: %d", len(back.Displays))
	}
	if len(back.Selections) != 3 || back.Selections[2].View != ViewOriginals {
		t.Fatalf("switch-back selection = %+v", back.Selections)
	}
}

func TestReadingExpandSpecificJudgmentWithoutRevealingOthers(t *testing.T) {
	s := NewSession("rd_exp00001", startSpec(ViewOriginals), baseTime)
	at := baseTime.Add(time.Minute)
	if err := s.Reveal("", []string{"judgment:note:in_1:1"}, at); err != nil {
		t.Fatalf("expand: %v", err)
	}
	view := BuildView(s, at)
	seen := map[string]bool{}
	for _, m := range view.Materials {
		if m.Category == CategoryJudgment {
			seen[m.ID] = true
		}
	}
	if !seen["judgment:note:in_1:1"] || seen["judgment:fact:f_1@v1"] {
		t.Fatalf("expand must show only the requested judgment: %v", seen)
	}
	if view.DeferredJudgmentCount != 1 {
		t.Fatalf("deferred after one expansion = %d, want 1", view.DeferredJudgmentCount)
	}
	if len(view.Selections) != 2 || view.Selections[1].Kind != "expand" || len(view.Selections[1].MaterialIDs) != 1 {
		t.Fatalf("expand selection = %+v", view.Selections)
	}
	last := view.Displays[len(view.Displays)-1]
	if last.MaterialID != "judgment:note:in_1:1" || last.Trigger != "expand" {
		t.Fatalf("expanded display = %+v", last)
	}
	if err := s.Reveal(ViewOriginals, nil, at); err != nil {
		t.Fatalf("re-reveal originals: %v", err)
	}
	again := BuildView(s, at)
	if len(again.Displays) != len(view.Displays) {
		t.Fatalf("re-reveal duplicated displays: %d -> %d", len(view.Displays), len(again.Displays))
	}
	if err := s.Reveal("sideways", nil, at); !errors.Is(err, ErrViewInvalid) {
		t.Fatalf("invalid view error = %v", err)
	}
	if err := s.Reveal("", []string{"judgment:missing"}, at); !errors.Is(err, ErrMaterialNotFound) {
		t.Fatalf("unknown material error = %v", err)
	}
}

func TestReadingFirstJudgmentIsVoluntaryAndRevisionKeepsOriginal(t *testing.T) {
	s := NewSession("rd_j0010001", startSpec(ViewOriginals), baseTime)
	if got := BuildView(s, baseTime).FirstJudgmentState; got != FirstJudgmentUnknown {
		t.Fatalf("first judgment before saving = %q, want unknown", got)
	}
	if _, err := s.Revise(RevisionInput{Text: "新判断", Reason: "新证据"}, baseTime); !errors.Is(err, ErrReasonRequired) && !errors.Is(err, ErrJudgmentMissing) {
		t.Fatalf("revise without first judgment error = %v", err)
	}
	if _, err := s.RecordJudgment(JudgmentInput{Text: "  "}, baseTime); !errors.Is(err, ErrJudgmentEmpty) {
		t.Fatalf("empty first judgment error = %v", err)
	}
	if _, err := s.RecordJudgment(JudgmentInput{Text: "x", BasedOn: []string{"nope"}}, baseTime); !errors.Is(err, ErrMaterialNotFound) {
		t.Fatalf("unknown citation error = %v", err)
	}

	firstAt := baseTime.Add(time.Minute)
	first, err := s.RecordJudgment(JudgmentInput{Text: "初判：范围是全段", BasedOn: []string{"original:e_1"}}, firstAt)
	if err != nil {
		t.Fatalf("record first: %v", err)
	}
	if first.Kind != JudgmentFirst || first.Supersedes != "" || first.Author != "pt_in_1" || len(first.Citations) != 1 || first.Citations[0].Version != "sha256:abc" || first.Citations[0].Order != 100 {
		t.Fatalf("first judgment = %+v", first)
	}
	afterFirst := BuildView(s, firstAt)
	if afterFirst.FirstJudgmentState != FirstJudgmentSaved || afterFirst.CurrentJudgment == nil || afterFirst.CurrentJudgment.ID != first.ID {
		t.Fatalf("saved first judgment view = %+v", afterFirst)
	}
	for _, u := range afterFirst.Unknowns {
		if u.Key == "first_judgment" {
			t.Fatalf("saved first judgment still reported unknown: %+v", u)
		}
	}
	if afterFirst.BlindRead.Claimed {
		t.Fatal("saving a judgment must not claim blind read")
	}
	if _, err := s.RecordJudgment(JudgmentInput{Text: "again"}, firstAt); !errors.Is(err, ErrJudgmentExists) {
		t.Fatalf("second first-judgment error = %v", err)
	}

	if _, err := s.Revise(RevisionInput{Text: "改判：排除 10.20.0.7", Reason: " "}, firstAt); !errors.Is(err, ErrReasonRequired) {
		t.Fatalf("revise without reason error = %v", err)
	}
	if _, err := s.Revise(RevisionInput{Text: first.Text, Reason: "同文"}, firstAt); !errors.Is(err, ErrJudgmentUnchanged) {
		t.Fatalf("unchanged revise error = %v", err)
	}
	reviseAt := baseTime.Add(2 * time.Minute)
	revised, err := s.Revise(RevisionInput{Text: "改判：排除 10.20.0.7", Reason: "原件写明了排除项", BasedOn: []string{"original:e_1"}}, reviseAt)
	if err != nil {
		t.Fatalf("revise: %v", err)
	}
	if revised.Kind != JudgmentRevise || revised.Supersedes != first.ID || revised.Reason != "原件写明了排除项" || !revised.SavedAt.Equal(reviseAt) {
		t.Fatalf("revised judgment = %+v", revised)
	}
	if len(s.Judgments) != 2 || !reflect.DeepEqual(s.Judgments[0], first) {
		t.Fatalf("revision must keep the original judgment unchanged: %+v", s.Judgments)
	}
	final := BuildView(s, reviseAt)
	if len(final.SavedJudgments) != 2 || final.CurrentJudgment == nil || final.CurrentJudgment.ID != revised.ID {
		t.Fatalf("final judgments = %+v", final.SavedJudgments)
	}
	if final.SavedJudgments[0].Text != "初判：范围是全段" || final.SavedJudgments[1].Reason != "原件写明了排除项" {
		t.Fatalf("original text or revision reason lost: %+v", final.SavedJudgments)
	}
}

func TestReadingCorrectionsAndWithdrawalStayVisibleInDisplayOrder(t *testing.T) {
	s := NewSession("rd_corr0001", startSpec(""), baseTime)
	firstAt := baseTime.Add(time.Minute)
	if err := s.Reveal(ViewOriginals, nil, firstAt); err != nil {
		t.Fatal(err)
	}
	before := BuildView(s, firstAt)
	if len(before.Displays) != 5 {
		t.Fatalf("baseline displays = %d, want 5", len(before.Displays))
	}

	correctAt := baseTime.Add(2 * time.Minute)
	added := s.ApplyLiveFacts([]LiveFact{{
		ID: "f_1", Title: "范围结论", Summary: "更正后：范围不含 10.20.0.7", Source: "fact:f_1", Author: "pt_in_a",
		ClaimVersion: 2, CreatedAt: correctAt,
	}}, correctAt)
	if len(added) != 2 || added[0].Category != CategoryCorrection || added[0].Version != "claim v2" || added[1].Category != CategoryJudgment {
		t.Fatalf("correction materials = %+v", added)
	}
	if added[0].Order <= 510 {
		t.Fatalf("correction order = %d, want appended after existing materials", added[0].Order)
	}
	old := s.Materials[s.materialIndex("judgment:fact:f_1@v1")]
	if old.State != StateSuperseded || old.Text != "已有判断：范围是 10.20.0.0/24" || old.StateNote == "" {
		t.Fatalf("old judgment after correction = %+v", old)
	}
	if got := s.RecordVisible(correctAt, "refresh"); len(got) != 1 || got[0].Category != CategoryCorrection || !got[0].ShownAt.Equal(correctAt) {
		t.Fatalf("auto-shown correction displays = %+v", got)
	}
	afterCorrect := BuildView(s, correctAt)
	if len(afterCorrect.Displays) != 6 || afterCorrect.Displays[5].Category != CategoryCorrection || afterCorrect.Displays[5].Version != "claim v2" {
		t.Fatalf("display order after correction = %+v", afterCorrect.Displays)
	}
	for i := 0; i < 5; i++ {
		if afterCorrect.Displays[i].Category != before.Displays[i].Category || !afterCorrect.Displays[i].ShownAt.Equal(firstAt) {
			t.Fatalf("prior display %d was rewritten: %+v", i, afterCorrect.Displays[i])
		}
	}
	visibleCats := categories(afterCorrect.Materials)
	hasCorrection := false
	for _, c := range visibleCats {
		if c == CategoryCorrection {
			hasCorrection = true
		}
		if c == CategoryJudgment {
			t.Fatalf("originals view auto-showed an unrequested judgment: %v", visibleCats)
		}
	}
	if !hasCorrection {
		t.Fatalf("originals view hid the correction: %v", visibleCats)
	}
	raw, _ := json.Marshal(afterCorrect)
	if !strings.Contains(string(raw), "更正后：范围不含 10.20.0.7") {
		t.Fatalf("correction text missing from response:\n%s", raw)
	}

	atJudgments := baseTime.Add(3 * time.Minute)
	if err := s.Reveal(ViewJudgments, nil, atJudgments); err != nil {
		t.Fatal(err)
	}
	all := BuildView(s, atJudgments)
	foundSuperseded, foundCurrent := false, false
	for _, m := range all.Materials {
		if m.Category != CategoryJudgment {
			continue
		}
		if m.ID == "judgment:fact:f_1@v1" {
			foundSuperseded = m.State == StateSuperseded && m.Text == "已有判断：范围是 10.20.0.0/24"
		}
		if m.ID == "judgment:fact:f_1@v2" {
			foundCurrent = m.Text == "更正后：范围不含 10.20.0.7"
		}
	}
	if !foundSuperseded || !foundCurrent {
		t.Fatalf("judgments view must keep superseded original and current version: superseded=%v current=%v", foundSuperseded, foundCurrent)
	}

	withdrawAt := baseTime.Add(4 * time.Minute)
	added = s.ApplyLiveFacts([]LiveFact{{ID: "f_1", Title: "范围结论", Source: "fact:f_1", Author: "pt_in_a", ClaimVersion: 2, Withdrawn: true, CreatedAt: withdrawAt}}, withdrawAt)
	if len(added) != 1 || added[0].Category != CategoryCorrection || added[0].State != StateWithdrawn || added[0].Text != "" {
		t.Fatalf("withdrawal correction = %+v", added)
	}
	if got := s.RecordVisible(withdrawAt, "refresh"); len(got) != 1 || got[0].Version != "withdrawn" {
		t.Fatalf("withdrawal display = %+v", got)
	}
	withdrawnView := BuildView(s, withdrawAt)
	lastDisplay := withdrawnView.Displays[len(withdrawnView.Displays)-1]
	if lastDisplay.Category != CategoryCorrection || lastDisplay.Version != "withdrawn" || !lastDisplay.ShownAt.Equal(withdrawAt) {
		t.Fatalf("last display after withdrawal = %+v", lastDisplay)
	}
	raw, _ = json.Marshal(withdrawnView)
	if !strings.Contains(string(raw), "已撤回") || !strings.Contains(string(raw), "已有判断：范围是 10.20.0.0/24") {
		t.Fatalf("withdrawal response must mark withdrawal and keep displayed history:\n%s", raw)
	}
	supersededMat := s.Materials[s.materialIndex("judgment:fact:f_1@v2")]
	if supersededMat.State != StateWithdrawn || supersededMat.Text != "更正后：范围不含 10.20.0.7" {
		t.Fatalf("withdrawn current judgment = %+v", supersededMat)
	}
	if again := s.ApplyLiveFacts([]LiveFact{{ID: "f_1", Withdrawn: true, ClaimVersion: 2}}, withdrawAt); len(again) != 0 {
		t.Fatalf("same withdrawal must not duplicate corrections: %+v", again)
	}
}

func TestReadingMissingWatchedFactBecomesVisibleCorrection(t *testing.T) {
	s := NewSession("rd_miss0001", startSpec(ViewOriginals), baseTime)
	at := baseTime.Add(time.Minute)
	added := s.ApplyLiveFacts(nil, at)
	if len(added) != 1 || added[0].Category != CategoryCorrection || added[0].State != StateMissing || added[0].Version != "missing" {
		t.Fatalf("missing fact correction = %+v", added)
	}
	if got := s.RecordVisible(at, "refresh"); len(got) != 1 || got[0].Category != CategoryCorrection {
		t.Fatalf("missing correction display = %+v", got)
	}
}

func TestReadingResumeWithoutHistoryMarksPriorDisplaysUnknown(t *testing.T) {
	spec := startSpec("")
	spec.Resume = true
	s := NewSession("rd_res00001", spec, baseTime)
	view := BuildView(s, baseTime)
	if !view.Session.HistoryMissing || view.PriorDisplays != PriorDisplaysUnknown || view.Session.HistoryNote == "" {
		t.Fatalf("resumed session must report missing history and unknown prior displays: %+v", view.Session)
	}
	found := false
	for _, u := range view.Unknowns {
		if u.Key == "prior_displays" && strings.Contains(u.Note, "恢复") {
			found = true
		}
	}
	if !found {
		t.Fatalf("prior_displays unknown missing from %+v", view.Unknowns)
	}
	if view.BlindRead.Claimed || view.BlindRead.State != BlindReadNotClaimed || view.FirstJudgmentState != FirstJudgmentUnknown {
		t.Fatalf("resumed session must not claim blind read or first judgment: %+v", view)
	}
	at := baseTime.Add(time.Minute)
	if err := s.Reveal(ViewJudgments, nil, at); err != nil {
		t.Fatal(err)
	}
	after := BuildView(s, at)
	if after.PriorDisplays != PriorDisplaysUnknown || !after.Session.HistoryMissing {
		t.Fatalf("prior displays must remain unknown after new displays: %+v", after.Session)
	}
	for _, m := range after.Materials {
		if m.ShownState == ShownStateShown && m.FirstShownAt != nil {
			if !m.FirstShownAt.Equal(at) {
				t.Fatalf("new display in resumed session claims earlier time: %+v", m)
			}
		}
	}
}

func TestReadingSharedOriginalsListedOnceAndDivergentJudgmentsKept(t *testing.T) {
	materials := []Material{
		{ID: "original:e_shared", Category: CategoryOriginal, Title: "共同原件", Source: "evidence:e_shared", Version: "sha256:shared", Order: 100, Text: "原件：只列出两个样本", State: StateVisible,
			CitedBy: []string{"pt_in_a", "pt_in_b", "pt_in_c"}, CitedFacts: []string{"f_a", "f_b", "f_c"}},
		{ID: "original:e_unique", Category: CategoryOriginal, Title: "单独原件", Source: "evidence:e_unique", Version: "sha256:unique", Order: 110, Text: "另一份原件", State: StateVisible,
			CitedBy: []string{"pt_in_a"}, CitedFacts: []string{"f_a"}},
		{ID: "judgment:fact:f_a@v1", Category: CategoryJudgment, Title: "甲", Source: "fact:f_a", Version: "claim v1", Order: 500, Text: "结论：本期全部条目已核对", State: StateVisible, Author: "pt_in_a", FactID: "f_a"},
		{ID: "judgment:fact:f_b@v1", Category: CategoryJudgment, Title: "乙", Source: "fact:f_b", Version: "claim v1", Order: 510, Text: "结论：原件只列出两个样本，总量未知", State: StateVisible, Author: "pt_in_b", FactID: "f_b"},
		{ID: "judgment:fact:f_c@v1", Category: CategoryJudgment, Title: "丙", Source: "fact:f_c", Version: "claim v1", Order: 520, Text: "结论：无法判断总量", State: StateVisible, Author: "pt_in_c", FactID: "f_c"},
	}
	s := NewSession("rd_share0001", StartSpec{Reader: "operator", Materials: materials, View: ViewJudgments}, baseTime)
	view := BuildView(s, baseTime)
	originals, judgments := 0, 0
	for _, m := range view.Materials {
		switch m.Category {
		case CategoryOriginal:
			originals++
		case CategoryJudgment:
			judgments++
		}
	}
	if originals != 2 || judgments != 3 {
		t.Fatalf("originals=%d judgments=%d; want shared original once (2 originals total) and 3 separate judgments", originals, judgments)
	}
	if len(view.JudgmentGroups) != 3 || len(view.JudgmentGroups[0].Judgments) != 1 || len(view.JudgmentGroups[1].Judgments) != 1 || len(view.JudgmentGroups[2].Judgments) != 1 {
		t.Fatalf("judgment groups = %+v", view.JudgmentGroups)
	}
	texts := map[string]bool{}
	for _, g := range view.JudgmentGroups {
		for _, j := range g.Judgments {
			texts[j.Text] = true
		}
	}
	if len(texts) != 3 || !texts["结论：本期全部条目已核对"] || !texts["结论：原件只列出两个样本，总量未知"] || !texts["结论：无法判断总量"] {
		t.Fatalf("divergent judgments were merged or dropped: %v", texts)
	}
	if len(view.SharedOriginals) != 1 {
		t.Fatalf("shared originals = %+v, want exactly the shared one", view.SharedOriginals)
	}
	shared := view.SharedOriginals[0]
	if shared.MaterialID != "original:e_shared" || shared.CitationCount != 3 || len(shared.CitedBy) != 3 || len(shared.CitedFacts) != 3 {
		t.Fatalf("shared original = %+v", shared)
	}
	if !strings.Contains(shared.CitationNote, "不代表可信度") || !strings.Contains(shared.CitationNote, "不能按引用次数换算可信度") {
		t.Fatalf("shared original must not derive credibility from citation count: %q", shared.CitationNote)
	}
	raw, _ := json.Marshal(view)
	if strings.Contains(string(raw), "\"credibility\"") || strings.Contains(string(raw), "\"trust_score\"") || strings.Contains(string(raw), "\"confidence_score\"") {
		t.Fatalf("shared original exposed a credibility-style score:\n%s", raw)
	}

	inspection := Inspect(materials)
	if len(inspection.SharedOriginals) != 1 || len(inspection.JudgmentGroups) != 3 || len(inspection.Materials) != 5 {
		t.Fatalf("inspect = %+v", inspection)
	}
	if inspection.SharedOriginals[0].CitationCount != 3 || !strings.Contains(inspection.Note, "不合并") {
		t.Fatalf("inspect shared = %+v note=%q", inspection.SharedOriginals[0], inspection.Note)
	}
	for _, m := range inspection.Materials {
		if m.ShownState != ShownStateNotApplicable {
			t.Fatalf("inspect shown_state = %q, want not_applicable", m.ShownState)
		}
	}
}

func TestReadingStoreRoundTripAndRestartReadability(t *testing.T) {
	dir := t.TempDir()
	st := Open(dir)
	s, err := st.Start(startSpec(""), baseTime)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if !ValidID(s.ID) {
		t.Fatalf("session id = %q", s.ID)
	}
	at := baseTime.Add(time.Minute)
	if _, err := st.Update(s.ID, at, func(cur *Session, now time.Time) error {
		return cur.Reveal(ViewOriginals, nil, now)
	}); err != nil {
		t.Fatalf("reveal: %v", err)
	}
	if _, err := st.Update(s.ID, at.Add(time.Minute), func(cur *Session, now time.Time) error {
		_, err := cur.RecordJudgment(JudgmentInput{Text: "初判", BasedOn: []string{"original:e_1"}}, now)
		return err
	}); err != nil {
		t.Fatalf("judgment: %v", err)
	}

	restarted := Open(dir)
	got, err := restarted.Get(s.ID)
	if err != nil {
		t.Fatalf("get after restart: %v", err)
	}
	view := BuildView(got, at.Add(2*time.Minute))
	if len(view.Displays) != 5 || len(view.Selections) != 1 || len(view.SavedJudgments) != 1 || view.FirstJudgmentState != FirstJudgmentSaved {
		t.Fatalf("persisted session lost state: displays=%d selections=%d judgments=%d first=%s", len(view.Displays), len(view.Selections), len(view.SavedJudgments), view.FirstJudgmentState)
	}
	if view.Session.HistoryMissing || view.PriorDisplays != PriorDisplaysUnknown {
		t.Fatalf("persisted displays must remain known while prior exposure stays unknown: %+v", view.Session)
	}
	if _, err := restarted.Get("rd_missing01"); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("missing session error = %v", err)
	}
	if _, err := restarted.Get("../escape"); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("invalid id error = %v", err)
	}

	path := filepath.Join(dir, "reading", "sessions", s.ID+".json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read session file: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	delete(doc, "schema_version")
	delete(doc, "displays")
	delete(doc, "selections")
	legacy, _ := json.Marshal(doc)
	if err := os.WriteFile(path, legacy, 0o600); err != nil {
		t.Fatal(err)
	}
	restored, err := restarted.Get(s.ID)
	if err != nil {
		t.Fatalf("get legacy: %v", err)
	}
	restoredView := BuildView(restored, at)
	if !restoredView.Session.HistoryMissing || restoredView.PriorDisplays != PriorDisplaysUnknown {
		t.Fatalf("session without display history must mark prior displays unknown: %+v", restoredView.Session)
	}
}

func TestReadingLiveFactKeepsSummaryAndDocInCorrectionAndCurrentJudgment(t *testing.T) {
	s := NewSession("rd_doc00001", startSpec(ViewOriginals), baseTime)
	at := baseTime.Add(time.Minute)
	added := s.ApplyLiveFacts([]LiveFact{{
		ID: "f_1", Title: "范围结论", Summary: "摘要保持一致", Doc: "更正后的详细正文",
		Source: "fact:f_1", Author: "pt_in_a", ClaimVersion: 2, CreatedAt: at,
	}}, at)
	if len(added) != 2 || added[0].Category != CategoryCorrection || added[1].Category != CategoryJudgment {
		t.Fatalf("added materials = %+v", added)
	}
	want := "摘要保持一致\n\n更正后的详细正文"
	if added[0].Text != want || added[1].Text != want {
		t.Fatalf("correction/current text = %q / %q, want %q", added[0].Text, added[1].Text, want)
	}
	if got := FactText("只有摘要", ""); got != "只有摘要" {
		t.Fatalf("FactText without doc = %q", got)
	}
	if got := FactText("", "只有正文"); got != "只有正文" {
		t.Fatalf("FactText without summary = %q", got)
	}
	if got := FactText("同一段", "同一段"); got != "同一段" {
		t.Fatalf("FactText with identical summary/doc = %q", got)
	}
}

func TestReadingUpdateSkipsDiskWhenNothingChangedButWritesOnChange(t *testing.T) {
	dir := t.TempDir()
	st := Open(dir)
	s, err := st.Start(startSpec(ViewOriginals), baseTime)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "reading", "sessions", s.ID+".json")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(before, []byte("\n  \"id\"")) {
		t.Fatalf("session file is still pretty-printed:\n%s", before)
	}
	old := baseTime.Add(-time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	unchanged, err := st.Update(s.ID, baseTime.Add(time.Minute), func(cur *Session, now time.Time) error {
		cur.ApplyLiveFacts([]LiveFact{{ID: "f_1", ClaimVersion: 1}}, now)
		cur.RecordVisible(now, "refresh")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !unchanged.UpdatedAt.Equal(s.UpdatedAt) {
		t.Fatalf("no-op update changed updated_at: %s -> %s", s.UpdatedAt, unchanged.UpdatedAt)
	}
	afterNoop, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, afterNoop) {
		t.Fatalf("no-op update rewrote the session file")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.ModTime().After(old.Add(time.Second)) {
		t.Fatalf("no-op update touched the session file: mtime=%s", info.ModTime())
	}

	changedAt := baseTime.Add(2 * time.Minute)
	changed, err := st.Update(s.ID, changedAt, func(cur *Session, now time.Time) error {
		return cur.Reveal(ViewJudgments, nil, now)
	})
	if err != nil {
		t.Fatal(err)
	}
	if !changed.UpdatedAt.Equal(changedAt) {
		t.Fatalf("changed update kept updated_at = %s, want %s", changed.UpdatedAt, changedAt)
	}
	if len(changed.Displays) <= len(s.Displays) {
		t.Fatalf("view change did not add displays: %d -> %d", len(s.Displays), len(changed.Displays))
	}
	afterChange, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(before, afterChange) {
		t.Fatalf("view change with new displays did not rewrite the session file")
	}
}
