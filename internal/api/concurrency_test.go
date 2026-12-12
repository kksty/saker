package api

// Facts carry a derived "which other directions were running when this landed"
// window. It is computed from run rows on read: nothing is stored, so the
// claim version and the ledger row do not move.

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func concAt(hour, minute int) time.Time {
	return time.Date(2026, 12, 1, hour, minute, 0, 0, time.UTC)
}

func concEnd(t time.Time) *time.Time { return &t }

type concurrentResponse struct {
	WindowFrom time.Time `json:"window_from"`
	WindowTo   time.Time `json:"window_to"`
	Intents    []struct {
		IntentID string `json:"intent_id"`
		Title    string `json:"title"`
	} `json:"intents"`
	Total int    `json:"total"`
	Note  string `json:"note"`
}

type factReadResponse struct {
	Fact       model.Fact          `json:"fact"`
	Concurrent *concurrentResponse `json:"concurrent_intents"`
}

func addRun(t *testing.T, st *store.Store, intentID string, start time.Time, finish *time.Time) model.Run {
	t.Helper()
	run, err := st.AddRun(model.Run{IntentID: intentID})
	if err != nil {
		t.Fatal(err)
	}
	run, err = st.UpdateRun(run.ID, func(r *model.Run) {
		r.StartedAt = start
		r.EndedAt = finish
	})
	if err != nil {
		t.Fatal(err)
	}
	return run
}

// One fact, five neighbouring runs: only the two overlapping ones are listed,
// in run-start order, with the fixed explanation.
func TestFactReadCarriesTheConcurrencyWindow(t *testing.T) {
	s, p := newBindingServer(t)
	a, err := p.Store.CreateIntent(model.Intent{Title: "甲"})
	if err != nil {
		t.Fatal(err)
	}
	var others []model.Intent
	for _, title := range []string{"乙", "丙", "丁", "戊"} {
		in, err := p.Store.CreateIntent(model.Intent{Title: title})
		if err != nil {
			t.Fatal(err)
		}
		others = append(others, in)
	}
	source := addRun(t, p.Store, a.ID, concAt(10, 0), concEnd(concAt(11, 0)))
	b := addRun(t, p.Store, others[0].ID, concAt(10, 20), concEnd(concAt(10, 40)))
	addRun(t, p.Store, others[1].ID, concAt(9, 0), concEnd(concAt(10, 0)))
	addRun(t, p.Store, others[2].ID, concAt(10, 31), concEnd(concAt(10, 50)))
	e := addRun(t, p.Store, others[3].ID, concAt(10, 25), nil)

	observed := concAt(10, 30)
	fact, err := p.Store.AddFact(model.Fact{
		IntentID: a.ID, Kind: "host", Title: "观察", SourceRunID: source.ID, ObservedAt: &observed,
	})
	if err != nil {
		t.Fatal(err)
	}
	before := p.Store.Snapshot()
	_, versionBefore, _ := p.Store.FactVersion(fact.ID)

	rec := call(t, s, http.MethodGet, "/api/facts/"+fact.ID, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("fact read = %d %s", rec.Code, rec.Body.String())
	}
	var out factReadResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Concurrent == nil {
		t.Fatal("derived window missing")
	}
	if !out.Concurrent.WindowFrom.Equal(concAt(10, 0)) || !out.Concurrent.WindowTo.Equal(concAt(10, 30)) {
		t.Fatalf("window = [%s, %s]", out.Concurrent.WindowFrom, out.Concurrent.WindowTo)
	}
	if out.Concurrent.Total != 2 || len(out.Concurrent.Intents) != 2 {
		t.Fatalf("concurrent = %+v", out.Concurrent)
	}
	if out.Concurrent.Intents[0].IntentID != b.IntentID || out.Concurrent.Intents[1].IntentID != e.IntentID {
		t.Fatalf("intents = %+v, want the 10:20 run then the 10:25 run", out.Concurrent.Intents)
	}
	if out.Concurrent.Intents[0].Title != "乙" {
		t.Fatalf("title = %q, want the current intent title", out.Concurrent.Intents[0].Title)
	}
	if out.Concurrent.Note != concurrentIntentsNote {
		t.Fatalf("note = %q", out.Concurrent.Note)
	}
	// The read is a derivation: the row and its version must not move.
	if _, versionAfter, _ := p.Store.FactVersion(fact.ID); versionAfter != versionBefore {
		t.Fatalf("read bumped the version: %d -> %d", versionBefore, versionAfter)
	}
	if after := p.Store.Snapshot(); !reflect.DeepEqual(before.Facts, after.Facts) {
		t.Fatal("the read changed the fact rows")
	}
}

// No declaring run is "cannot tell": the field is null, not an empty list.
func TestFactReadReportsNullWithoutADeclaringRun(t *testing.T) {
	s, p := newBindingServer(t)
	in, err := p.Store.CreateIntent(model.Intent{Title: "甲"})
	if err != nil {
		t.Fatal(err)
	}
	fact, err := p.Store.AddFact(model.Fact{IntentID: in.ID, Kind: "host", Title: "没有来源 run"})
	if err != nil {
		t.Fatal(err)
	}
	rec := call(t, s, http.MethodGet, "/api/facts/"+fact.ID, nil)
	var out factReadResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Concurrent != nil {
		t.Fatalf("concurrent = %+v, want null", out.Concurrent)
	}
}

// The participant face gets the same field.
func TestParticipantFactReadCarriesTheConcurrencyWindow(t *testing.T) {
	s, p := newBindingServer(t)
	s.Collab = collab.NewRegistry(time.Hour)
	a, err := p.Store.CreateIntent(model.Intent{Title: "甲"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.CreateIntent(model.Intent{Title: "乙"}); err != nil {
		t.Fatal(err)
	}
	source := addRun(t, p.Store, a.ID, concAt(10, 0), concEnd(concAt(11, 0)))
	addRun(t, p.Store, "in_b", concAt(10, 10), nil)
	observed := concAt(10, 30)
	fact, err := p.Store.AddFact(model.Fact{IntentID: a.ID, Kind: "host", Title: "观察", SourceRunID: source.ID, ObservedAt: &observed})
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.Collab.Issue(collab.Identity{
		ProjectID: p.ID, ParticipantID: collab.ParticipantID(a.ID), IntentID: a.ID, RunID: "r_a", Generation: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	rec := participantCall(t, s, id, http.MethodGet, "/api/facts/"+fact.ID, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("participant fact read = %d %s", rec.Code, rec.Body.String())
	}
	var out factReadResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Concurrent == nil || out.Concurrent.Total != 1 || out.Concurrent.Intents[0].IntentID != "in_b" {
		t.Fatalf("participant concurrent = %+v", out.Concurrent)
	}
}

// Readiness carries the same three answers per premise: derived with overlap,
// derived with none, and not derivable at all.
func TestReadinessPremisesCarryTheConcurrencyWindow(t *testing.T) {
	s, p := newBindingServer(t)
	a, err := p.Store.CreateIntent(model.Intent{Title: "甲"})
	if err != nil {
		t.Fatal(err)
	}
	// Premises come from another direction (a fact cannot be mounted back onto
	// the intent that declared it) and the neighbour is a third one.
	b, err := p.Store.CreateIntent(model.Intent{Title: "乙"})
	if err != nil {
		t.Fatal(err)
	}
	c, err := p.Store.CreateIntent(model.Intent{Title: "丙"})
	if err != nil {
		t.Fatal(err)
	}
	source := addRun(t, p.Store, b.ID, concAt(10, 0), concEnd(concAt(11, 0)))
	addRun(t, p.Store, c.ID, concAt(10, 10), concEnd(concAt(10, 40)))
	observed := concAt(10, 30)
	withOverlap, err := p.Store.AddFact(model.Fact{IntentID: b.ID, Kind: "host", Title: "有重叠", SourceRunID: source.ID, ObservedAt: &observed})
	if err != nil {
		t.Fatal(err)
	}
	lonely := addRun(t, p.Store, b.ID, concAt(12, 0), concEnd(concAt(13, 0)))
	observedLate := concAt(12, 30)
	withoutOverlap, err := p.Store.AddFact(model.Fact{IntentID: b.ID, Kind: "host", Title: "无重叠", SourceRunID: lonely.ID, ObservedAt: &observedLate})
	if err != nil {
		t.Fatal(err)
	}
	underivable, err := p.Store.AddFact(model.Fact{IntentID: b.ID, Kind: "host", Title: "无来源"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.UpdateIntent(a.ID, func(i *model.Intent) {
		i.FromFactIDs = []string{withOverlap.ID, withoutOverlap.ID, underivable.ID}
	}); err != nil {
		t.Fatal(err)
	}
	rec := call(t, s, http.MethodGet, "/api/intents/"+a.ID+"/readiness", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("readiness = %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Premises []struct {
			ID                string              `json:"id"`
			ConcurrentIntents *concurrentResponse `json:"concurrent_intents"`
		} `json:"premises"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Premises) != 3 {
		t.Fatalf("premises = %d", len(out.Premises))
	}
	byID := map[string]*concurrentResponse{}
	for _, row := range out.Premises {
		byID[row.ID] = row.ConcurrentIntents
	}
	if got := byID[withOverlap.ID]; got == nil || got.Total != 1 || got.Intents[0].IntentID != c.ID {
		t.Fatalf("overlapping premise = %+v", got)
	}
	if got := byID[withoutOverlap.ID]; got == nil || got.Total != 0 || len(got.Intents) != 0 {
		t.Fatalf("premise with no neighbour = %+v", got)
	}
	if got := byID[underivable.ID]; got != nil {
		t.Fatalf("premise without a run = %+v, want null", got)
	}
}

// The task book gets one line only when there is something to list; a zero or
// underivable window adds nothing.
func TestPromptRendersTheConcurrencyLine(t *testing.T) {
	observed := concAt(10, 30)
	base := store.DB{
		Intents: []model.Intent{
			{ID: "in_a", Title: "甲"},
			{ID: "in_b", Title: "乙"},
		},
		Runs: []model.Run{
			{ID: "a1", IntentID: "in_a", StartedAt: concAt(10, 0), EndedAt: concEnd(concAt(11, 0))},
			{ID: "b1", IntentID: "in_b", StartedAt: concAt(10, 10)},
		},
	}
	in := model.Intent{ID: "in_a", Title: "甲", Description: "d", FromFactIDs: []string{"f"}}
	withOverlap := base
	withOverlap.Facts = []model.Fact{{ID: "f", IntentID: "in_a", Kind: "host", Title: "观察", Summary: "s", SourceRunID: "a1", ObservedAt: &observed}}
	prompt := BuildPrompt(withOverlap, in, "", "", "", 0, false)
	const want = "落账时同时在跑的其他意图：in_b《乙》；只是时间重叠，不说明它们互相影响。"
	if !strings.Contains(prompt, want) {
		t.Fatalf("task book missing %q:\n%s", want, prompt)
	}

	empty := base
	empty.Runs = []model.Run{{ID: "a1", IntentID: "in_a", StartedAt: concAt(10, 0), EndedAt: concEnd(concAt(11, 0))}}
	empty.Intents = []model.Intent{{ID: "in_a", Title: "甲"}}
	empty.Facts = []model.Fact{{ID: "f", IntentID: "in_a", Kind: "host", Title: "观察", Summary: "s", SourceRunID: "a1", ObservedAt: &observed}}
	if got := BuildPrompt(empty, in, "", "", "", 0, false); strings.Contains(got, "落账时同时在跑") {
		t.Fatalf("task book printed an empty concurrency line:\n%s", got)
	}
	underivable := base
	underivable.Facts = []model.Fact{{ID: "f", IntentID: "in_a", Kind: "host", Title: "观察", Summary: "s", ObservedAt: &observed}}
	if got := BuildPrompt(underivable, in, "", "", "", 0, false); strings.Contains(got, "落账时同时在跑") {
		t.Fatalf("task book printed a line without a declaring run:\n%s", got)
	}
}

// Eight neighbours: the rendered line lists six and names the real count.
func TestPromptNamesTheTruncatedConcurrencyList(t *testing.T) {
	observed := concAt(10, 30)
	db := store.DB{
		Intents: []model.Intent{{ID: "in_a", Title: "甲"}},
		Runs: []model.Run{
			{ID: "a1", IntentID: "in_a", StartedAt: concAt(10, 0), EndedAt: concEnd(concAt(11, 0))},
		},
	}
	for i := 0; i < 8; i++ {
		id := "in_" + string(rune('b'+i))
		db.Intents = append(db.Intents, model.Intent{ID: id, Title: id})
		db.Runs = append(db.Runs, model.Run{ID: "r" + id, IntentID: id, StartedAt: concAt(10, 1+i)})
	}
	db.Facts = []model.Fact{{ID: "f", IntentID: "in_a", Kind: "host", Title: "观察", Summary: "s", SourceRunID: "a1", ObservedAt: &observed}}
	in := model.Intent{ID: "in_a", Title: "甲", Description: "d", FromFactIDs: []string{"f"}}
	prompt := BuildPrompt(db, in, "", "", "", 0, false)
	const want = "落账时同时在跑的其他意图：共 8 条，先列 in_b《in_b》、in_c《in_c》，完整名单见 `GET /api/facts/f`；只是时间重叠，不说明它们互相影响。"
	if !strings.Contains(prompt, want) {
		t.Fatalf("task book does not carry the short form with the full count:\n%s", prompt)
	}
	for _, id := range []string{"in_d", "in_e", "in_f", "in_g", "in_h", "in_i"} {
		if strings.Contains(prompt, id+"《") {
			t.Fatalf("intent %s was listed beyond the first two:\n%s", id, prompt)
		}
	}
}

// Two neighbours still fit on one line with both names; the pointer to the full
// list starts at the third.
func TestPromptNamesTwoConcurrentIntents(t *testing.T) {
	observed := concAt(10, 30)
	db := store.DB{
		Intents: []model.Intent{
			{ID: "in_a", Title: "甲"},
			{ID: "in_b", Title: "乙"},
			{ID: "in_c", Title: "丙"},
		},
		Runs: []model.Run{
			{ID: "a1", IntentID: "in_a", StartedAt: concAt(10, 0), EndedAt: concEnd(concAt(11, 0))},
			{ID: "b1", IntentID: "in_b", StartedAt: concAt(10, 10)},
			{ID: "c1", IntentID: "in_c", StartedAt: concAt(10, 20)},
		},
		Facts: []model.Fact{{ID: "f", IntentID: "in_a", Kind: "host", Title: "观察", Summary: "s", SourceRunID: "a1", ObservedAt: &observed}},
	}
	in := model.Intent{ID: "in_a", Title: "甲", Description: "d", FromFactIDs: []string{"f"}}
	prompt := BuildPrompt(db, in, "", "", "", 0, false)
	want := "落账时同时在跑的其他意图：in_b《乙》、in_c《丙》；只是时间重叠，不说明它们互相影响。"
	if !strings.Contains(prompt, want) {
		t.Fatalf("two-neighbour line missing:\n%s", prompt)
	}
}

// Support runs that overlap the window are not directions: the read reports no
// neighbours and the task book prints no line, even with the commander round in
// the ledger.
func TestFactReadIgnoresSupportRuns(t *testing.T) {
	s, p := newBindingServer(t)
	a, err := p.Store.CreateIntent(model.Intent{Title: "甲"})
	if err != nil {
		t.Fatal(err)
	}
	source := addRun(t, p.Store, a.ID, concAt(10, 0), concEnd(concAt(11, 0)))
	addRun(t, p.Store, "", concAt(10, 0), concEnd(concAt(10, 40)))
	observed := concAt(10, 30)
	fact, err := p.Store.AddFact(model.Fact{
		IntentID: a.ID, Kind: "host", Title: "观察", SourceRunID: source.ID, ObservedAt: &observed,
	})
	if err != nil {
		t.Fatal(err)
	}
	rec := call(t, s, http.MethodGet, "/api/facts/"+fact.ID, nil)
	var out factReadResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Concurrent == nil || out.Concurrent.Total != 0 || len(out.Concurrent.Intents) != 0 {
		t.Fatalf("a support run produced neighbours: %+v", out.Concurrent)
	}
	in := model.Intent{ID: a.ID, Title: "甲", Description: "d", FromFactIDs: []string{fact.ID}}
	prompt := BuildPrompt(p.Store.Snapshot(), in, "", "", "", 0, false)
	if strings.Contains(prompt, "落账时同时在跑") {
		t.Fatalf("task book printed a line from support runs:\n%s", prompt)
	}
}

// The participant face's readiness carries the same window.
func TestParticipantReadinessCarriesTheConcurrencyWindow(t *testing.T) {
	s, p := newBindingServer(t)
	s.Collab = collab.NewRegistry(time.Hour)
	a, err := p.Store.CreateIntent(model.Intent{Title: "甲"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := p.Store.CreateIntent(model.Intent{Title: "乙"})
	if err != nil {
		t.Fatal(err)
	}
	c, err := p.Store.CreateIntent(model.Intent{Title: "丙"})
	if err != nil {
		t.Fatal(err)
	}
	source := addRun(t, p.Store, b.ID, concAt(10, 0), concEnd(concAt(11, 0)))
	addRun(t, p.Store, c.ID, concAt(10, 10), nil)
	observed := concAt(10, 30)
	fact, err := p.Store.AddFact(model.Fact{IntentID: b.ID, Kind: "host", Title: "观察", SourceRunID: source.ID, ObservedAt: &observed})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.UpdateIntent(a.ID, func(i *model.Intent) { i.FromFactIDs = []string{fact.ID} }); err != nil {
		t.Fatal(err)
	}
	id, err := s.Collab.Issue(collab.Identity{
		ProjectID: p.ID, ParticipantID: collab.ParticipantID(a.ID), IntentID: a.ID, RunID: "r_a", Generation: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	rec := participantCall(t, s, id, http.MethodGet, "/api/intents/"+a.ID+"/readiness", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("participant readiness = %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Premises []struct {
			ConcurrentIntents *concurrentResponse `json:"concurrent_intents"`
		} `json:"premises"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Premises) != 1 || out.Premises[0].ConcurrentIntents == nil ||
		out.Premises[0].ConcurrentIntents.Total != 1 ||
		out.Premises[0].ConcurrentIntents.Intents[0].IntentID != c.ID {
		t.Fatalf("participant premise window = %+v", out.Premises)
	}
}

// A row the session face withholds is a placeholder: it has no readable
// observation, so the window is unknown, not a derived list.
func TestParticipantFactReadHidesTheWindowForAWithheldRow(t *testing.T) {
	s, p := newBindingServer(t)
	s.Collab = collab.NewRegistry(time.Hour)
	a, err := p.Store.CreateIntent(model.Intent{Title: "甲"})
	if err != nil {
		t.Fatal(err)
	}
	source := addRun(t, p.Store, a.ID, concAt(10, 0), concEnd(concAt(11, 0)))
	observed := concAt(10, 30)
	fact, err := p.Store.AddFact(model.Fact{IntentID: a.ID, Kind: "host", Title: "观察", SourceRunID: source.ID, ObservedAt: &observed})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.WithdrawFact(fact.ID, collab.ParticipantID(a.ID), source.ID, "断言不成立"); err != nil {
		t.Fatal(err)
	}
	id, err := s.Collab.Issue(collab.Identity{
		ProjectID: p.ID, ParticipantID: collab.ParticipantID(a.ID), IntentID: a.ID, RunID: "r_a", Generation: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	rec := participantCall(t, s, id, http.MethodGet, "/api/facts/"+fact.ID, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("participant fact read = %d %s", rec.Code, rec.Body.String())
	}
	var out factReadResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Concurrent != nil {
		t.Fatalf("withheld row carried a window: %+v", out.Concurrent)
	}
}

// The single-fact read keeps six listed and the real total, like readiness.
func TestFactReadCapsTheListAndKeepsTheTotal(t *testing.T) {
	s, p := newBindingServer(t)
	a, err := p.Store.CreateIntent(model.Intent{Title: "甲"})
	if err != nil {
		t.Fatal(err)
	}
	source := addRun(t, p.Store, a.ID, concAt(10, 0), concEnd(concAt(11, 0)))
	for i := 0; i < 8; i++ {
		id := "in_" + string(rune('b'+i))
		if _, err := p.Store.CreateIntent(model.Intent{Title: id}); err != nil {
			t.Fatal(err)
		}
		addRun(t, p.Store, id, concAt(10, 1+i), nil)
	}
	observed := concAt(10, 30)
	fact, err := p.Store.AddFact(model.Fact{IntentID: a.ID, Kind: "host", Title: "观察", SourceRunID: source.ID, ObservedAt: &observed})
	if err != nil {
		t.Fatal(err)
	}
	rec := call(t, s, http.MethodGet, "/api/facts/"+fact.ID, nil)
	var out factReadResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Concurrent.Total != 8 || len(out.Concurrent.Intents) != 6 {
		t.Fatalf("listed=%d total=%d, want 6/8", len(out.Concurrent.Intents), out.Concurrent.Total)
	}
}

// A long or multi-line neighbour title stays inside the one-line label.
func TestPromptKeepsConcurrentTitlesToOneClippedLine(t *testing.T) {
	observed := concAt(10, 30)
	title := "长标题" + strings.Repeat("细", 60) + "\n后半行"
	db := store.DB{
		Intents: []model.Intent{
			{ID: "in_a", Title: "甲"},
			{ID: "in_b", Title: title},
		},
		Runs: []model.Run{
			{ID: "a1", IntentID: "in_a", StartedAt: concAt(10, 0), EndedAt: concEnd(concAt(11, 0))},
			{ID: "b1", IntentID: "in_b", StartedAt: concAt(10, 10)},
		},
		Facts: []model.Fact{{ID: "f", IntentID: "in_a", Kind: "host", Title: "观察", Summary: "s", SourceRunID: "a1", ObservedAt: &observed}},
	}
	in := model.Intent{ID: "in_a", Title: "甲", Description: "d", FromFactIDs: []string{"f"}}
	prompt := BuildPrompt(db, in, "", "", "", 0, false)
	head := "落账时同时在跑的其他意图：in_b《"
	at := strings.Index(prompt, head)
	if at < 0 {
		t.Fatalf("concurrency line missing:\n%s", prompt)
	}
	rest := prompt[at+len(head):]
	end := strings.Index(rest, "》；")
	if end < 0 {
		t.Fatalf("concurrency title is not closed on one line:\n%s", prompt)
	}
	shown := rest[:end]
	if strings.Contains(shown, "\n") || strings.Contains(shown, "后半行") {
		t.Fatalf("title kept a line break: %q", shown)
	}
	if !strings.HasSuffix(shown, "…") || len([]rune(shown)) != 41 {
		t.Fatalf("title was not clipped to 40 runes: %q", shown)
	}
}
