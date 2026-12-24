package store

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCommanderDeadlineIsReplacedClearedAndSurvivesReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger.json")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := st.CommanderDeadline(); ok {
		t.Fatal("a fresh ledger has a deadline")
	}
	if err := st.ClearCommanderDeadline(); err != nil {
		t.Fatalf("clearing no deadline: %v", err)
	}

	first := time.Date(2026, 11, 30, 18, 45, 0, 0, time.FixedZone("CST", 8*3600))
	if err := st.SetCommanderDeadline(first, " 18:45 收口 ", "r_1"); err != nil {
		t.Fatal(err)
	}
	got, ok := st.CommanderDeadline()
	if !ok || !got.DueAt.Equal(first) || got.Note != "18:45 收口" || got.SetByRun != "r_1" || got.SetAt.IsZero() {
		t.Fatalf("deadline = %+v", got)
	}

	second := first.Add(2 * time.Hour)
	if err := st.SetCommanderDeadline(second, "", "r_2"); err != nil {
		t.Fatal(err)
	}
	if got, _ = st.CommanderDeadline(); !got.DueAt.Equal(second) || got.Note != "" || got.SetByRun != "r_2" {
		t.Fatalf("replaced deadline = %+v", got)
	}

	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if got, ok := reopened.CommanderDeadline(); !ok || !got.DueAt.Equal(second) {
		t.Fatalf("reopened deadline = %+v (found %v)", got, ok)
	}

	if err := reopened.ClearCommanderDeadline(); err != nil {
		t.Fatal(err)
	}
	if _, ok := reopened.CommanderDeadline(); ok {
		t.Fatal("a cleared deadline survived")
	}
	if a := reopened.CommanderAttentionAt(second); a.Through < a.DeliveredThrough {
		t.Fatalf("deadline writes moved the attention checkpoint: %+v", a)
	}
}

func TestCommanderDeadlineRefusesMissingInstantAndLongNote(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetCommanderDeadline(time.Time{}, "", ""); err == nil {
		t.Fatal("a zero instant was stored")
	}
	if err := st.SetCommanderDeadline(time.Now(), strings.Repeat("长", CommanderDeadlineNoteLimit+1), ""); err == nil {
		t.Fatal("an over-long note was stored")
	}
	if _, ok := st.CommanderDeadline(); ok {
		t.Fatal("a refused write left a deadline behind")
	}
}
