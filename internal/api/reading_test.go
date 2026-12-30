package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/project"
	"github.com/kksty/saker/internal/reading"
	"github.com/kksty/saker/internal/store"
)

type readingView struct {
	SchemaVersion int `json:"schema_version"`
	Session       struct {
		ID             string   `json:"id"`
		Reader         string   `json:"reader"`
		Recipient      string   `json:"recipient"`
		IntentID       string   `json:"intent_id"`
		FactIDs        []string `json:"fact_ids"`
		View           string   `json:"view"`
		HistoryMissing bool     `json:"history_missing"`
		HistoryNote    string   `json:"history_note"`
		Notes          []string `json:"notes"`
	} `json:"session"`
	View                  string                   `json:"view"`
	Materials             []reading.MaterialView   `json:"materials"`
	DeferredJudgmentCount int                      `json:"deferred_judgment_count"`
	JudgmentGroups        []reading.JudgmentGroup  `json:"judgment_groups"`
	SharedOriginals       []reading.SharedOriginal `json:"shared_originals"`
	SavedJudgments        []reading.Judgment       `json:"saved_judgments"`
	FirstJudgmentState    string                   `json:"first_judgment_state"`
	CurrentJudgment       *reading.Judgment        `json:"current_judgment"`
	Selections            []reading.Selection      `json:"selections"`
	Displays              []reading.Display        `json:"displays"`
	Deliveries            []reading.Delivery       `json:"deliveries"`
	DeliveryState         string                   `json:"delivery_state"`
	DeliveryNote          string                   `json:"delivery_note"`
	PriorDisplays         string                   `json:"prior_displays"`
	BlindRead             reading.BlindRead        `json:"blind_read"`
	Unknowns              []reading.Unknown        `json:"unknowns"`
}

type readingAPIFixture struct {
	s *Server
	p *project.Project
}

func newReadingAPIFixture(t *testing.T) *readingAPIFixture {
	t.Helper()
	s, p := newBindingServer(t)
	if _, err := p.Store.SaveDocument(0, store.DocumentTask, "任务：核对虚构清单的范围与条件，不修改真实数据。", "operator"); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.SaveDocument(0, store.DocumentConstraints, "只读；不新增范围；发现更正须核对新版本。", "operator"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.AppendOperatorScope(p.Dir, store.OperatorScopeEntry{
		V: store.OperatorScopeVersion, Kind: store.OperatorScopeKindAuthorization, Actor: "operator",
		Summary: "仅核对虚构清单范围", Note: "合成实验授权条目",
	}); err != nil {
		t.Fatal(err)
	}
	return &readingAPIFixture{s: s, p: p}
}

func (f *readingAPIFixture) evidence(t *testing.T, intentID, name, body string) model.Evidence {
	t.Helper()
	rel := intentID + "/" + name
	abs := filepath.Join(f.s.CaseRoot, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(abs, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(body))
	e, err := f.p.Store.AddEvidence(model.Evidence{
		IntentID: intentID, URI: rel, Name: name, Mime: "text/plain; charset=utf-8",
		Size: int64(len(body)), Digest: hex.EncodeToString(sum[:]),
	})
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func (f *readingAPIFixture) fact(t *testing.T, authorTag, title, summary string, evidenceIDs []string) model.Fact {
	t.Helper()
	in, err := f.p.Store.CreateIntent(model.Intent{Title: "作者-" + authorTag, Description: "合成判断作者"})
	if err != nil {
		t.Fatal(err)
	}
	run, err := f.p.Store.AddRun(model.Run{IntentID: in.ID, Node: "local"})
	if err != nil {
		t.Fatal(err)
	}
	fact, err := f.p.Store.AddFact(model.Fact{
		IntentID: in.ID, SourceRunID: run.ID, Kind: "note", Title: title, Summary: summary,
		Origin: model.OriginDeclared, EvidenceIDs: evidenceIDs,
	})
	if err != nil {
		t.Fatal(err)
	}
	return fact
}

func (f *readingAPIFixture) intent(t *testing.T, title string, factIDs []string) model.Intent {
	t.Helper()
	in, err := f.p.Store.CreateIntent(model.Intent{
		Title: title, Description: "按任务文档核对原件与已有判断", Doc: "只读；不扩大范围", Eval: "写出结论、条件与来源",
		FromFactIDs: factIDs,
	})
	if err != nil {
		t.Fatal(err)
	}
	return in
}

func readingViewCall(t *testing.T, s *Server, method, target string, body any) (int, readingView, string) {
	t.Helper()
	rec := call(t, s, method, target, body)
	var view readingView
	if rec.Body.Len() > 0 {
		_ = json.Unmarshal(rec.Body.Bytes(), &view)
	}
	return rec.Code, view, rec.Body.String()
}

func readingMaterialByID(view readingView, id string) (reading.MaterialView, bool) {
	for _, m := range view.Materials {
		if m.ID == id {
			return m, true
		}
	}
	return reading.MaterialView{}, false
}

func readingMaterialsOf(view readingView, category reading.Category) []reading.MaterialView {
	out := []reading.MaterialView{}
	for _, m := range view.Materials {
		if m.Category == category {
			out = append(out, m)
		}
	}
	return out
}

func readingUnknownKeys(view readingView) map[string]string {
	out := map[string]string{}
	for _, u := range view.Unknowns {
		out[u.Key] = u.Note
	}
	return out
}

func TestReadingOriginalsFirstThenJudgmentsHTTP(t *testing.T) {
	f := newReadingAPIFixture(t)
	ev := f.evidence(t, "in_src", "scope.txt", "原件：授权范围 10.20.0.0/24，但排除 10.20.0.7。")
	fact := f.fact(t, "a", "范围结论", "已有总结：范围是整段 10.20.0.0/24（遗漏排除项）", []string{ev.ID})
	in := f.intent(t, "核对范围", []string{fact.ID})

	code, created, raw := readingViewCall(t, f.s, http.MethodPost, "/api/reading/sessions", map[string]any{"intent_id": in.ID})
	if code != http.StatusCreated || created.Session.ID == "" || created.View != "" {
		t.Fatalf("create session = %d view=%q body=%s", code, created.View, raw)
	}
	if len(created.Materials) != 0 || len(created.Selections) != 0 || len(created.Displays) != 0 {
		t.Fatalf("session before a reading operation must show nothing: %s", raw)
	}
	if created.DeferredJudgmentCount != 1 || created.FirstJudgmentState != reading.FirstJudgmentUnknown {
		t.Fatalf("new session deferred=%d first=%q", created.DeferredJudgmentCount, created.FirstJudgmentState)
	}
	if created.BlindRead.Claimed || created.PriorDisplays != reading.PriorDisplaysUnknown {
		t.Fatalf("new session claimed blind read/prior display: %+v", created)
	}
	for _, key := range []string{"prior_displays", "first_judgment", "display_channels"} {
		if _, ok := readingUnknownKeys(created)[key]; !ok {
			t.Fatalf("new session missing unknown %q: %+v", key, created.Unknowns)
		}
	}

	sessionPath := "/api/reading/sessions/" + created.Session.ID
	code, originals, raw := readingViewCall(t, f.s, http.MethodPost, sessionPath+"/reveal", map[string]any{"view": "originals"})
	if code != http.StatusOK || originals.View != "originals" {
		t.Fatalf("reveal originals = %d view=%q body=%s", code, originals.View, raw)
	}
	if strings.Contains(raw, "已有总结：范围是整段") || strings.Contains(raw, "遗漏排除项") {
		t.Fatalf("originals view leaked deferred judgment text:\n%s", raw)
	}
	if originals.DeferredJudgmentCount != 1 {
		t.Fatalf("deferred judgments after originals reveal = %d, want 1", originals.DeferredJudgmentCount)
	}
	cats := []reading.Category{}
	for _, m := range originals.Materials {
		cats = append(cats, m.Category)
	}
	wantCats := []reading.Category{reading.CategoryTask, reading.CategoryConstraints, reading.CategoryAuthorization, reading.CategoryIntent, reading.CategoryOriginal}
	if len(cats) != len(wantCats) {
		t.Fatalf("originals categories = %v, want %v", cats, wantCats)
	}
	for i := range wantCats {
		if cats[i] != wantCats[i] {
			t.Fatalf("originals category[%d] = %s, want %s (all=%v)", i, cats[i], wantCats[i], cats)
		}
	}
	if len(originals.Selections) != 1 || originals.Selections[0].Kind != "view" || originals.Selections[0].View != reading.ViewOriginals {
		t.Fatalf("selection not separately recorded: %+v", originals.Selections)
	}
	if len(originals.Displays) != 5 {
		t.Fatalf("displays = %d, want 5: %+v", len(originals.Displays), originals.Displays)
	}
	for i, d := range originals.Displays {
		if d.Seq != i+1 || d.Category != wantCats[i] || d.Version == "" || d.Order == 0 || d.ShownAt.IsZero() || d.Trigger != "reveal" || d.Title == "" {
			t.Fatalf("display[%d] incomplete: %+v", i, d)
		}
	}
	orig, ok := readingMaterialByID(originals, "original:"+ev.ID)
	if !ok || orig.State != reading.StateVisible || !orig.Verified || orig.Text != "原件：授权范围 10.20.0.0/24，但排除 10.20.0.7。" {
		t.Fatalf("original material = %+v", orig)
	}
	if orig.Source == "" || orig.Version != "sha256:"+ev.Digest || len(orig.CitedFacts) != 1 || orig.CitedFacts[0] != fact.ID || len(orig.CitedBy) != 1 || !strings.HasPrefix(orig.CitedBy[0], "pt_") {
		t.Fatalf("original source/version/citation = %+v", orig)
	}
	if originals.Materials[0].ShownState != reading.ShownStateShown || originals.Materials[0].FirstShownAt == nil {
		t.Fatalf("shown state missing: %+v", originals.Materials[0])
	}

	code, again, raw := readingViewCall(t, f.s, http.MethodGet, sessionPath, nil)
	if code != http.StatusOK || len(again.Displays) != 5 || len(again.Selections) != 1 || again.View != "originals" {
		t.Fatalf("GET after reveal = %d view=%q displays=%d selections=%d", code, again.View, len(again.Displays), len(again.Selections))
	}
	if strings.Contains(raw, "已有总结：范围是整段") {
		t.Fatalf("GET originals leaked deferred judgment:\n%s", raw)
	}

	code, judgments, raw := readingViewCall(t, f.s, http.MethodPost, sessionPath+"/reveal", map[string]any{"view": "judgments"})
	if code != http.StatusOK || judgments.View != "judgments" {
		t.Fatalf("reveal judgments = %d view=%q", code, judgments.View)
	}
	if !strings.Contains(raw, "已有总结：范围是整段 10.20.0.0/24（遗漏排除项）") {
		t.Fatalf("judgments view missing ledger summary:\n%s", raw)
	}
	if len(judgments.Materials) != 6 || len(judgments.Displays) != 6 || len(judgments.Selections) != 2 {
		t.Fatalf("judgments view materials=%d displays=%d selections=%d", len(judgments.Materials), len(judgments.Displays), len(judgments.Selections))
	}
	if len(judgments.JudgmentGroups) != 1 || !strings.HasPrefix(judgments.JudgmentGroups[0].Author, "pt_") {
		t.Fatalf("judgment groups = %+v", judgments.JudgmentGroups)
	}
	last := judgments.Displays[5]
	if last.Category != reading.CategoryJudgment || !strings.HasPrefix(last.MaterialID, "judgment:fact:"+fact.ID+"@v1") || last.Trigger != "reveal" || last.Seq != 6 {
		t.Fatalf("appended judgment display = %+v", last)
	}
	for i := 0; i < 5; i++ {
		if !judgments.Displays[i].ShownAt.Equal(originals.Displays[i].ShownAt) || judgments.Displays[i].Seq != originals.Displays[i].Seq {
			t.Fatalf("earlier display changed after judgments reveal: old=%+v new=%+v", originals.Displays[i], judgments.Displays[i])
		}
	}

	code, withJudgment, raw := readingViewCall(t, f.s, http.MethodPost, sessionPath+"/judgment", map[string]any{
		"text": "初判：范围是 10.20.0.0/24", "based_on": []string{orig.ID},
	})
	if code != http.StatusOK || withJudgment.FirstJudgmentState != reading.FirstJudgmentSaved || len(withJudgment.SavedJudgments) != 1 {
		t.Fatalf("save first judgment = %d state=%q body=%s", code, withJudgment.FirstJudgmentState, raw)
	}
	first := withJudgment.SavedJudgments[0]
	if first.Kind != reading.JudgmentFirst || first.Text != "初判：范围是 10.20.0.0/24" || len(first.Citations) != 1 || first.Citations[0].Version != "sha256:"+ev.Digest || first.Citations[0].Order != orig.Order {
		t.Fatalf("first judgment citations = %+v", first)
	}
	if _, ok := readingUnknownKeys(withJudgment)["first_judgment"]; ok {
		t.Fatalf("saved first judgment still reported unknown: %+v", withJudgment.Unknowns)
	}
	if withJudgment.BlindRead.Claimed {
		t.Fatal("saving a judgment must not claim blind read")
	}
	if code, _, body := readingViewCall(t, f.s, http.MethodPost, sessionPath+"/judgment", map[string]any{"text": "第二次当成首判"}); code != http.StatusConflict || !strings.Contains(body, "reading_judgment_exists") {
		t.Fatalf("second first-judgment = %d %s", code, body)
	}
	if code, _, body := readingViewCall(t, f.s, http.MethodPost, sessionPath+"/revise", map[string]any{"text": "改判：排除 10.20.0.7"}); code != http.StatusBadRequest || !strings.Contains(body, "reading_reason_required") {
		t.Fatalf("revise without reason = %d %s", code, body)
	}
	code, revised, raw := readingViewCall(t, f.s, http.MethodPost, sessionPath+"/revise", map[string]any{
		"text": "改判：范围是 10.20.0.0/24，排除 10.20.0.7", "reason": "原件明确了排除项", "based_on": []string{orig.ID},
	})
	if code != http.StatusOK || len(revised.SavedJudgments) != 2 {
		t.Fatalf("revise = %d body=%s", code, raw)
	}
	if revised.SavedJudgments[0].Text != first.Text || revised.SavedJudgments[0].Reason != "" {
		t.Fatalf("original judgment text rewritten: %+v", revised.SavedJudgments[0])
	}
	changed := revised.SavedJudgments[1]
	if changed.Kind != reading.JudgmentRevise || changed.Supersedes != first.ID || changed.Reason != "原件明确了排除项" || changed.Text != "改判：范围是 10.20.0.0/24，排除 10.20.0.7" {
		t.Fatalf("revision = %+v", changed)
	}
	if revised.CurrentJudgment == nil || revised.CurrentJudgment.ID != changed.ID {
		t.Fatalf("current judgment = %+v", revised.CurrentJudgment)
	}

	code, back, raw := readingViewCall(t, f.s, http.MethodPost, sessionPath+"/reveal", map[string]any{"view": "originals"})
	if code != http.StatusOK || len(back.Materials) != 6 || back.DeferredJudgmentCount != 0 || len(back.Displays) != 6 {
		t.Fatalf("switch back = %d materials=%d deferred=%d displays=%d", code, len(back.Materials), back.DeferredJudgmentCount, len(back.Displays))
	}
	if !strings.Contains(raw, "已有总结：范围是整段") {
		t.Fatalf("previously shown judgment disappeared after switching back:\n%s", raw)
	}
}

type readingInboxStub struct {
	mu       sync.Mutex
	messages map[string][]NativeMessage
}

func (st *readingInboxStub) add(participant string, m NativeMessage) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.messages == nil {
		st.messages = map[string][]NativeMessage{}
	}
	st.messages[participant] = append(st.messages[participant], m)
}

func (st *readingInboxStub) inbox(participant, after string) ([]NativeMessage, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	all := st.messages[participant]
	start := 0
	if after != "" {
		for i, m := range all {
			if m.IOAMessageID == after {
				start = i + 1
				break
			}
		}
	}
	out := make([]NativeMessage, 0, len(all)-start)
	return append(out, all[start:]...), nil
}

func TestReadingE1CorrectionsAndDirectedMessagesStayVisibleAndOrdered(t *testing.T) {
	f := newReadingAPIFixture(t)
	ev := f.evidence(t, "in_e1_src", "scope.txt", "原件 v1：范围 10.20.0.0/24，未写排除项。")
	fact := f.fact(t, "e1", "范围结论", "已有判断 v1：范围是 10.20.0.0/24", []string{ev.ID})
	in := f.intent(t, "核对范围（E1）", []string{fact.ID})
	recipient := collab.ParticipantID(in.ID)
	stub := &readingInboxStub{}
	f.s.NativeInbox = stub.inbox

	code, created, raw := readingViewCall(t, f.s, http.MethodPost, "/api/reading/sessions", map[string]any{"intent_id": in.ID})
	if code != http.StatusCreated {
		t.Fatalf("create E1 session = %d %s", code, raw)
	}
	sessionPath := "/api/reading/sessions/" + created.Session.ID
	code, first, raw := readingViewCall(t, f.s, http.MethodPost, sessionPath+"/reveal", map[string]any{"view": "originals"})
	if code != http.StatusOK {
		t.Fatalf("reveal originals = %d %s", code, raw)
	}
	baselineDisplays := len(first.Displays)
	if baselineDisplays != 5 {
		t.Fatalf("baseline displays = %d, want 5", baselineDisplays)
	}
	if strings.Contains(raw, "已有判断 v1") {
		t.Fatalf("originals view leaked judgment before expansion:\n%s", raw)
	}

	if _, err := f.p.Store.UpdateFact(fact.ID, func(cur *model.Fact) {
		cur.Summary = "更正后判断 v2：范围是 10.20.0.0/24，排除 10.20.0.7"
	}); err != nil {
		t.Fatal(err)
	}
	stub.add(recipient, NativeMessage{IOAMessageID: "m-1", EventID: "evt-1", From: collab.CommanderID, To: recipient, Kind: "say", Text: "定向：请优先核对排除项", CreatedAt: "2026-12-30T10:05:00Z", Status: "saved"})
	stub.add("pt_other", NativeMessage{IOAMessageID: "m-other", EventID: "evt-other", From: collab.CommanderID, To: "pt_other", Kind: "say", Text: "别人的定向消息", CreatedAt: "2026-12-30T10:06:00Z", Status: "saved"})

	code, afterCorrection, raw := readingViewCall(t, f.s, http.MethodGet, sessionPath, nil)
	if code != http.StatusOK {
		t.Fatalf("GET after correction = %d %s", code, raw)
	}
	corrections := readingMaterialsOf(afterCorrection, reading.CategoryCorrection)
	if len(corrections) != 1 {
		t.Fatalf("corrections = %d, want 1 visible even in originals view: %s", len(corrections), raw)
	}
	corr := corrections[0]
	if corr.Version != "claim v2" || corr.State != reading.StateVisible || corr.Text != "更正后判断 v2：范围是 10.20.0.0/24，排除 10.20.0.7" || !strings.Contains(corr.Title, "更正") || corr.FactID != fact.ID {
		t.Fatalf("correction material = %+v", corr)
	}
	if len(afterCorrection.Displays) != baselineDisplays+1 {
		t.Fatalf("displays after correction = %d, want %d", len(afterCorrection.Displays), baselineDisplays+1)
	}
	last := afterCorrection.Displays[len(afterCorrection.Displays)-1]
	if last.Category != reading.CategoryCorrection || last.Version != "claim v2" || last.Trigger != "refresh" || last.ShownAt.Before(first.Displays[baselineDisplays-1].ShownAt) {
		t.Fatalf("correction display = %+v", last)
	}
	for i := 0; i < baselineDisplays; i++ {
		if afterCorrection.Displays[i].MaterialID != first.Displays[i].MaterialID || !afterCorrection.Displays[i].ShownAt.Equal(first.Displays[i].ShownAt) {
			t.Fatalf("prior display %d was reordered or rewritten: %+v vs %+v", i, first.Displays[i], afterCorrection.Displays[i])
		}
	}
	if _, ok := readingMaterialByID(afterCorrection, "judgment:fact:"+fact.ID+"@v2"); ok {
		t.Fatalf("originals view auto-showed the new judgment without reveal: %s", raw)
	}
	old := func() (reading.MaterialView, bool) {
		for _, m := range afterCorrection.Materials {
			if m.ID == "judgment:fact:"+fact.ID+"@v1" {
				return m, true
			}
		}
		return reading.MaterialView{}, false
	}
	if _, visible := old(); visible {
		t.Fatalf("superseded judgment should not be auto-shown in originals view")
	}

	if len(afterCorrection.Deliveries) != 1 {
		t.Fatalf("deliveries = %d, want only the message addressed to this recipient: %+v", len(afterCorrection.Deliveries), afterCorrection.Deliveries)
	}
	delivery := afterCorrection.Deliveries[0]
	if delivery.MessageID != "evt-1" || delivery.To != recipient || delivery.From != collab.CommanderID || delivery.Kind != "say" || delivery.SentAt != "2026-12-30T10:05:00Z" || delivery.Receipt != "saved" || delivery.BodyShown != reading.BodyShownUnknown {
		t.Fatalf("directed delivery record = %+v", delivery)
	}
	if delivery.Text != "定向：请优先核对排除项" || delivery.FirstSeenAt.IsZero() || !strings.Contains(delivery.Note, "不能证明正文已展示") {
		t.Fatalf("directed delivery body/note = %+v", delivery)
	}
	if afterCorrection.DeliveryState != reading.DeliveryStateRecorded || !strings.Contains(afterCorrection.DeliveryNote, "不推进游标") {
		t.Fatalf("delivery state/note = %q %q", afterCorrection.DeliveryState, afterCorrection.DeliveryNote)
	}
	if rawHasOther := strings.Contains(raw, "别人的定向消息"); rawHasOther {
		t.Fatalf("delivery of another recipient leaked:\n%s", raw)
	}

	if cursor := f.s.Store.NativeInboxCursor(recipient); cursor != "" {
		t.Fatalf("reading advanced the IOA cursor to %q", cursor)
	}
	if cursor := f.s.Store.NativeInboxCursor("pt_other"); cursor != "" {
		t.Fatalf("reading touched another participant's IOA cursor: %q", cursor)
	}
	built := f.s.buildNativeInbox(recipient)
	if built.ReadErr != nil || built.MessagesShown != 1 || !strings.Contains(built.Section, "定向：请优先核对排除项") {
		t.Fatalf("existing native inbox delivery changed: %+v", built)
	}
	if cursor := f.s.Store.NativeInboxCursor(recipient); cursor != "" {
		t.Fatalf("reading the existing inbox section advanced the cursor before the delivery path: %q", cursor)
	}

	stub.add(recipient, NativeMessage{IOAMessageID: "m-2", EventID: "evt-2", From: collab.CommanderID, To: recipient, Kind: "instruction", Text: "指令更新：按新范围核对", CreatedAt: "2026-12-30T10:07:00Z", Status: "saved"})
	code, twoMessages, raw := readingViewCall(t, f.s, http.MethodGet, sessionPath, nil)
	if code != http.StatusOK || len(twoMessages.Deliveries) != 2 {
		t.Fatalf("deliveries after second message = %d %d %s", code, len(twoMessages.Deliveries), raw)
	}
	if twoMessages.Deliveries[0].MessageID != "evt-1" || twoMessages.Deliveries[1].MessageID != "evt-2" || twoMessages.Deliveries[1].Order != 2 || twoMessages.Deliveries[1].Kind != "instruction" {
		t.Fatalf("delivery order after second message = %+v", twoMessages.Deliveries)
	}
	if strings.Contains(raw, "别人的定向消息") {
		t.Fatalf("other recipient message leaked on refresh:\n%s", raw)
	}

	code, judgments, raw := readingViewCall(t, f.s, http.MethodPost, sessionPath+"/reveal", map[string]any{"view": "judgments"})
	if code != http.StatusOK {
		t.Fatalf("reveal judgments = %d %s", code, raw)
	}
	oldMat, okOld := readingMaterialByID(judgments, "judgment:fact:"+fact.ID+"@v1")
	newMat, okNew := readingMaterialByID(judgments, "judgment:fact:"+fact.ID+"@v2")
	if !okOld || !okNew {
		t.Fatalf("judgment versions not both visible: old=%v new=%v", okOld, okNew)
	}
	if oldMat.State != reading.StateSuperseded || oldMat.Text != "已有判断 v1：范围是 10.20.0.0/24" || oldMat.StateNote == "" {
		t.Fatalf("superseded judgment = %+v", oldMat)
	}
	if newMat.State != reading.StateVisible || newMat.Text != "更正后判断 v2：范围是 10.20.0.0/24，排除 10.20.0.7" {
		t.Fatalf("current judgment = %+v", newMat)
	}
	if len(judgments.Displays) <= baselineDisplays+1 {
		t.Fatalf("judgment reveal did not record displays: %d", len(judgments.Displays))
	}
	correctionSeq := 0
	for _, d := range judgments.Displays {
		if d.Category == reading.CategoryCorrection && d.Version == "claim v2" {
			correctionSeq = d.Seq
		}
	}
	if correctionSeq == 0 {
		t.Fatalf("correction missing from display log: %+v", judgments.Displays)
	}
	for _, d := range judgments.Displays[baselineDisplays+1:] {
		if d.Seq <= baselineDisplays {
			t.Fatalf("new display inserted before existing order: %+v", d)
		}
	}
	if len(judgments.Selections) != 2 || judgments.Selections[0].View != reading.ViewOriginals || judgments.Selections[1].View != reading.ViewJudgments {
		t.Fatalf("selections = %+v", judgments.Selections)
	}

	if _, err := f.p.Store.WithdrawFact(fact.ID, "operator", "", "合成撤回：依据不足"); err != nil {
		t.Fatal(err)
	}
	code, withdrawn, raw := readingViewCall(t, f.s, http.MethodGet, sessionPath, nil)
	if code != http.StatusOK {
		t.Fatalf("GET after withdrawal = %d %s", code, raw)
	}
	corrections = readingMaterialsOf(withdrawn, reading.CategoryCorrection)
	if len(corrections) != 2 {
		t.Fatalf("corrections after withdrawal = %d, want 2: %s", len(corrections), raw)
	}
	withdrawCorr := corrections[1]
	if withdrawCorr.Version != "withdrawn" || withdrawCorr.State != reading.StateWithdrawn || withdrawCorr.Text != "" || !strings.Contains(withdrawCorr.StateNote, "已撤回") {
		t.Fatalf("withdrawal correction = %+v", withdrawCorr)
	}
	last = withdrawn.Displays[len(withdrawn.Displays)-1]
	if last.Category != reading.CategoryCorrection || last.Version != "withdrawn" {
		t.Fatalf("withdrawal display = %+v", last)
	}
	if !strings.Contains(raw, "已有判断 v1：范围是 10.20.0.0/24") || !strings.Contains(raw, "更正后判断 v2：范围是 10.20.0.0/24，排除 10.20.0.7") {
		t.Fatalf("displayed history was erased after withdrawal:\n%s", raw)
	}
	withdrawnV2, _ := readingMaterialByID(withdrawn, "judgment:fact:"+fact.ID+"@v2")
	if withdrawnV2.State != reading.StateWithdrawn || withdrawnV2.Text != "更正后判断 v2：范围是 10.20.0.0/24，排除 10.20.0.7" {
		t.Fatalf("withdrawn current judgment should keep history and be marked withdrawn: %+v", withdrawnV2)
	}

	code, back, raw := readingViewCall(t, f.s, http.MethodPost, sessionPath+"/reveal", map[string]any{"view": "originals"})
	if code != http.StatusOK {
		t.Fatalf("switch back = %d %s", code, raw)
	}
	if len(readingMaterialsOf(back, reading.CategoryCorrection)) != 2 {
		t.Fatalf("originals view hid corrections after switching back:\n%s", raw)
	}
	if _, ok := readingMaterialByID(back, "judgment:fact:"+fact.ID+"@v2"); !ok {
		t.Fatalf("previously shown judgment disappeared after switching back:\n%s", raw)
	}
	if len(back.Displays) != len(withdrawn.Displays) {
		t.Fatalf("switching back rewrote display history: %d -> %d", len(withdrawn.Displays), len(back.Displays))
	}

	section, err := f.s.buildNativeInboxSection(recipient, "run_e1")
	if err != nil {
		t.Fatalf("existing inbox section: %v", err)
	}
	if !strings.Contains(section, "定向：请优先核对排除项") || !strings.Contains(section, "指令更新：按新范围核对") {
		t.Fatalf("existing delivery section lost directed messages:\n%s", section)
	}
	if got := f.s.Store.NativeInboxCursor(recipient); got != "m-2" {
		t.Fatalf("existing delivery path cursor = %q, want m-2", got)
	}

	restarted := New(f.p.Store, nodeExec{}, f.p.Dir, f.p.CaseDir)
	restarted.Project = f.p
	restarted.NativeInbox = stub.inbox
	code, persisted, raw := readingViewCall(t, restarted, http.MethodGet, sessionPath, nil)
	if code != http.StatusOK || persisted.Session.ID != created.Session.ID {
		t.Fatalf("GET after restart = %d %s", code, raw)
	}
	if len(persisted.Displays) != len(back.Displays) || len(persisted.Deliveries) != 2 || len(readingMaterialsOf(persisted, reading.CategoryCorrection)) != 2 {
		t.Fatalf("restart lost reading history: displays=%d deliveries=%d corrections=%d", len(persisted.Displays), len(persisted.Deliveries), len(readingMaterialsOf(persisted, reading.CategoryCorrection)))
	}
	if !strings.Contains(raw, "已有判断 v1：范围是 10.20.0.0/24") {
		t.Fatalf("restart erased displayed judgment history:\n%s", raw)
	}
}

func TestReadingE2SharedOriginalOnceAndDivergentJudgmentsKept(t *testing.T) {
	f := newReadingAPIFixture(t)
	shared := f.evidence(t, "in_e2_src", "samples.txt", "原件：清单只列出两个样本（甲、乙），未给出总量。")
	fa := f.fact(t, "a", "判断甲", "结论：本期所有条目都已核对", []string{shared.ID})
	fb := f.fact(t, "b", "判断乙", "结论：原件只列出两个样本，总量未知", []string{shared.ID})
	fc := f.fact(t, "c", "判断丙", "结论：无法判断总量（样本只有甲、乙）", []string{shared.ID})
	in := f.intent(t, "汇总样本判断（E2）", []string{fa.ID, fb.ID, fc.ID})

	code, view, raw := readingViewCall(t, f.s, http.MethodPost, "/api/reading/sessions", map[string]any{"intent_id": in.ID, "view": "judgments"})
	if code != http.StatusCreated || view.View != "judgments" {
		t.Fatalf("create E2 session = %d view=%q body=%s", code, view.View, raw)
	}
	originals := readingMaterialsOf(view, reading.CategoryOriginal)
	judgments := readingMaterialsOf(view, reading.CategoryJudgment)
	if len(originals) != 1 || originals[0].ID != "original:"+shared.ID {
		t.Fatalf("shared original must be listed once: originals=%d %+v", len(originals), originals)
	}
	if originals[0].State != reading.StateVisible || originals[0].Text != "原件：清单只列出两个样本（甲、乙），未给出总量。" {
		t.Fatalf("shared original content = %+v", originals[0])
	}
	if len(judgments) != 3 {
		t.Fatalf("judgments = %d, want 3 separate judgments", len(judgments))
	}
	if len(view.JudgmentGroups) != 3 {
		t.Fatalf("judgment groups = %d, want one per author: %+v", len(view.JudgmentGroups), view.JudgmentGroups)
	}
	wantAuthors := []string{collab.ParticipantID(fa.IntentID), collab.ParticipantID(fb.IntentID), collab.ParticipantID(fc.IntentID)}
	gotAuthors := map[string]bool{}
	wantTexts := map[string]bool{
		"结论：本期所有条目都已核对":      true,
		"结论：原件只列出两个样本，总量未知":  true,
		"结论：无法判断总量（样本只有甲、乙）": true,
	}
	for i, g := range view.JudgmentGroups {
		if g.Author != wantAuthors[i] || len(g.Judgments) != 1 {
			t.Fatalf("group[%d] = %+v, want author %s with one judgment", i, g, wantAuthors[i])
		}
		gotAuthors[g.Author] = true
		for _, j := range g.Judgments {
			if !wantTexts[j.Text] {
				t.Fatalf("unexpected/merged judgment text: %q", j.Text)
			}
		}
	}
	if len(gotAuthors) != 3 {
		t.Fatalf("authors are not kept separate: %v", gotAuthors)
	}
	for _, j := range judgments {
		if j.Author == "" || j.Author == "未记录" {
			t.Fatalf("judgment author unknown despite recorded runs: %+v", j)
		}
		if j.FactID != fa.ID && j.FactID != fb.ID && j.FactID != fc.ID {
			t.Fatalf("unexpected judgment fact id: %+v", j)
		}
	}
	if len(view.SharedOriginals) != 1 {
		t.Fatalf("shared_originals = %+v, want exactly one", view.SharedOriginals)
	}
	sharedView := view.SharedOriginals[0]
	if sharedView.MaterialID != "original:"+shared.ID || sharedView.CitationCount != 3 || len(sharedView.CitedBy) != 3 || len(sharedView.CitedFacts) != 3 {
		t.Fatalf("shared original summary = %+v", sharedView)
	}
	if !strings.Contains(sharedView.CitationNote, "不代表可信度") || !strings.Contains(sharedView.CitationNote, "不能按引用次数换算可信度") {
		t.Fatalf("citation note = %q", sharedView.CitationNote)
	}
	originalDisplays := 0
	for _, d := range view.Displays {
		if d.Category == reading.CategoryOriginal && d.MaterialID == "original:"+shared.ID {
			originalDisplays++
		}
	}
	if originalDisplays != 1 {
		t.Fatalf("shared original displayed %d times, want once", originalDisplays)
	}
	if strings.Contains(raw, `"credibility"`) || strings.Contains(raw, `"confidence_score"`) || strings.Contains(raw, `"trust_score"`) || strings.Contains(raw, `"citation_score"`) {
		t.Fatalf("response derived a credibility score from citations:\n%s", raw)
	}

	code, _, raw = readingViewCall(t, f.s, http.MethodGet, "/api/reading/materials?fact="+fa.ID, nil)
	if code != http.StatusOK {
		t.Fatalf("GET materials = %d %s", code, raw)
	}
	var inspected struct {
		Facts           []string                 `json:"facts"`
		Materials       []reading.MaterialView   `json:"materials"`
		JudgmentGroups  []reading.JudgmentGroup  `json:"judgment_groups"`
		SharedOriginals []reading.SharedOriginal `json:"shared_originals"`
		Note            string                   `json:"note"`
	}
	if err := json.Unmarshal([]byte(raw), &inspected); err != nil {
		t.Fatalf("decode materials: %v", err)
	}
	if len(inspected.Facts) != 3 || len(inspected.SharedOriginals) != 1 || len(inspected.JudgmentGroups) != 3 {
		t.Fatalf("materials inspection = facts=%v groups=%d shared=%d", inspected.Facts, len(inspected.JudgmentGroups), len(inspected.SharedOriginals))
	}
	origCount := 0
	for _, m := range inspected.Materials {
		if m.Category == reading.CategoryOriginal {
			origCount++
		}
	}
	if origCount != 1 {
		t.Fatalf("materials inspection lists shared original %d times, want 1", origCount)
	}
	if !strings.Contains(inspected.Note, "不合并") || !strings.Contains(raw, "结论：无法判断总量（样本只有甲、乙）") {
		t.Fatalf("materials inspection lost divergent judgment/note: %s", raw)
	}
	if code, _, _ := readingViewCall(t, f.s, http.MethodGet, "/api/reading/materials", nil); code != http.StatusBadRequest {
		t.Fatalf("materials without fact = %d, want 400", code)
	}
	if code, _, _ := readingViewCall(t, f.s, http.MethodGet, "/api/reading/materials?fact=f_missing", nil); code != http.StatusNotFound {
		t.Fatalf("materials for unknown fact = %d, want 404", code)
	}
}

func TestReadingE2ResumeWithoutHistoryMarksPriorDisplaysUnknown(t *testing.T) {
	f := newReadingAPIFixture(t)
	shared := f.evidence(t, "in_e2r_src", "samples.txt", "原件：清单只列出两个样本。")
	fa := f.fact(t, "a", "判断甲", "结论：本期所有条目都已核对", []string{shared.ID})
	fb := f.fact(t, "b", "判断乙", "结论：只列出两个样本，总量未知", []string{shared.ID})
	in := f.intent(t, "恢复会话（E2）", []string{fa.ID, fb.ID})

	code, resumed, raw := readingViewCall(t, f.s, http.MethodPost, "/api/reading/sessions", map[string]any{"intent_id": in.ID, "resume": true})
	if code != http.StatusCreated {
		t.Fatalf("create resumed session = %d %s", code, raw)
	}
	if !resumed.Session.HistoryMissing || resumed.Session.HistoryNote == "" || resumed.PriorDisplays != reading.PriorDisplaysUnknown {
		t.Fatalf("resumed session history = %+v prior=%q", resumed.Session, resumed.PriorDisplays)
	}
	if _, ok := readingUnknownKeys(resumed)["prior_displays"]; !ok {
		t.Fatalf("prior_displays unknown missing: %+v", resumed.Unknowns)
	} else if note := readingUnknownKeys(resumed)["prior_displays"]; !strings.Contains(note, "恢复") {
		t.Fatalf("prior_displays note = %q", note)
	}
	if resumed.BlindRead.Claimed || resumed.BlindRead.State != reading.BlindReadNotClaimed || resumed.FirstJudgmentState != reading.FirstJudgmentUnknown {
		t.Fatalf("resumed session claimed blind read/first judgment: %+v", resumed)
	}
	if len(resumed.Displays) != 0 || len(resumed.Materials) != 0 {
		t.Fatalf("resumed session must not invent prior displays or auto-show before an operation: displays=%d materials=%d", len(resumed.Displays), len(resumed.Materials))
	}
	sessionPath := "/api/reading/sessions/" + resumed.Session.ID

	code, originals, raw := readingViewCall(t, f.s, http.MethodPost, sessionPath+"/reveal", map[string]any{"view": "originals"})
	if code != http.StatusOK {
		t.Fatalf("resumed reveal originals = %d %s", code, raw)
	}
	if !originals.Session.HistoryMissing || originals.PriorDisplays != reading.PriorDisplaysUnknown {
		t.Fatalf("revealing new materials erased prior-display unknown: %+v", originals.Session)
	}
	if _, ok := readingUnknownKeys(originals)["prior_displays"]; !ok {
		t.Fatalf("prior_displays unknown dropped after reveal: %+v", originals.Unknowns)
	}
	if len(originals.Displays) != len(originals.Materials) || len(originals.Displays) == 0 {
		t.Fatalf("new displays not recorded in resumed session: displays=%d materials=%d", len(originals.Displays), len(originals.Materials))
	}
	for _, m := range originals.Materials {
		if m.ShownState != reading.ShownStateShown {
			t.Fatalf("material in current response not marked shown: %+v", m)
		}
	}
	if originals.BlindRead.Claimed {
		t.Fatalf("resumed reveal claimed blind read: %+v", originals.BlindRead)
	}

	code, judgments, raw := readingViewCall(t, f.s, http.MethodPost, sessionPath+"/reveal", map[string]any{"view": "judgments"})
	if code != http.StatusOK || len(readingMaterialsOf(judgments, reading.CategoryJudgment)) != 2 {
		t.Fatalf("resumed reveal judgments = %d %s", code, raw)
	}
	if judgments.PriorDisplays != reading.PriorDisplaysUnknown || !judgments.Session.HistoryMissing {
		t.Fatalf("prior displays became known after expanding judgments: %+v", judgments.Session)
	}
	code, saved, raw := readingViewCall(t, f.s, http.MethodPost, sessionPath+"/judgment", map[string]any{"text": "恢复后初判：总量未知"})
	if code != http.StatusOK || saved.FirstJudgmentState != reading.FirstJudgmentSaved {
		t.Fatalf("save judgment in resumed session = %d %s", code, raw)
	}
	if saved.BlindRead.Claimed || saved.PriorDisplays != reading.PriorDisplaysUnknown || !saved.Session.HistoryMissing {
		t.Fatalf("saving a judgment made resumed session claim known history/blind read: %+v", saved)
	}
	if _, ok := readingUnknownKeys(saved)["prior_displays"]; !ok {
		t.Fatalf("prior_displays unknown dropped after saving judgment: %+v", saved.Unknowns)
	}

	restarted := New(f.p.Store, nodeExec{}, f.p.Dir, f.p.CaseDir)
	restarted.Project = f.p
	code, persisted, raw := readingViewCall(t, restarted, http.MethodGet, sessionPath, nil)
	if code != http.StatusOK || !persisted.Session.HistoryMissing || persisted.PriorDisplays != reading.PriorDisplaysUnknown {
		t.Fatalf("restart lost history-missing state: %d %s", code, raw)
	}
	if len(persisted.Displays) != len(saved.Displays) || len(persisted.SavedJudgments) != 1 {
		t.Fatalf("restart lost new displays/judgments: displays=%d judgments=%d", len(persisted.Displays), len(persisted.SavedJudgments))
	}
	if len(readingMaterialsOf(persisted, reading.CategoryJudgment)) != 2 || persisted.Session.HistoryMissing != true {
		t.Fatalf("restart response lost divergent judgments or history flag: %s", raw)
	}
}

func readingAuthedRequest(t *testing.T, s *Server, method, target string, body any, actor string, identity *collab.Identity, agentSurface bool) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	if agentSurface {
		s.registerAgent(mux)
	} else {
		s.Register(mux)
	}
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, target, &buf)
	req.Header.Set("Content-Type", "application/json")
	if actor != "" {
		req.Header.Set("X-Saker-Actor", actor)
	}
	if identity != nil {
		req = req.WithContext(WithIdentity(req.Context(), *identity))
	}
	if agentSurface {
		req = req.WithContext(WithAgentSurface(req.Context()))
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	return w
}

func TestReadingOperatorOnlyAndTrialSwitch(t *testing.T) {
	f := newReadingAPIFixture(t)
	ev := f.evidence(t, "in_auth_src", "scope.txt", "原件")
	fact := f.fact(t, "auth", "判断", "摘要", []string{ev.ID})
	in := f.intent(t, "权限测试", []string{fact.ID})

	if rec := readingAuthedRequest(t, f.s, http.MethodGet, "/api/reading/status", nil, "", nil, false); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"enabled":true`) {
		t.Fatalf("operator status = %d %s", rec.Code, rec.Body.String())
	}
	participant := collab.Identity{ParticipantID: "pt_reader", RunID: "r_reader", IntentID: in.ID}
	for _, path := range []string{"/api/reading/status", "/api/reading/sessions", "/api/reading/sessions/rd_missing01", "/api/reading/materials?fact=" + fact.ID} {
		method := http.MethodGet
		if path == "/api/reading/sessions" {
			method = http.MethodPost
		}
		if rec := readingAuthedRequest(t, f.s, method, path, map[string]any{}, "", &participant, false); rec.Code != http.StatusNotFound {
			t.Fatalf("participant %s %s = %d, want 404", method, path, rec.Code)
		}
		if rec := readingAuthedRequest(t, f.s, method, path, map[string]any{}, collab.CommanderID, nil, false); rec.Code != http.StatusNotFound {
			t.Fatalf("commander actor %s %s = %d, want 404", method, path, rec.Code)
		}
	}
	if rec := readingAuthedRequest(t, f.s, http.MethodGet, "/api/reading/materials?fact="+fact.ID, nil, "", &participant, true); rec.Code != http.StatusNotFound {
		t.Fatalf("agent surface reading materials = %d, want 404", rec.Code)
	}
	if rec := readingAuthedRequest(t, f.s, http.MethodPost, "/api/reading/sessions", map[string]any{"intent_id": in.ID}, "", &participant, true); rec.Code != http.StatusNotFound {
		t.Fatalf("agent surface reading session = %d, want 404", rec.Code)
	}
	entries, err := os.ReadDir(filepath.Join(f.p.Dir, "reading", "sessions"))
	if err == nil && len(entries) != 0 {
		t.Fatalf("rejected requests created reading session files: %v", entries)
	}

	if rec := readingAuthedRequest(t, f.s, http.MethodGet, "/api/documents", nil, "", nil, false); rec.Code != http.StatusOK {
		t.Fatalf("documents route = %d", rec.Code)
	}
	if rec := readingAuthedRequest(t, f.s, http.MethodGet, "/api/instructions", nil, "", nil, false); rec.Code != http.StatusOK {
		t.Fatalf("instructions route = %d", rec.Code)
	}

	t.Setenv("SAKER_READING_TRIAL", "0")
	if rec := readingAuthedRequest(t, f.s, http.MethodGet, "/api/reading/status", nil, "", nil, false); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"enabled":false`) {
		t.Fatalf("disabled status = %d %s", rec.Code, rec.Body.String())
	}
	if rec := readingAuthedRequest(t, f.s, http.MethodPost, "/api/reading/sessions", map[string]any{"intent_id": in.ID}, "", nil, false); rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "reading_trial_disabled") {
		t.Fatalf("disabled create = %d %s", rec.Code, rec.Body.String())
	}
	if rec := readingAuthedRequest(t, f.s, http.MethodGet, "/api/reading/sessions/rd_missing01", nil, "", nil, false); rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "reading_trial_disabled") {
		t.Fatalf("disabled get = %d %s", rec.Code, rec.Body.String())
	}
	if rec := readingAuthedRequest(t, f.s, http.MethodGet, "/api/reading/materials?fact="+fact.ID, nil, "", nil, false); rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "reading_trial_disabled") {
		t.Fatalf("disabled materials = %d %s", rec.Code, rec.Body.String())
	}
	if rec := readingAuthedRequest(t, f.s, http.MethodGet, "/api/documents", nil, "", nil, false); rec.Code != http.StatusOK {
		t.Fatalf("documents route with trial disabled = %d", rec.Code)
	}
}

func TestReadingValidationAndEvidenceBoundaries(t *testing.T) {
	f := newReadingAPIFixture(t)
	good := f.evidence(t, "in_bound_src", "good.txt", "可核对原件正文")
	tampered := f.evidence(t, "in_bound_src", "tampered.txt", "原始正文-不可泄露")
	tamperedAbs := filepath.Join(f.s.CaseRoot, filepath.FromSlash(tampered.URI))
	if err := os.WriteFile(tamperedAbs, []byte("篡改后的正文-不可泄露"), 0o644); err != nil {
		t.Fatal(err)
	}
	noDigestBody := "没有摘要的正文-不可泄露"
	noDigestAbs := filepath.Join(f.s.CaseRoot, filepath.FromSlash("in_bound_src/nodigest.txt"))
	if err := os.WriteFile(noDigestAbs, []byte(noDigestBody), 0o644); err != nil {
		t.Fatal(err)
	}
	noDigest2, err := f.p.Store.AddEvidence(model.Evidence{IntentID: "in_bound_src", URI: "in_bound_src/nodigest.txt", Name: "nodigest2.txt", Mime: "text/plain", Size: int64(len(noDigestBody))})
	if err != nil {
		t.Fatalf("add no-digest evidence: %v", err)
	}
	binary := f.evidence(t, "in_bound_src", "binary.bin", string([]byte{0x00, 0x01, 0x02, 0xff, 0xfe}))
	longBody := strings.Repeat("a", 70000) + "TAIL-END-不可泄露"
	longEv := f.evidence(t, "in_bound_src", "long.txt", longBody)
	outside := filepath.Join(filepath.Dir(f.s.CaseRoot), "outside-reading.txt")
	if err := os.WriteFile(outside, []byte("越界文件-不可泄露"), 0o644); err != nil {
		t.Fatal(err)
	}
	outsideEv, err := f.p.Store.AddEvidence(model.Evidence{IntentID: "in_bound_src", URI: "../outside-reading.txt", Name: "outside.txt", Mime: "text/plain"})
	if err != nil {
		t.Fatalf("add outside evidence: %v", err)
	}
	goodFact := f.fact(t, "bound", "正常原件", "正常摘要", []string{good.ID})
	tamperedFact := f.fact(t, "bound", "篡改原件", "摘要二", []string{tampered.ID})
	noDigestFact := f.fact(t, "bound", "无摘要原件", "摘要三", []string{noDigest2.ID})
	binaryFact := f.fact(t, "bound", "二进制原件", "摘要四", []string{binary.ID})
	longFact := f.fact(t, "bound", "长原件", "摘要五", []string{longEv.ID})
	outsideFact := f.fact(t, "bound", "越界原件", "摘要六", []string{outsideEv.ID})
	missingFact := f.fact(t, "bound", "缺失证据", "摘要七", nil)

	code, view, raw := readingViewCall(t, f.s, http.MethodPost, "/api/reading/sessions", map[string]any{
		"fact_ids": []string{goodFact.ID, tamperedFact.ID, noDigestFact.ID, binaryFact.ID, longFact.ID, outsideFact.ID, missingFact.ID},
		"view":     "originals",
	})
	if code != http.StatusCreated {
		t.Fatalf("create boundary session = %d %s", code, raw)
	}
	if strings.Contains(raw, "篡改后的正文-不可泄露") || strings.Contains(raw, "原始正文-不可泄露") || strings.Contains(raw, "没有摘要的正文-不可泄露") || strings.Contains(raw, "越界文件-不可泄露") || strings.Contains(raw, "TAIL-END-不可泄露") {
		t.Fatalf("response leaked content that must not be inlined:\n%s", raw)
	}
	byID := map[string]reading.MaterialView{}
	for _, m := range view.Materials {
		if m.Category == reading.CategoryOriginal {
			byID[m.ID] = m
		}
	}
	if m, ok := byID["original:"+good.ID]; !ok || m.State != reading.StateVisible || m.Text != "可核对原件正文" || !m.Verified || m.Truncated {
		t.Fatalf("good original = %+v %v", m, ok)
	}
	if m, ok := byID["original:"+tampered.ID]; !ok || m.State != reading.StateUnavailable || m.Text != "" || m.Verified || !strings.Contains(m.StateNote, "摘要不符") {
		t.Fatalf("tampered original = %+v %v", m, ok)
	}
	if m, ok := byID["original:"+noDigest2.ID]; !ok || m.State != reading.StateUnavailable || m.Text != "" || m.Verified || !strings.Contains(m.StateNote, "没有登记摘要") {
		t.Fatalf("no-digest original = %+v %v", m, ok)
	}
	if m, ok := byID["original:"+binary.ID]; !ok || m.State != reading.StateVisible || m.Text != "" || !m.Verified || !strings.Contains(m.StateNote, "二进制") {
		t.Fatalf("binary original = %+v %v", m, ok)
	}
	longMat, ok := byID["original:"+longEv.ID]
	if !ok || longMat.State != reading.StateVisible || !longMat.Truncated || len(longMat.Text) > readingMaxInlineEvidenceBytes || !strings.Contains(longMat.StateNote, "完整原件") {
		t.Fatalf("long original = ok=%v len=%d state=%s truncated=%v note=%q", ok, len(longMat.Text), longMat.State, longMat.Truncated, longMat.StateNote)
	}
	if m, ok := byID["original:"+outsideEv.ID]; !ok || m.State != reading.StateMissing || m.Text != "" || !strings.Contains(m.StateNote, "越界") {
		t.Fatalf("outside original = %+v %v", m, ok)
	}
	if m, ok := byID["original:gap:"+missingFact.ID]; !ok || m.State != reading.StateMissing || m.Text != "" || !strings.Contains(m.StateNote, "没有登记可读原件") {
		t.Fatalf("missing-evidence gap = %+v %v", m, ok)
	}

	if code, _, body := readingViewCall(t, f.s, http.MethodGet, "/api/reading/sessions/not-an-id", nil); code != http.StatusNotFound {
		t.Fatalf("invalid session id = %d %s", code, body)
	}
	if code, _, body := readingViewCall(t, f.s, http.MethodGet, "/api/reading/sessions/rd_missing01", nil); code != http.StatusNotFound || !strings.Contains(body, "reading_session_not_found") {
		t.Fatalf("missing session = %d %s", code, body)
	}
	if code, _, body := readingViewCall(t, f.s, http.MethodPost, "/api/reading/sessions", map[string]any{"intent_id": "in_missing"}); code != http.StatusNotFound || !strings.Contains(body, "reading_intent_not_found") {
		t.Fatalf("unknown intent = %d %s", code, body)
	}
	if code, _, body := readingViewCall(t, f.s, http.MethodPost, "/api/reading/sessions", map[string]any{"fact_ids": []string{"f_missing"}}); code != http.StatusBadRequest || !strings.Contains(body, "reading_fact_unknown") {
		t.Fatalf("unknown explicit fact = %d %s", code, body)
	}
	if code, _, body := readingViewCall(t, f.s, http.MethodPost, "/api/reading/sessions", map[string]any{"view": "blind"}); code != http.StatusBadRequest || !strings.Contains(body, "reading_view_invalid") {
		t.Fatalf("invalid view = %d %s", code, body)
	}
	sessionPath := "/api/reading/sessions/" + view.Session.ID
	if code, _, body := readingViewCall(t, f.s, http.MethodPost, sessionPath+"/reveal", map[string]any{"view": "sideways"}); code != http.StatusBadRequest || !strings.Contains(body, "reading_view_invalid") {
		t.Fatalf("invalid reveal view = %d %s", code, body)
	}
	if code, _, body := readingViewCall(t, f.s, http.MethodPost, sessionPath+"/reveal", map[string]any{"material_ids": []string{"not-a-material"}}); code != http.StatusBadRequest || !strings.Contains(body, "reading_material_not_found") {
		t.Fatalf("unknown reveal material = %d %s", code, body)
	}
	if code, _, body := readingViewCall(t, f.s, http.MethodPost, sessionPath+"/revise", map[string]any{"text": "改判", "reason": "理由"}); code != http.StatusConflict || !strings.Contains(body, "reading_judgment_missing") {
		t.Fatalf("revise without first = %d %s", code, body)
	}
}

func TestReadingRefreshKeepsDocWhenOnlyDocChanges(t *testing.T) {
	f := newReadingAPIFixture(t)
	ev := f.evidence(t, "in_live_doc_src", "scope.txt", "原件正文")
	fact := f.fact(t, "live-doc", "范围结论", "摘要保持不变", []string{ev.ID})
	if _, err := f.p.Store.UpdateFact(fact.ID, func(cur *model.Fact) { cur.Doc = "第一版详细正文" }); err != nil {
		t.Fatal(err)
	}
	fact, _ = f.p.Store.FactByID(fact.ID)
	code, created, raw := readingViewCall(t, f.s, http.MethodPost, "/api/reading/sessions", map[string]any{"fact_ids": []string{fact.ID}, "view": "judgments"})
	if code != http.StatusCreated {
		t.Fatalf("create session = %d %s", code, raw)
	}
	initial, ok := readingMaterialByID(created, fmt.Sprintf("judgment:fact:%s@v%d", fact.ID, fact.ClaimVersion))
	if !ok || initial.Text != "摘要保持不变\n\n第一版详细正文" {
		t.Fatalf("initial judgment = %+v ok=%v, want summary + first doc", initial, ok)
	}

	firstVersion := fact.ClaimVersion
	if _, err := f.p.Store.UpdateFact(fact.ID, func(cur *model.Fact) { cur.Doc = "第二版详细正文" }); err != nil {
		t.Fatal(err)
	}
	fact, _ = f.p.Store.FactByID(fact.ID)
	if fact.ClaimVersion != firstVersion+1 {
		t.Fatalf("doc-only correction claim = v%d, want v%d", fact.ClaimVersion, firstVersion+1)
	}
	sessionPath := "/api/reading/sessions/" + created.Session.ID
	code, after, raw := readingViewCall(t, f.s, http.MethodGet, sessionPath, nil)
	if code != http.StatusOK {
		t.Fatalf("get after doc correction = %d %s", code, raw)
	}
	want := "摘要保持不变\n\n第二版详细正文"
	current, ok := readingMaterialByID(after, fmt.Sprintf("judgment:fact:%s@v%d", fact.ID, fact.ClaimVersion))
	if !ok || current.Text != want {
		t.Fatalf("current judgment = %+v ok=%v, want %q", current, ok, want)
	}
	corrections := readingMaterialsOf(after, reading.CategoryCorrection)
	if len(corrections) != 1 || corrections[0].Version != fmt.Sprintf("claim v%d", fact.ClaimVersion) || corrections[0].Text != want {
		t.Fatalf("correction after doc-only change = %+v, want text %q", corrections, want)
	}
}

func TestReadingSharedDigestShowsWorstEvidenceStateIndependentOfOrder(t *testing.T) {
	for _, badKind := range []string{"missing", "tampered"} {
		t.Run(badKind, func(t *testing.T) {
			f := newReadingAPIFixture(t)
			good := f.evidence(t, "in_shared_state_src", "good.txt", "同一份原件正文")
			badURI := "in_shared_state_src/bad.txt"
			if badKind == "tampered" {
				abs := filepath.Join(f.s.CaseRoot, filepath.FromSlash(badURI))
				if err := os.WriteFile(abs, []byte("被篡改的正文"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			bad, err := f.p.Store.AddEvidence(model.Evidence{
				IntentID: "in_shared_state_src", URI: badURI, Name: "bad.txt", Mime: "text/plain",
				Size: int64(len("同一份原件正文")), Digest: good.Digest,
			})
			if err != nil {
				t.Fatal(err)
			}
			goodFact := f.fact(t, "shared-good", "引用好副本", "摘要A", []string{good.ID})
			badFact := f.fact(t, "shared-bad", "引用坏副本", "摘要B", []string{bad.ID})
			wantState := reading.StateMissing
			if badKind == "tampered" {
				wantState = reading.StateUnavailable
			}
			byOrder := map[string]reading.MaterialView{}
			for _, order := range []string{"good-first", "bad-first"} {
				ids := []string{goodFact.ID, badFact.ID}
				if order == "bad-first" {
					ids = []string{badFact.ID, goodFact.ID}
				}
				code, view, raw := readingViewCall(t, f.s, http.MethodPost, "/api/reading/sessions", map[string]any{"fact_ids": ids, "view": "originals"})
				if code != http.StatusCreated {
					t.Fatalf("%s create session = %d %s", order, code, raw)
				}
				originals := readingMaterialsOf(view, reading.CategoryOriginal)
				if len(originals) != 1 {
					t.Fatalf("%s originals = %d, want merged single shared original: %+v", order, len(originals), originals)
				}
				m := originals[0]
				if m.ID != "original:"+bad.ID || m.State != wantState || m.Verified || m.Text != "" || m.StateNote == "" {
					t.Fatalf("%s shared original = %+v, want worst evidence %s state=%s with note", order, m, bad.ID, wantState)
				}
				if len(m.CitedFacts) != 2 {
					t.Fatalf("%s cited facts = %v, want both facts", order, m.CitedFacts)
				}
				byOrder[order] = m
			}
			first, second := byOrder["good-first"], byOrder["bad-first"]
			if first.ID != second.ID || first.State != second.State || first.StateNote != second.StateNote || first.Text != second.Text || first.Verified != second.Verified {
				t.Fatalf("shared original depends on fact order:\ngood-first=%+v\nbad-first=%+v", first, second)
			}
		})
	}
}

func TestReadingRepeatedGetDoesNotRewriteUnchangedSession(t *testing.T) {
	f := newReadingAPIFixture(t)
	ev := f.evidence(t, "in_noop_get_src", "scope.txt", "原件正文")
	fact := f.fact(t, "noop-get", "范围结论", "摘要", []string{ev.ID})
	in := f.intent(t, "重复读取", []string{fact.ID})
	code, created, raw := readingViewCall(t, f.s, http.MethodPost, "/api/reading/sessions", map[string]any{"intent_id": in.ID})
	if code != http.StatusCreated {
		t.Fatalf("create session = %d %s", code, raw)
	}
	sessionPath := "/api/reading/sessions/" + created.Session.ID
	code, revealed, raw := readingViewCall(t, f.s, http.MethodPost, sessionPath+"/reveal", map[string]any{"view": "originals"})
	if code != http.StatusOK {
		t.Fatalf("reveal originals = %d %s", code, raw)
	}
	path := filepath.Join(f.p.Dir, "reading", "sessions", created.Session.ID+".json")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var beforeSession reading.Session
	if err := json.Unmarshal(before, &beforeSession); err != nil {
		t.Fatal(err)
	}
	age := time.Now().Add(-time.Hour)
	if err := os.Chtimes(path, age, age); err != nil {
		t.Fatal(err)
	}

	code, again, raw := readingViewCall(t, f.s, http.MethodGet, sessionPath, nil)
	if code != http.StatusOK || len(again.Displays) != len(revealed.Displays) {
		t.Fatalf("repeated get = %d displays=%d body=%s", code, len(again.Displays), raw)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatalf("repeated get rewrote an unchanged session file:\nbefore=%s\nafter=%s", before, after)
	}
	var afterSession reading.Session
	if err := json.Unmarshal(after, &afterSession); err != nil {
		t.Fatal(err)
	}
	if !afterSession.UpdatedAt.Equal(beforeSession.UpdatedAt) {
		t.Fatalf("repeated get changed updated_at: %s -> %s", beforeSession.UpdatedAt, afterSession.UpdatedAt)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.ModTime().After(age.Add(time.Second)) {
		t.Fatalf("repeated get touched session file mtime: %s", info.ModTime())
	}

	code, judgments, raw := readingViewCall(t, f.s, http.MethodPost, sessionPath+"/reveal", map[string]any{"view": "judgments"})
	if code != http.StatusOK || len(judgments.Displays) <= len(revealed.Displays) {
		t.Fatalf("reveal judgments = %d displays=%d body=%s", code, len(judgments.Displays), raw)
	}
	changed, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(before, changed) {
		t.Fatalf("reveal with new displays did not rewrite the session file")
	}
	var changedSession reading.Session
	if err := json.Unmarshal(changed, &changedSession); err != nil {
		t.Fatal(err)
	}
	if !changedSession.UpdatedAt.After(beforeSession.UpdatedAt) {
		t.Fatalf("reveal with new displays did not advance updated_at: %s -> %s", beforeSession.UpdatedAt, changedSession.UpdatedAt)
	}
}
