package store

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
)

func TestUpdateFactsAtomicallyRollsBackAllWritesAndAuditOnSecondRowFailure(t *testing.T) {
	s := sqliteLedger(t)
	first, err := s.AddFact(model.Fact{Kind: "service", Title: "10.0.0.1:80 HTTP"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.AddFact(model.Fact{Kind: "service", Title: "10.0.0.2:80 HTTP"})
	if err != nil {
		t.Fatal(err)
	}
	beforeHash := s.ContentHash()
	beforeHistory := len(s.History("fact", first.ID)) + len(s.History("fact", second.ID))
	trigger := fmt.Sprintf(`CREATE TRIGGER fail_second BEFORE UPDATE ON objects WHEN NEW.kind='fact' AND NEW.id='%s' BEGIN SELECT RAISE(ABORT,'fixture disk transaction failure'); END`, second.ID)
	if _, err := s.sqlite.db.Exec(trigger); err != nil {
		t.Fatal(err)
	}
	audit := &MigrationAudit{ID: "migration_fixture", Kind: "fixture", At: time.Now().UTC(), Payload: json.RawMessage(`{"ok":true}`)}
	updates := []FactUpdate{
		{ID: first.ID, ExpectedClaimVersion: first.ClaimVersion, Apply: func(f *model.Fact) { f.Kind = "note" }},
		{ID: second.ID, ExpectedClaimVersion: second.ClaimVersion, Apply: func(f *model.Fact) { f.Kind = "note" }},
	}
	if _, err := s.UpdateFactsAtomically(updates, audit); err == nil {
		t.Fatal("second-row write failure was accepted")
	}
	gotFirst, _ := s.FactByID(first.ID)
	gotSecond, _ := s.FactByID(second.ID)
	if gotFirst.Kind != "service" || gotFirst.ClaimVersion != first.ClaimVersion ||
		gotSecond.Kind != "service" || gotSecond.ClaimVersion != second.ClaimVersion {
		t.Fatalf("partial batch leaked: first=%+v second=%+v", gotFirst, gotSecond)
	}
	if s.ContentHash() != beforeHash || len(s.History("fact", first.ID))+len(s.History("fact", second.ID)) != beforeHistory {
		t.Fatal("failed batch changed the content hash or history")
	}
	if len(s.MigrationAudits()) != 0 {
		t.Fatalf("failed batch leaked its audit: %+v", s.MigrationAudits())
	}
	if _, err := s.sqlite.db.Exec("DROP TRIGGER fail_second"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateFactsAtomically(updates, audit); err != nil {
		t.Fatalf("successful retry: %v", err)
	}
	gotFirst, _ = s.FactByID(first.ID)
	gotSecond, _ = s.FactByID(second.ID)
	if gotFirst.Kind != "note" || gotSecond.Kind != "note" ||
		gotFirst.ClaimVersion != first.ClaimVersion+1 || gotSecond.ClaimVersion != second.ClaimVersion+1 {
		t.Fatalf("retry did not apply both facts: first=%+v second=%+v", gotFirst, gotSecond)
	}
	audits := s.MigrationAudits()
	if len(audits) != 1 || audits[0].ID != "migration_fixture" || string(audits[0].Payload) != `{"ok":true}` {
		t.Fatalf("audit after commit = %+v", audits)
	}
	path := s.Path()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if audits := reopened.MigrationAudits(); len(audits) != 1 || audits[0].ID != "migration_fixture" {
		t.Fatalf("audit was not committed with the facts: %+v", audits)
	}
	if got, _ := reopened.FactByID(first.ID); got.Kind != "note" {
		t.Fatalf("committed fact was not durable: %+v", got)
	}
}

func TestUpdateFactsAtomicallyRejectsVersionMismatchWithoutWritingAnyFact(t *testing.T) {
	s := sqliteLedger(t)
	first, err := s.AddFact(model.Fact{Kind: "service", Title: "10.0.0.1:80 HTTP"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.AddFact(model.Fact{Kind: "service", Title: "10.0.0.2:80 HTTP"})
	if err != nil {
		t.Fatal(err)
	}
	updates := []FactUpdate{
		{ID: first.ID, ExpectedClaimVersion: first.ClaimVersion, Apply: func(f *model.Fact) { f.Kind = "note" }},
		{ID: second.ID, ExpectedClaimVersion: second.ClaimVersion + 1, Apply: func(f *model.Fact) { f.Kind = "note" }},
	}
	if _, err := s.UpdateFactsAtomically(updates, &MigrationAudit{ID: "stale", Kind: "fixture"}); err == nil {
		t.Fatal("stale expected claim version was accepted")
	}
	if got, _ := s.FactByID(first.ID); got.Kind != "service" || got.ClaimVersion != first.ClaimVersion {
		t.Fatalf("guard rejected the batch but the first fact was already written: %+v", got)
	}
	if len(s.MigrationAudits()) != 0 {
		t.Fatalf("rejected batch wrote its audit: %+v", s.MigrationAudits())
	}
}

func TestUpdateFactsAtomicallyGuardRejectsTitleEditThatKeptClaimVersion(t *testing.T) {
	s := sqliteLedger(t)
	fact, err := s.AddFact(model.Fact{Kind: "host", Title: "10.0.0.5(Ubuntu)"})
	if err != nil {
		t.Fatal(err)
	}
	edited, err := s.UpdateFact(fact.ID, func(f *model.Fact) { f.Title = "10.0.0.5 (人工改过)" })
	if err != nil {
		t.Fatal(err)
	}
	if edited.ClaimVersion != fact.ClaimVersion {
		t.Fatalf("fixture title edit moved claim version v%d to v%d", fact.ClaimVersion, edited.ClaimVersion)
	}
	updates := []FactUpdate{{
		ID: fact.ID, ExpectedClaimVersion: fact.ClaimVersion,
		Validate: func(current model.Fact) error {
			if current.Title != fact.Title {
				return fmt.Errorf("title changed to %q", current.Title)
			}
			return nil
		},
		Apply: func(f *model.Fact) { f.Title = "10.0.0.5 (Ubuntu)" },
	}}
	if _, err := s.UpdateFactsAtomically(updates, &MigrationAudit{ID: "stale_title", Kind: "fixture"}); err == nil {
		t.Fatal("title-only stale edit passed the version guard")
	}
	got, _ := s.FactByID(fact.ID)
	if got.Title != "10.0.0.5 (人工改过)" || got.ClaimVersion != fact.ClaimVersion {
		t.Fatalf("rejected guarded batch changed the fact: %+v", got)
	}
	if len(s.MigrationAudits()) != 0 {
		t.Fatalf("rejected guarded batch wrote its audit: %+v", s.MigrationAudits())
	}
}
