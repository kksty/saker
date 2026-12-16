package vulnlib

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestUpsertKeepsOneRowPerFact(t *testing.T) {
	l, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	first, err := l.Upsert(Entry{
		ProjectID: "acme", Project: "Acme", SourceID: "f_1",
		Title: "越权读订单", Summary: "普通用户可读全部订单",
	})
	if err != nil {
		t.Fatal(err)
	}
	second, err := l.Upsert(Entry{
		ProjectID: "acme", Project: "Acme", SourceID: "f_1",
		Title: "越权读订单", Summary: "普通用户可读全部订单", Withdrawn: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if first.ID != second.ID {
		t.Fatalf("re-declaration created a second row: %s vs %s", first.ID, second.ID)
	}
	if !first.CreatedAt.Equal(second.CreatedAt) {
		t.Fatal("created_at moved on update")
	}
	list := l.List("", "", 0)
	if len(list) != 1 || !list[0].Withdrawn {
		t.Fatalf("want one withdrawn row, got %+v", list)
	}
	if l.Len() != 1 {
		t.Fatalf("len = %d, want 1", l.Len())
	}
}

// The library must be self-contained: proof mode and the review bound to the
// mirrored assertion (including its claim version/hash) are copied in at capture
// time, so they survive a restart (and a project delete) with no ledger left to
// ask (D105).
func TestUpsertRoundTripsProofAndReview(t *testing.T) {
	root := t.TempDir()
	l, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	created := time.Date(2026, 11, 5, 10, 0, 0, 0, time.UTC)
	if _, err := l.Upsert(Entry{
		ProjectID: "acme", SourceID: "f_1", Title: "固件里的硬编码密钥",
		Proof:        "static",
		ClaimVersion: 2, ClaimHash: "hash-v2",
		Review: &Review{
			Verdict:      "pass",
			Notes:        "在 v2.1 固件里重放 strings 命令，密钥一致",
			VerifierRun:  "r_99",
			CreatedAt:    created,
			ClaimVersion: 2,
			ClaimHash:    "hash-v2",
		},
	}); err != nil {
		t.Fatal(err)
	}

	l2, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	got := l2.List("", "", 0)
	if len(got) != 1 {
		t.Fatalf("reloaded %d rows, want 1", len(got))
	}
	if got[0].Proof != "static" {
		t.Fatalf("proof = %q, want static", got[0].Proof)
	}
	r := got[0].Review
	if r == nil {
		t.Fatal("review lost on reload")
	}
	if r.Verdict != "pass" || r.Notes == "" || r.VerifierRun != "r_99" || !r.CreatedAt.Equal(created) {
		t.Fatalf("review = %+v", r)
	}
	if r.ClaimVersion != 2 || r.ClaimHash != "hash-v2" || got[0].ClaimVersion != 2 || got[0].ClaimHash != "hash-v2" {
		t.Fatalf("review binding lost on reload: entry=%+v review=%+v", got[0], r)
	}
	if bound := got[0].ReviewBinding(); bound != ReviewBindingBound {
		t.Fatalf("review binding = %q, want bound", bound)
	}
}

// A copied judgment counts as current only when both its ClaimVersion and its
// ClaimHash match the mirrored entry. Old library entries that predate these
// fields stay unknown; they must never be read as a current pass or fail.
func TestReviewBindingStates(t *testing.T) {
	cases := []struct {
		name  string
		entry Entry
		want  string
	}{
		{
			name: "bound",
			entry: Entry{
				ClaimVersion: 2, ClaimHash: "hash-v2",
				Review: &Review{Verdict: "pass", ClaimVersion: 2, ClaimHash: "hash-v2"},
			},
			want: ReviewBindingBound,
		},
		{
			name: "older assertion",
			entry: Entry{
				ClaimVersion: 2, ClaimHash: "hash-v2",
				Review: &Review{Verdict: "pass", ClaimVersion: 1, ClaimHash: "hash-v1"},
			},
			want: ReviewBindingStale,
		},
		{
			name: "same version different hash",
			entry: Entry{
				ClaimVersion: 2, ClaimHash: "hash-v2",
				Review: &Review{Verdict: "reject", ClaimVersion: 2, ClaimHash: "hash-other"},
			},
			want: ReviewBindingStale,
		},
		{
			name: "old entry without entry binding",
			entry: Entry{
				Review: &Review{Verdict: "pass", ClaimVersion: 2, ClaimHash: "hash-v2"},
			},
			want: ReviewBindingUnknown,
		},
		{
			name: "old review without review binding",
			entry: Entry{
				ClaimVersion: 2, ClaimHash: "hash-v2",
				Review: &Review{Verdict: "pass"},
			},
			want: ReviewBindingUnknown,
		},
		{
			name: "old shape missing both bindings",
			entry: Entry{
				Review: &Review{Verdict: "pass"},
			},
			want: ReviewBindingUnknown,
		},
		{
			name:  "no review",
			entry: Entry{ClaimVersion: 2, ClaimHash: "hash-v2"},
			want:  ReviewBindingNone,
		},
	}
	for _, tc := range cases {
		if got := tc.entry.ReviewBinding(); got != tc.want {
			t.Fatalf("%s: binding = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// Old library JSON has a review without claim_version/claim_hash. Decoding must
// keep it unknown, not invent a binding to the current entry.
func TestOldLibraryJSONReviewBindingIsUnknown(t *testing.T) {
	var old Entry
	if err := json.Unmarshal([]byte(`{
		"id":"gv_old","project_id":"acme","source_id":"f_1","title":"旧条目","label":"pending",
		"review":{"verdict":"pass","notes":"旧判定","created_at":"2026-11-05T10:00:00Z"}
	}`), &old); err != nil {
		t.Fatal(err)
	}
	if old.Review == nil || old.Review.Verdict != "pass" {
		t.Fatalf("old review did not decode: %+v", old.Review)
	}
	if old.Review.ClaimVersion != 0 || old.Review.ClaimHash != "" || old.ClaimVersion != 0 || old.ClaimHash != "" {
		t.Fatalf("old JSON invented binding fields: entry=%+v review=%+v", old, old.Review)
	}
	if got := old.ReviewBinding(); got != ReviewBindingUnknown {
		t.Fatalf("old library binding = %q, want unknown", got)
	}
	// A new entry with a review and no binding is equally unknown; an entry with
	// current claim fields and a matching review is bound.
	old.ClaimVersion, old.ClaimHash = 2, "hash-v2"
	if got := old.ReviewBinding(); got != ReviewBindingUnknown {
		t.Fatalf("old review under current entry = %q, want unknown", got)
	}
	old.Review.ClaimVersion, old.Review.ClaimHash = 2, "hash-v2"
	if got := old.ReviewBinding(); got != ReviewBindingBound {
		t.Fatalf("matching binding = %q, want bound", got)
	}
}

func TestUpsertWithoutReviewStaysNil(t *testing.T) {
	l, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	got, err := l.Upsert(Entry{
		ProjectID: "acme", SourceID: "f_2", Title: "待复核",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Review != nil {
		t.Fatalf("a fact without reviews must not invent one: %+v", got.Review)
	}
}

func TestListFiltersByProjectAndText(t *testing.T) {
	l, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range []Entry{
		{ProjectID: "a", SourceID: "f1", Title: "SQL 注入"},
		{ProjectID: "b", SourceID: "f2", Title: "弱口令", Summary: "sa/123456"},
	} {
		if _, err := l.Upsert(e); err != nil {
			t.Fatal(err)
		}
	}
	if got := l.List("a", "", 0); len(got) != 1 || got[0].ProjectID != "a" {
		t.Fatalf("project filter: %+v", got)
	}
	if got := l.List("", "弱口令", 0); len(got) != 1 || got[0].SourceID != "f2" {
		t.Fatalf("text filter: %+v", got)
	}
	if got := l.List("", "", 0); len(got) != 2 {
		t.Fatalf("unfiltered: %+v", got)
	}
}

func TestCountMatchesListFilters(t *testing.T) {
	l, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range []Entry{
		{ProjectID: "a", SourceID: "f1", Title: "SQL 注入", Summary: "登录接口布尔盲注"},
		{ProjectID: "a", SourceID: "f2", Title: "越权读订单", Doc: "普通用户可读全部订单"},
		{ProjectID: "b", SourceID: "f3", Title: "弱口令", Summary: "sa/123456"},
	} {
		if _, err := l.Upsert(e); err != nil {
			t.Fatal(err)
		}
	}
	cases := []struct {
		project, q string
		want       int
		why        string
	}{
		{"", "", 3, "no filter counts the whole library"},
		{"a", "", 2, "project a"},
		{"b", "", 1, "project b"},
		{"c", "", 0, "project without entries"},
		{"", "弱口令", 1, "text in title"},
		{"", "全部订单", 1, "text in doc"},
		{"", "sql", 1, "text match ignores case"},
		{"a", "弱口令", 0, "project and text are ANDed"},
		{"b", "弱口令", 1, "project and text hit the same entry"},
	}
	for _, c := range cases {
		if got := l.Count(c.project, c.q); got != c.want {
			t.Errorf("Count(%q, %q) = %d, want %d (%s)", c.project, c.q, got, c.want, c.why)
		}
		// The count is only useful if it agrees with the rows List returns.
		if got := len(l.List(c.project, c.q, 0)); got != c.want {
			t.Errorf("List(%q, %q, 0) returned %d rows, want %d", c.project, c.q, got, c.want)
		}
	}
}

func TestCountIgnoresLimit(t *testing.T) {
	l, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range []Entry{
		{ProjectID: "a", SourceID: "f1", Title: "SQL 注入"},
		{ProjectID: "b", SourceID: "f2", Title: "弱口令"},
		{ProjectID: "b", SourceID: "f3", Title: "弱口令 复用"},
	} {
		if _, err := l.Upsert(e); err != nil {
			t.Fatal(err)
		}
	}
	if got := l.List("", "", 1); len(got) != 1 {
		t.Fatalf("List(limit 1) = %d rows, want 1", len(got))
	}
	if got := l.Count("", ""); got != 3 {
		t.Fatalf("Count = %d, want all 3 even though the page holds 1", got)
	}
	if got := l.List("", "弱口令", 1); len(got) != 1 {
		t.Fatalf("filtered List(limit 1) = %d rows, want 1", len(got))
	}
	if got := l.Count("", "弱口令"); got != 2 {
		t.Fatalf("filtered Count = %d, want all 2 matches beyond the page limit", got)
	}
}

func TestCountEmptyLibrary(t *testing.T) {
	l, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if got := l.Count("", ""); got != 0 {
		t.Fatalf("Count on empty library = %d, want 0", got)
	}
	if got := l.Count("a", "弱口令"); got != 0 {
		t.Fatalf("filtered Count on empty library = %d, want 0", got)
	}
}

func TestKeepEvidenceDropsWorkingPathURIs(t *testing.T) {
	root := t.TempDir()
	l, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	caseRoot := t.TempDir()
	if err := os.MkdirAll(filepath.Join(caseRoot, "in_x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(caseRoot, "in_x", "resp.txt"), []byte("200 OK"), 0o644); err != nil {
		t.Fatal(err)
	}

	// A working-path URI has no digest, so the library copy could never be
	// re-hashed: it is dropped instead of kept as unprovable proof.
	kept, dropped := l.KeepEvidence("acme", caseRoot, []string{"in_x/resp.txt", "in_x/missing.txt"})
	if len(kept) != 0 {
		t.Fatalf("kept = %v, want nothing kept", kept)
	}
	if len(dropped) != 2 || dropped[0] != "in_x/resp.txt" || dropped[1] != "in_x/missing.txt" {
		t.Fatalf("dropped = %v", dropped)
	}
	if _, err := os.Stat(filepath.Join(root, "evidence", "acme", "in_x", "resp.txt")); !os.IsNotExist(err) {
		t.Fatalf("working-path evidence must not be copied: err=%v", err)
	}
}

func TestEvidencePathRefusesEscape(t *testing.T) {
	l, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := l.EvidencePath("evidence/../../etc/passwd"); ok {
		t.Fatal("path traversal accepted")
	}
	if _, ok := l.EvidencePath("vulns.json"); ok {
		t.Fatal("index file is not evidence")
	}
}

func TestMarkOrphanedKeepsRows(t *testing.T) {
	root := t.TempDir()
	l, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Upsert(Entry{ProjectID: "acme", SourceID: "f1", Title: "x"}); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Upsert(Entry{ProjectID: "beta", SourceID: "f2", Title: "y"}); err != nil {
		t.Fatal(err)
	}
	n, err := l.MarkOrphaned("acme")
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("marked %d rows, want 1", n)
	}
	list := l.List("", "", 0)
	if len(list) != 2 {
		t.Fatalf("delete removed rows: %+v", list)
	}
	for _, e := range list {
		if (e.ProjectID == "acme") != e.Orphaned {
			t.Fatalf("orphan flag wrong for %+v", e)
		}
	}

	// The flag must survive a restart: the library is the record.
	l2, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range l2.List("acme", "", 0) {
		if !e.Orphaned {
			t.Fatal("orphan flag lost on reload")
		}
	}
}
