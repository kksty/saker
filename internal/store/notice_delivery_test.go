package store

import (
	"path/filepath"
	"testing"
)

func TestSentFactNoticeKeysSurviveAStoreRestartUntilTheRouteCommits(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger.sqlite")
	st, err := OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	first := FactNotice{To: "pt_in_a", FactID: "f1", Version: 1, Operation: "create"}
	second := FactNotice{To: "pt_in_a", FactID: "f2", Version: 1, Operation: "create"}
	if err := st.MarkFactNoticesSent("pt_in_a", []FactNotice{first}); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	group := reopened.UnsentFactNotices("pt_in_a", []FactNotice{first, second})
	if len(group) != 1 || group[0].FactID != "f2" {
		t.Fatalf("after restart the retry group = %+v, want only f2", group)
	}
	other := reopened.UnsentFactNotices("pt_in_b", []FactNotice{first, second})
	if len(other) != 2 {
		t.Fatalf("delivery markers leaked to another recipient: %+v", other)
	}
	if err := reopened.ClearFactNoticesSent([]string{"pt_in_a"}); err != nil {
		t.Fatal(err)
	}
	if left := reopened.UnsentFactNotices("pt_in_a", []FactNotice{first, second}); len(left) != 2 {
		t.Fatalf("cleared markers still suppress notices: %+v", left)
	}
}
