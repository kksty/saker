package retrieval

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
)

func TestDeliveryDropsLedgerEnvelopeAndCreateFieldLists(t *testing.T) {
	s := ledger(t)
	created, err := s.AddFact(model.Fact{Kind: "note", Title: "before"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateFact(created.ID, func(f *model.Fact) { f.Title = "after" }); err != nil {
		t.Fatal(err)
	}
	ctx, err := WorkingContext(s, "commander")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"transaction"`, `"position"`, `"at"`} {
		if strings.Contains(string(raw), key) {
			t.Fatalf("delivery kept the ledger envelope %s: %s", key, raw)
		}
	}
	var create, update *DeliveryChange
	for i := range ctx.Changes.Changes {
		c := &ctx.Changes.Changes[i]
		if c.ID != created.ID {
			continue
		}
		switch c.Operation {
		case "create":
			create = c
		case "update":
			update = c
		}
	}
	if create == nil || update == nil {
		t.Fatalf("fixture changes missing: %+v", ctx.Changes.Changes)
	}
	if len(create.Fields) != 0 {
		t.Fatalf("create kept its schema-sized field list: %v", create.Fields)
	}
	if len(update.Fields) == 0 {
		t.Fatal("update lost the field list that says what changed")
	}
}

func TestSessionDeliveryRechecksWithdrawnFactOnReplay(t *testing.T) {
	s := ledger(t)
	kept, err := s.AddFact(model.Fact{Kind: "note", Title: "kept marker"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReviewFact(model.Review{FactID: kept.ID, Verdict: "pass", Notes: "private receipt marker"}); err != nil {
		t.Fatal(err)
	}
	gone, err := s.AddFact(model.Fact{Kind: "note", Title: "withdrawn marker"})
	if err != nil {
		t.Fatal(err)
	}
	first, err := WorkingContext(s, "commander")
	if err != nil {
		t.Fatal(err)
	}
	firstJSON, _ := json.Marshal(first)
	if !strings.Contains(string(firstJSON), "kept marker") || !strings.Contains(string(firstJSON), "withdrawn marker") || strings.Contains(string(firstJSON), "private receipt marker") {
		t.Fatalf("wrong initial visibility: %s", firstJSON)
	}
	if _, err := s.WithdrawFact(gone.ID, "test", "", "fixture"); err != nil {
		t.Fatal(err)
	}
	again, err := WorkingContext(s, "commander")
	if err != nil {
		t.Fatal(err)
	}
	replayJSON, _ := json.Marshal(again)
	if first.DeliveryID != again.DeliveryID || first.Survey.NextCursor != again.Survey.NextCursor || strings.Contains(string(replayJSON), "withdrawn marker") {
		t.Fatalf("replay moved the delivery or exposed withdrawn content: %s", replayJSON)
	}
	page, err := Changes(s, "", 20, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range page.Changes {
		if len(c.Value) != 0 {
			t.Fatalf("the change feed carries a historical value: %+v", c)
		}
	}
}

func TestSurveyFactsStayInTheSummaryLayer(t *testing.T) {
	s := ledger(t)
	doc := strings.Repeat("命令与原始输出。", 4000)
	f, err := s.AddFact(model.Fact{
		Kind: "vuln", Title: "很长的事实", Summary: "摘要",
		Doc:            doc,
		ClaimHash:      strings.Repeat("a", 64),
		DeclarationRef: "structured#call=call_1#decl=d_1",
		Invocation:     &model.DeclarationInvocation{RunID: "r_1", SessionID: "s_1", TurnID: "t_1", CallID: "c_1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, err := WorkingContext(s, "commander")
	if err != nil {
		t.Fatal(err)
	}
	var got *model.Fact
	for i := range ctx.Survey.Facts {
		if ctx.Survey.Facts[i].ID == f.ID {
			got = &ctx.Survey.Facts[i]
			break
		}
	}
	if got == nil {
		t.Fatalf("survey missing %s: %+v", f.ID, ctx.Survey.Facts)
	}
	if got.Doc != "" {
		t.Fatalf("survey restored the doc body (%d runes)", len([]rune(got.Doc)))
	}
	if got.Invocation != nil || got.DeclarationRef != "" {
		t.Fatalf("survey kept provenance fields the reader can fetch by id: %+v", got)
	}
	if got.ClaimHash == "" {
		t.Fatal("survey lost the claim hash needed for replay visibility")
	}
	raw, err := json.Marshal(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) > 4096 {
		t.Fatalf("one summary fact produced %d bytes; the survey is not a body", len(raw))
	}

	again, err := WorkingContext(s, "commander")
	if err != nil {
		t.Fatal(err)
	}
	if again.DeliveryID != ctx.DeliveryID || again.Survey.NextCursor != ctx.Survey.NextCursor {
		t.Fatalf("pending replay moved the delivery: %+v -> %+v", ctx.DeliveryID, again.DeliveryID)
	}
	var replay *model.Fact
	for i := range again.Survey.Facts {
		if again.Survey.Facts[i].ID == f.ID {
			replay = &again.Survey.Facts[i]
			break
		}
	}
	if replay == nil {
		t.Fatalf("pending replay lost %s: %+v", f.ID, again.Survey.Facts)
	}
	if replay.Doc != "" {
		t.Fatalf("pending replay restored the doc body (%d runes)", len([]rune(replay.Doc)))
	}
	if replay.Invocation != nil || replay.DeclarationRef != "" {
		t.Fatalf("pending replay kept provenance fields: %+v", replay)
	}
	if replay.ClaimHash != got.ClaimHash || replay.ClaimVersion != got.ClaimVersion {
		t.Fatalf("pending replay changed the claim identity: %+v vs %+v", got, replay)
	}
	rawAgain, err := json.Marshal(again)
	if err != nil {
		t.Fatal(err)
	}
	if len(rawAgain) > 4096 {
		t.Fatalf("pending replay produced %d bytes; the survey is not a body", len(rawAgain))
	}
}
