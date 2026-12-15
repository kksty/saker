package store

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
)

// A review proves one assertion version: the record binds to the version the
// reviewer judged. Display-only edits (title) keep it, claim edits
// (summary/doc/evidence) start a new version, and a verdict carrying the old
// version is refused instead of silently blessing the new content. Appending a
// record never rewrites the fact itself — this is the 4.1 contract the old
// status-transition tests asserted differently.
func TestReviewBindsToTheProvenClaimVersion(t *testing.T) {
	s := open(t)
	f, err := s.AddFact(model.Fact{IntentID: "in_1", Kind: "vuln", Title: "越权", Summary: "可读 /admin", EvidenceIDs: []string{proof(t, s, "in_1")}})
	if err != nil {
		t.Fatal(err)
	}
	if f.ClaimVersion != 1 || f.ClaimHash == "" {
		t.Fatalf("new claim identity = v%d %q", f.ClaimVersion, f.ClaimHash)
	}
	pass, err := s.ReviewFact(model.Review{FactID: f.ID, Verdict: "pass", ClaimVersion: f.ClaimVersion, ClaimHash: f.ClaimHash})
	if err != nil {
		t.Fatal(err)
	}
	if pass.ClaimVersion != 1 || pass.ClaimHash != f.ClaimHash {
		t.Fatalf("review did not record the proven version: %+v", pass)
	}
	if got, _ := s.FactByID(f.ID); got.ClaimVersion != f.ClaimVersion || got.ClaimHash != f.ClaimHash || got.Withdrawn() {
		t.Fatalf("appending a pass rewrote the fact: %+v", got)
	}

	// The title is a display label: renaming a reviewed claim does not re-open it.
	if _, err := s.UpdateFact(f.ID, func(x *model.Fact) { x.Title = "越权（改名）" }); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.FactByID(f.ID); got.ClaimVersion != 1 {
		t.Fatalf("display edit reopened the claim: v%d", got.ClaimVersion)
	}
	if reviews := s.Reviews(f.ID); len(reviews) != 1 || reviews[0].ClaimVersion != 1 {
		t.Fatalf("display edit touched the record: %+v", reviews)
	}

	// Adding evidence changes what the claim rests on: new version.
	// (Admitted before the update: the store lock is held inside the callback.)
	second := proof(t, s, "in_1")
	changed, err := s.UpdateFact(f.ID, func(x *model.Fact) {
		x.EvidenceIDs = append(x.EvidenceIDs, second)
	})
	if err != nil {
		t.Fatal(err)
	}
	if changed.ClaimVersion != 2 {
		t.Fatalf("claim edit = v%d, want v2", changed.ClaimVersion)
	}
	// The stale verdict (v1) must not be recorded against v2.
	if _, err := s.ReviewFact(pass); !errors.Is(err, ErrReviewConflict) {
		t.Fatalf("stale verdict error = %v, want ErrReviewConflict", err)
	}
	if got, _ := s.FactByID(f.ID); got.ClaimVersion != 2 || len(s.Reviews(f.ID)) != 1 {
		t.Fatalf("stale verdict changed the row or was recorded: v%d reviews=%d", got.ClaimVersion, len(s.Reviews(f.ID)))
	}

	// A verdict for the current version is accepted.
	if _, err := s.ReviewFact(model.Review{FactID: f.ID, Verdict: "pass", ClaimVersion: 2}); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.FactByID(f.ID); got.ClaimVersion != 2 {
		t.Fatalf("current verdict changed the claim: v%d", got.ClaimVersion)
	}

	// A zero version is the synchronous human verdict: it binds to the row under
	// the store lock, so it can never disagree with today's content.
	human, err := s.ReviewFact(model.Review{FactID: f.ID, Verdict: "reject", Notes: "人工判定"})
	if err != nil {
		t.Fatal(err)
	}
	if human.ClaimVersion != 2 || human.ClaimHash != changed.ClaimHash {
		t.Fatalf("human verdict bound to the wrong version: %+v", human)
	}
	// reject is a record too: the fact keeps its claim and stays active.
	if got, _ := s.FactByID(f.ID); got.ClaimVersion != 2 || got.Withdrawn() {
		t.Fatalf("human verdict rewrote the fact: %+v", got)
	}
}

// The claim fingerprint is the proof subject, not the row. Verdicts do not exist
// as row state any more; withdrawal bookkeeping, origin, provenance and the
// display title are excluded from the hash, while the assertion text, evidence,
// declared base and recorded context are not.
func TestClaimHashCoversTheAssertionNotTheBookkeeping(t *testing.T) {
	base := model.Fact{Kind: "vuln", Title: "t", Summary: "s", Doc: "d", DeclaredConfidence: "observed", EntityRef: "host:10.0.0.5"}
	h := claimHash(base)
	bookkeeping := base
	bookkeeping.Origin, bookkeeping.SourceRunID = model.OriginDeclared, "r_1"
	bookkeeping.DeclarationRef, bookkeeping.DeclarationID, bookkeeping.ID = ".saker/facts.jsonl#bytes=1-2", "obs", "f_1"
	bookkeeping.Title = "another display label"
	bookkeeping.Severity = model.SeverityHigh
	bookkeeping.ConfidenceSource, bookkeeping.ProofSource = model.ValueSourceDeclared, model.ValueSourceDeclared
	at := base.CreatedAt
	bookkeeping.RetractedAt, bookkeeping.RetractedBy = &at, "operator"
	bookkeeping.RetractionReason, bookkeeping.RetractedClaimVersion = "withdrawn later", 1
	if claimHash(bookkeeping) != h {
		t.Fatal("bookkeeping fields changed the claim fingerprint")
	}
	for _, edit := range []func(*model.Fact){
		func(f *model.Fact) { f.Summary = "s2" },
		func(f *model.Fact) { f.Doc = "d2" },
		func(f *model.Fact) { f.Kind = "cred" },
		func(f *model.Fact) { f.EvidenceIDs = []string{"e_1"} },
		func(f *model.Fact) { f.Tags = []string{"t1"} },
		func(f *model.Fact) { f.EntityRef = "host:10.0.0.6" },
		func(f *model.Fact) { f.ExecutionContextRef = "browser:ac_1" },
		func(f *model.Fact) { f.DeclaredConfidence = "inferred" },
		func(f *model.Fact) { f.Proof = "static" },
		func(f *model.Fact) { f.AppliesTo = &model.FactScope{Kind: model.ScopeEndpoint, Value: "/api/x"} },
		func(f *model.Fact) { f.ClaimForm = model.ClaimFormGeneralization },
	} {
		edited := base
		edit(&edited)
		if claimHash(edited) == h {
			t.Fatalf("assertion edit did not change the claim fingerprint: %+v", edited)
		}
	}
}

// The claim form is part of the assertion, not a display label: "this identity
// was refused" (observation) and "this route is inaccessible" (generalization)
// must not share a fingerprint, or a review of the witness would silently bless
// the generalization. Empty means undeclared and keeps the old hash.
func TestClaimHashSeparatesClaimForms(t *testing.T) {
	base := model.Fact{Kind: "note", Summary: "GET /admin 返回 403", EntityRef: "host:10.0.0.5"}
	generalized := base
	generalized.ClaimForm = model.ClaimFormGeneralization
	if claimHash(base) == claimHash(generalized) {
		t.Fatal("observation and generalization hashed the same claim")
	}
	if claimHash(base) != claimHash(func() model.Fact { f := base; f.ClaimForm = ""; return f }()) {
		t.Fatal("empty claim form changed the legacy fingerprint")
	}
}

// ConfidenceSource/ProofSource are provenance for readers, not part of the
// claim: adding or upgrading them must not change the fingerprint or invalidate
// a review bound to the assertion.
func TestClaimHashExcludesProvenanceSources(t *testing.T) {
	base := model.Fact{Kind: "vuln", Summary: "s", DeclaredConfidence: "observed", Proof: "dynamic"}
	withSource := base
	withSource.ConfidenceSource, withSource.ProofSource = model.ValueSourceDeclared, model.ValueSourceDeclared
	if claimHash(base) != claimHash(withSource) {
		t.Fatal("provenance source fields changed the claim fingerprint")
	}
	empty := model.Fact{Kind: "vuln", Summary: "s"}
	withStraySource := empty
	withStraySource.ConfidenceSource, withStraySource.ProofSource = model.ValueSourceDeclared, model.ValueSourceDeclared
	if claimHash(empty) != claimHash(withStraySource) {
		t.Fatal("source markers on an empty value changed the claim fingerprint")
	}
	if claimHash(empty) == claimHash(base) {
		t.Fatal("omitted and explicitly declared values hash the same; the base is part of the claim")
	}
}

// Two observations with the same wording but different tested scopes are
// different claims. Before the scope existed, a route-level "no token → 163396"
// hashed exactly like its prefix-wide generalisation, so a mount could not tell
// them apart and the narrow observation became a host-wide premise
// (f_hmt5k3s). The empty-scope rows keep the legacy hash: the scope is appended
// with omitempty so an existing ledger does not silently lose its reviews.
func TestClaimHashSeparatesScopes(t *testing.T) {
	base := model.Fact{Kind: "note", Summary: "无 token 返回 163396", EntityRef: "host:10.0.0.5"}
	endpoint := base
	endpoint.AppliesTo = &model.FactScope{Kind: model.ScopeEndpoint, Value: "/web/pw/base/x"}
	prefix := base
	prefix.AppliesTo = &model.FactScope{Kind: model.ScopePrefix, Value: "/web/pw/"}
	if claimHash(endpoint) == claimHash(prefix) {
		t.Fatal("endpoint scope and prefix scope hashed the same claim")
	}
	if claimHash(base) == claimHash(endpoint) {
		t.Fatal("a scoped assertion hashed like the unscoped one")
	}
	// Re-normalising the same declared scope is the same claim.
	same := endpoint
	same.AppliesTo = &model.FactScope{Kind: " endpoint ", Value: " /web/pw/base/x "}
	normalized, reason := model.NormalizeScope(same.AppliesTo)
	if reason != "" {
		t.Fatalf("declared scope rejected: %s", reason)
	}
	same.AppliesTo = normalized
	if claimHash(same) != claimHash(endpoint) {
		t.Fatal("scope whitespace changed the claim fingerprint")
	}
}

// Prove a declaration id continues one observation even when the later line
// omits the source ref. The old rule only adopted in the other direction, so
// the same observation became a second fact (9006 write-probe audit).
func TestFindDeclarationAdoptsAcrossSourceRefOmission(t *testing.T) {
	s := open(t)
	withRef, err := s.AddFact(model.Fact{
		IntentID: "in_1", Kind: "note", Title: "同一观察",
		DeclarationID: "d_1", SourceRef: "report:r1#f1",
	})
	if err != nil {
		t.Fatal(err)
	}
	got, ok := s.FindDeclaration("in_1", "", "d_1")
	if !ok || got.ID != withRef.ID {
		t.Fatalf("omitted source_ref did not continue %s: %+v ok=%v", withRef.ID, got, ok)
	}

	// A different explicit source is a different observation, even under the
	// same (reused) declaration id.
	if got, ok := s.FindDeclaration("in_1", "report:r1#f2", "d_1"); ok {
		t.Fatalf("different source adopted %s", got.ID)
	}

	// Adoption stays inside the declaring intent.
	if got, ok := s.FindDeclaration("in_2", "", "d_1"); ok {
		t.Fatalf("cross-intent adoption: %s", got.ID)
	}

	// When both rows already exist (the historical duplicate), an exact source
	// match wins, and an ambiguous declaration id prefers the row without one
	// so the stronger provenance is not overwritten.
	withoutRef, err := s.AddFact(model.Fact{
		IntentID: "in_1", Kind: "note", Title: "同一观察（旧重复行）", DeclarationID: "d_1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := s.FindDeclaration("in_1", "", "d_1"); got.ID != withoutRef.ID {
		t.Fatalf("ambiguous declaration picked %s, want ref-less %s", got.ID, withoutRef.ID)
	}
	if got, _ := s.FindDeclaration("in_1", "report:r1#f1", "d_1"); got.ID != withRef.ID {
		t.Fatalf("exact source match = %s, want %s", got.ID, withRef.ID)
	}
}

// 断言版本的入账时刻只随断言内容变化，不随显示标题变化；观察时间是断言的一部分，
// 更正它应产生新版本并保留旧指纹，旧回执继续绑定旧版本。
//
// 失败原因（旧实现/读取路径）：事实只有 created_at，读者只能拿它当「断言时间」，
// 改标题也会刷新最后写入时刻，看起来像断言变了；旧回执与新内容的指纹关系也没有
// 可对照的版本入口。
func TestClaimEntryTimeFollowsAssertionNotDisplayEdit(t *testing.T) {
	s := open(t)
	ev := proof(t, s, "in_1")
	first, err := s.AddFact(model.Fact{
		IntentID: "in_1", Kind: "vuln", Title: "越权", Summary: "可读 /admin",
		EvidenceIDs: []string{ev},
		Invocation:  &model.DeclarationInvocation{RunID: "r_1", SessionID: "s_1", TurnID: "t_1", CallID: "c_1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	entries, exists := s.FactClaimEntries(first.ID)
	if !exists || len(entries) != 1 {
		t.Fatalf("entries = %+v exists=%v", entries, exists)
	}
	v1 := entries[0]
	if v1.Version != 1 || !v1.EnteredKnown || v1.EnteredAt.IsZero() || v1.Hash != first.ClaimHash {
		t.Fatalf("v1 entry = %+v", v1)
	}
	if v1.Invocation == nil || v1.Invocation.CallID != "c_1" {
		t.Fatalf("声明调用引用丢失: %+v", v1.Invocation)
	}
	// 旧回执：复查记录绑定 v1 的指纹。
	if _, err := s.ReviewFact(model.Review{FactID: first.ID, Verdict: "pass", ClaimVersion: v1.Version, ClaimHash: v1.Hash}); err != nil {
		t.Fatal(err)
	}

	// 只改标题：版本与入账时刻都不变，观察时间也不被刷新。
	renamed, err := s.UpdateFact(first.ID, func(f *model.Fact) { f.Title = "越权（改名）" })
	if err != nil {
		t.Fatal(err)
	}
	entries, _ = s.FactClaimEntries(first.ID)
	if len(entries) != 1 || entries[0].Version != 1 || !entries[0].EnteredAt.Equal(v1.EnteredAt) {
		t.Fatalf("标题编辑刷新了断言时间: %+v -> %+v", v1, entries)
	}
	if renamed.ObservedAt != nil || renamed.ClaimHash != first.ClaimHash {
		t.Fatalf("标题编辑动了观察时间/断言指纹: %+v", renamed)
	}

	// 更正观察时间：沿用断言修订（新版本、新指纹），旧指纹与旧回执保留。
	observed := time.Date(2026, 12, 13, 9, 58, 0, 0, time.FixedZone("CST", 8*3600))
	corrected, err := s.UpdateFact(first.ID, func(f *model.Fact) { f.ObservedAt = &observed })
	if err != nil {
		t.Fatal(err)
	}
	if corrected.ClaimVersion != 2 || corrected.ClaimHash == first.ClaimHash {
		t.Fatalf("更正观察时间 = v%d %q, want v2 + 新指纹", corrected.ClaimVersion, corrected.ClaimHash)
	}
	entries, _ = s.FactClaimEntries(first.ID)
	if len(entries) != 2 {
		t.Fatalf("entries = %+v, want v1 与 v2", entries)
	}
	if entries[0].Version != 1 || entries[0].Hash != first.ClaimHash || !entries[0].EnteredKnown {
		t.Fatalf("旧版本没有保留指纹/入账时刻: %+v", entries[0])
	}
	if entries[1].Version != 2 || entries[1].Hash != corrected.ClaimHash || !entries[1].EnteredKnown {
		t.Fatalf("新版本没有记录指纹/入账时刻: %+v", entries[1])
	}
	if entries[1].EnteredAt.Before(entries[0].EnteredAt) {
		t.Fatalf("新版本的入账时刻早于旧版本: %+v", entries)
	}
	reviews := s.Reviews(first.ID)
	if len(reviews) != 1 || reviews[0].ClaimVersion != 1 || reviews[0].ClaimHash != first.ClaimHash {
		t.Fatalf("旧回执被改写或丢失: %+v", reviews)
	}
}

// 只有历史基线时，断言版本的入账时刻未知：基线是账本建立日志时写的，不是这一版
// 进入账本的时刻。不能用基线写入时间或后来的显示编辑冒充。
func TestClaimEntryTimeUnknownForBaselineOnlyVersion(t *testing.T) {
	s := open(t)
	f, err := s.AddFact(model.Fact{IntentID: "in_1", Kind: "note", Title: "旧账本记录", Summary: "s"})
	if err != nil {
		t.Fatal(err)
	}
	// 模拟旧账本：只有一条 baseline，没有这次写入的变更日志。
	baseline := storeChangeForTest(t, "fact", f.ID, f)
	s.mu.Lock()
	s.db.Memory.History = []Change{baseline}
	s.mu.Unlock()

	entries, exists := s.FactClaimEntries(f.ID)
	if !exists || len(entries) != 1 {
		t.Fatalf("entries = %+v exists=%v", entries, exists)
	}
	if entries[0].Version != 1 || !entries[0].Baseline || entries[0].EnteredKnown {
		t.Fatalf("基线版本应标为入账时刻未知: %+v", entries[0])
	}
	if entries[0].Hash != f.ClaimHash {
		t.Fatalf("基线版本的指纹 = %q, want %q", entries[0].Hash, f.ClaimHash)
	}
}

// storeChangeForTest builds one journal row from a typed value, for fixtures that
// need a journal shape the normal write path would have produced.
func storeChangeForTest(t *testing.T, kind, id string, value any) Change {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return Change{Seq: 1, Kind: kind, ID: id, Version: 1, Operation: "baseline", At: time.Now(), Value: raw}
}

// An observation later than its correction must not become usable after a rename.
func TestCorrectionTimeTracksJournal(t *testing.T) {
	s := open(t)
	f, err := s.AddFact(model.Fact{Title: "original", Kind: "note", IntentID: "in_1"})
	if err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(time.Hour)
	f, err = s.UpdateFact(f.ID, func(row *model.Fact) { row.ObservedAt = &future })
	if err != nil {
		t.Fatal(err)
	}
	entries, _ := s.FactClaimEntries(f.ID)
	if f.ClaimEnteredAt == nil || len(entries) != 2 || !f.ClaimEnteredAt.Equal(entries[1].EnteredAt) || model.FactTimeConflict(f) == nil {
		t.Fatal(f, entries)
	}
	f, err = s.UpdateFact(f.ID, func(row *model.Fact) { row.Title = "rename" })
	if err != nil || f.ClaimEnteredAt == nil || !f.ClaimEnteredAt.Equal(entries[1].EnteredAt) {
		t.Fatal(f, err)
	}
	if _, ok := model.FactObservationOrder(f); ok {
		t.Fatal("future observation sorted")
	}
}
