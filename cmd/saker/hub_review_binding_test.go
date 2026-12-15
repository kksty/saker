package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/project"
	"github.com/kksty/saker/internal/store"
	"github.com/kksty/saker/internal/vulnlib"
)

func newReviewBindingHub(t *testing.T) (*hub, *project.Project, *vulnlib.Library) {
	t.Helper()
	lib, err := vulnlib.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return &hub{vulns: lib}, &project.Project{
		Manifest: project.Manifest{ID: "p_1", Name: "proj"},
		CaseDir:  t.TempDir(),
		Store:    st,
	}, lib
}

func libraryEntry(t *testing.T, lib *vulnlib.Library, sourceID string) vulnlib.Entry {
	t.Helper()
	for _, e := range lib.List("", "", 100) {
		if e.SourceID == sourceID {
			return e
		}
	}
	t.Fatalf("library entry %s not found", sourceID)
	return vulnlib.Entry{}
}

// The mirror keeps a judgment only while it is bound to the assertion the
// entry currently mirrors. Correcting v1 to v2 clears the old v1 pass (Review
// nil) instead of displaying it as current; a new v2 judgment binds to v2, and
// an older pass never overrides a current reject.
func TestRecordVulnBindsOnlyCurrentAssertion(t *testing.T) {
	h, p, lib := newReviewBindingHub(t)
	f, err := p.Store.AddFact(model.Fact{Kind: "vuln", Title: "越权读订单", Summary: "v1", DeclaredConfidence: "observed"})
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	passV1, err := p.Store.ReviewFact(model.Review{
		FactID: f.ID, Verdict: "pass", Notes: "v1 重跑通过", VerifierRun: "run-v1",
		ClaimVersion: f.ClaimVersion, ClaimHash: f.ClaimHash, CreatedAt: at,
	})
	if err != nil {
		t.Fatal(err)
	}
	h.recordVuln(p, f, nil)
	entry := libraryEntry(t, lib, f.ID)
	if entry.ClaimVersion != f.ClaimVersion || entry.ClaimHash != f.ClaimHash ||
		entry.Review == nil || entry.Review.Verdict != "pass" ||
		entry.Review.ClaimVersion != f.ClaimVersion || entry.Review.ClaimHash != f.ClaimHash {
		t.Fatalf("v1 mirrored entry = %+v review=%+v", entry, entry.Review)
	}
	if got := entry.ReviewBinding(); got != vulnlib.ReviewBindingBound {
		t.Fatalf("v1 binding = %q, want bound", got)
	}

	// Same assertion identity, corrected content: v2. The old pass judged v1.
	moved, err := p.Store.UpdateFact(f.ID, func(row *model.Fact) { row.Summary = "v2" })
	if err != nil {
		t.Fatal(err)
	}
	if moved.ClaimVersion != 2 || moved.ClaimHash == passV1.ClaimHash {
		t.Fatalf("update did not create a new assertion: v%d", moved.ClaimVersion)
	}
	h.recordVuln(p, moved, nil)
	entry = libraryEntry(t, lib, f.ID)
	if entry.Review != nil {
		t.Fatalf("old v1 review still attached to v2: %+v", entry.Review)
	}
	if entry.ClaimVersion != moved.ClaimVersion || entry.ClaimHash != moved.ClaimHash {
		t.Fatalf("entry claim = v%d/%s, want v%d/%s", entry.ClaimVersion, entry.ClaimHash, moved.ClaimVersion, moved.ClaimHash)
	}
	if got := entry.ReviewBinding(); got != vulnlib.ReviewBindingNone {
		t.Fatalf("v2 without review binding = %q, want none", got)
	}

	// A current v2 reject must win over the older v1 pass.
	rejectV2, err := p.Store.ReviewFact(model.Review{
		FactID: f.ID, Verdict: "reject", Notes: "v2 复现失败", VerifierRun: "run-v2-reject",
		ClaimVersion: moved.ClaimVersion, ClaimHash: moved.ClaimHash, CreatedAt: at.Add(time.Minute),
	})
	if err != nil {
		t.Fatal(err)
	}
	h.recordVuln(p, moved, nil)
	entry = libraryEntry(t, lib, f.ID)
	if entry.Review == nil || entry.Review.Verdict != "reject" || entry.Review.VerifierRun != "run-v2-reject" ||
		entry.Review.ClaimVersion != moved.ClaimVersion || entry.Review.ClaimHash != moved.ClaimHash {
		t.Fatalf("current reject not mirrored: %+v", entry.Review)
	}
	if got := entry.ReviewBinding(); got != vulnlib.ReviewBindingBound {
		t.Fatalf("v2 reject binding = %q, want bound", got)
	}

	// A newer judgment on the same v2 assertion replaces it, still bound to v2.
	if _, err := p.Store.ReviewFact(model.Review{
		FactID: f.ID, Verdict: "pass", Notes: "v2 重跑通过", VerifierRun: "run-v2-pass",
		ClaimVersion: moved.ClaimVersion, ClaimHash: moved.ClaimHash, CreatedAt: at.Add(2 * time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	h.recordVuln(p, moved, nil)
	entry = libraryEntry(t, lib, f.ID)
	if entry.Review == nil || entry.Review.Verdict != "pass" || entry.Review.VerifierRun != "run-v2-pass" ||
		entry.Review.ClaimVersion != moved.ClaimVersion || entry.Review.ClaimHash != moved.ClaimHash {
		t.Fatalf("v2 pass not mirrored: %+v (old pass=%s, reject=%s)", entry.Review, passV1.ID, rejectV2.ID)
	}
	if got := entry.ReviewBinding(); got != vulnlib.ReviewBindingBound {
		t.Fatalf("v2 pass binding = %q, want bound", got)
	}
}

// A judgment of an older assertion (reject / needs_evidence / pass) never lands
// on the current entry; an attempt on the current assertion is not a judgment
// either. With no current judgment, Review stays nil.
func TestRecordVulnOldVersionVerdictsAndAttemptsDoNotBind(t *testing.T) {
	for _, verdict := range []string{"pass", "reject", "needs_evidence"} {
		t.Run(verdict, func(t *testing.T) {
			h, p, lib := newReviewBindingHub(t)
			f, err := p.Store.AddFact(model.Fact{Kind: "vuln", Title: "旧判定"})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := p.Store.ReviewFact(model.Review{
				FactID: f.ID, Verdict: verdict, Notes: "v1",
				VerifierRun: "run-v1", ClaimVersion: f.ClaimVersion, ClaimHash: f.ClaimHash,
			}); err != nil {
				t.Fatal(err)
			}
			moved, err := p.Store.UpdateFact(f.ID, func(row *model.Fact) { row.Summary = "v2" })
			if err != nil {
				t.Fatal(err)
			}
			h.recordVuln(p, moved, nil)
			entry := libraryEntry(t, lib, f.ID)
			if entry.Review != nil {
				t.Fatalf("old v1 %s bound to v2: %+v", verdict, entry.Review)
			}
			if entry.ClaimVersion != moved.ClaimVersion || entry.ClaimHash != moved.ClaimHash {
				t.Fatalf("entry claim = v%d/%s, want v%d", entry.ClaimVersion, entry.ClaimHash, moved.ClaimVersion)
			}
			// An attempt (no judgment) on the current assertion still leaves
			// Review nil.
			if _, err := p.Store.ReviewFact(model.Review{
				Kind: model.ReviewKindAttempt, FactID: f.ID, Verdict: "needs_evidence",
				Diagnostic: "没有写 review.json", VerifierRun: "run-attempt",
				ClaimVersion: moved.ClaimVersion, ClaimHash: moved.ClaimHash,
			}); err != nil {
				t.Fatal(err)
			}
			h.recordVuln(p, moved, nil)
			entry = libraryEntry(t, lib, f.ID)
			if entry.Review != nil {
				t.Fatalf("attempt became a library judgment: %+v", entry.Review)
			}
		})
	}
}

// Startup backfill recomputes the binding for a project that still exists (so
// an old v1 pass clears when the fact moved to v2, and a v2 pass binds). An
// orphaned entry for a deleted project has no ledger to recompute from; its old
// unbound review stays as stored and reads as unknown, never as current.
func TestBackfillRecomputesExistingAndLeavesOrphansUnknown(t *testing.T) {
	h, p, lib := newReviewBindingHub(t)
	// A library entry whose project is already gone: old shape, no binding.
	if _, err := lib.Upsert(vulnlib.Entry{
		ProjectID: "gone", SourceID: "f_gone", Title: "已删除项目的旧条目",
		Review: &vulnlib.Review{Verdict: "pass", Notes: "旧判定", CreatedAt: time.Now()},
	}); err != nil {
		t.Fatal(err)
	}

	f, err := p.Store.AddFact(model.Fact{Kind: "vuln", Title: "现存项目"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Store.ReviewFact(model.Review{
		FactID: f.ID, Verdict: "pass", Notes: "v1", VerifierRun: "run-v1",
		ClaimVersion: f.ClaimVersion, ClaimHash: f.ClaimHash,
	}); err != nil {
		t.Fatal(err)
	}
	h.recordVuln(p, f, nil)
	if got := libraryEntry(t, lib, f.ID).ReviewBinding(); got != vulnlib.ReviewBindingBound {
		t.Fatalf("initial live binding = %q, want bound", got)
	}

	moved, err := p.Store.UpdateFact(f.ID, func(row *model.Fact) { row.Summary = "v2" })
	if err != nil {
		t.Fatal(err)
	}
	// Backfill against the current ledger must clear the old v1 pass.
	h.backfill(p)
	entry := libraryEntry(t, lib, f.ID)
	if entry.Review != nil || entry.ClaimVersion != moved.ClaimVersion || entry.ClaimHash != moved.ClaimHash {
		t.Fatalf("backfill kept an old review: entry=%+v review=%+v", entry, entry.Review)
	}
	if got := entry.ReviewBinding(); got != vulnlib.ReviewBindingNone {
		t.Fatalf("recomputed v2 binding = %q, want none", got)
	}
	// A current v2 judgment binds on the next backfill.
	if _, err := p.Store.ReviewFact(model.Review{
		FactID: f.ID, Verdict: "pass", Notes: "v2", VerifierRun: "run-v2",
		ClaimVersion: moved.ClaimVersion, ClaimHash: moved.ClaimHash,
	}); err != nil {
		t.Fatal(err)
	}
	h.backfill(p)
	entry = libraryEntry(t, lib, f.ID)
	if entry.Review == nil || entry.Review.Verdict != "pass" || entry.Review.ClaimVersion != moved.ClaimVersion ||
		entry.Review.ClaimHash != moved.ClaimHash {
		t.Fatalf("backfill did not bind v2: %+v", entry.Review)
	}
	if got := entry.ReviewBinding(); got != vulnlib.ReviewBindingBound {
		t.Fatalf("backfilled v2 binding = %q, want bound", got)
	}

	// The orphaned entry was not touched or guessed into a current binding.
	orphan := libraryEntry(t, lib, "f_gone")
	if orphan.Review == nil || orphan.Review.Verdict != "pass" {
		t.Fatalf("orphan review changed: %+v", orphan.Review)
	}
	if orphan.ClaimVersion != 0 || orphan.ClaimHash != "" || orphan.Review.ClaimVersion != 0 || orphan.Review.ClaimHash != "" {
		t.Fatalf("orphan gained a binding: %+v", orphan)
	}
	if got := orphan.ReviewBinding(); got != vulnlib.ReviewBindingUnknown {
		t.Fatalf("orphan binding = %q, want unknown", got)
	}
}

// The HTTP wire must not invent a current binding for an old library entry: the
// review stays present, its claim_version/claim_hash (and the entry's) are
// omitted, so API and UI read it as unknown rather than as a current pass.
func TestServeVulnsOldReviewBindingStaysUnknown(t *testing.T) {
	lib, err := vulnlib.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lib.Upsert(vulnlib.Entry{
		ProjectID: "acme", SourceID: "f_old", Title: "旧库条目",
		Review: &vulnlib.Review{Verdict: "pass", Notes: "旧判定", CreatedAt: time.Now()},
	}); err != nil {
		t.Fatal(err)
	}
	h := &hub{vulns: lib}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/vulns", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	var out struct {
		Vulns []map[string]json.RawMessage `json:"vulns"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Vulns) != 1 {
		t.Fatalf("vulns = %d, want 1", len(out.Vulns))
	}
	raw := out.Vulns[0]
	for _, key := range []string{"claim_version", "claim_hash"} {
		if _, ok := raw[key]; ok {
			t.Fatalf("old entry wire invented %q: %s", key, raw[key])
		}
	}
	var review map[string]json.RawMessage
	if err := json.Unmarshal(raw["review"], &review); err != nil {
		t.Fatalf("review = %s: %v", raw["review"], err)
	}
	for _, key := range []string{"claim_version", "claim_hash"} {
		if _, ok := review[key]; ok {
			t.Fatalf("old review wire invented %q: %s", key, review[key])
		}
	}
}
