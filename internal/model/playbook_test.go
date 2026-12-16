package model

import (
	"strings"
	"testing"
	"time"
)

// One predicate answers "may this playbook be called confirmed". These tests pin
// the ways its sources can fail and the one way they can pass; every reader
// (prompt, recall, KB list, board, detail endpoint) derives its label from it.
// A source carries no review status since 4.1: existence, the bound claim
// version, kind, evidence and withdrawal are the whole rule.

func confirmedPlaybook(sources ...string) Playbook {
	return Playbook{Title: "tactic", Status: PlaybookConfirmed, FromFactIDs: sources}
}

// boundPlaybook is the new-write shape: the confirmation records the claim
// version it accepted from each cited source.
func boundPlaybook(facts map[string]Fact, sources ...string) Playbook {
	p := confirmedPlaybook(sources...)
	p.FromFactClaims = map[string]uint64{}
	for _, id := range sources {
		if f, ok := facts[id]; ok {
			p.FromFactClaims[id] = f.ClaimVersion
		}
	}
	return p
}

func sourceFact(id string, evidence bool) Fact {
	f := Fact{ID: id, Kind: "vuln", Title: id, ClaimVersion: 1}
	if evidence {
		f.EvidenceIDs = []string{"ev_" + id}
	}
	return f
}

func withdrawnSource(id string, evidence bool) Fact {
	f := sourceFact(id, evidence)
	at := f.CreatedAt
	f.RetractedAt = &at
	f.RetractedBy = "operator"
	f.RetractionReason = "not a real observation"
	return f
}

// A source that is not in the ledger cannot support anything: the row must not
// be labelled confirmed just because the writer cited an id-shaped string.
func TestSourceProblemNamesAMissingSourceFact(t *testing.T) {
	facts := FactIndex([]Fact{sourceFact("f_present", true)})
	p := boundPlaybook(facts, "f_present", "f_gone")
	problem := p.SourceProblem(facts)
	if problem == "" || !strings.Contains(problem, "f_gone") {
		t.Fatalf("missing source not named: %q", problem)
	}
	if p.Confirmed(facts) {
		t.Fatal("a playbook with a missing source was reported confirmed")
	}
}

// A withdrawn source fails; the reason says so. Withdrawal is the only state a
// fact carries, so this is the whole "unusable source" branch.
func TestSourceProblemRejectsWithdrawnSource(t *testing.T) {
	facts := FactIndex([]Fact{withdrawnSource("f_1", true)})
	p := boundPlaybook(facts, "f_1")
	problem := p.SourceProblem(facts)
	if problem == "" || !strings.Contains(problem, "f_1") || !strings.Contains(problem, "撤回") {
		t.Fatalf("withdrawn source passed with evidence: %q", problem)
	}
	if p.Confirmed(facts) {
		t.Fatal("a withdrawn source still confirmed the playbook")
	}
}

// The confirmation binds to the assertion version it accepted. A source that
// was corrected afterwards no longer backs the stored label, and a confirmation
// that recorded no version is unknown, not assumed current.
func TestSourceProblemChecksTheBoundClaimVersion(t *testing.T) {
	moved := sourceFact("f_moved", true)
	moved.ClaimVersion = 2
	facts := FactIndex([]Fact{moved})
	p := Playbook{Title: "tactic", Status: PlaybookConfirmed, FromFactIDs: []string{"f_moved"}, FromFactClaims: map[string]uint64{"f_moved": 1}}
	if problem := p.SourceProblem(facts); problem == "" || !strings.Contains(problem, "v2") {
		t.Fatalf("moved source version not named: %q", problem)
	}
	unbound := confirmedPlaybook("f_moved")
	if problem := unbound.SourceProblem(facts); problem == "" || !strings.Contains(problem, "版本未知") {
		t.Fatalf("missing binding not named: %q", problem)
	}
	if unbound.Confirmed(facts) || p.Confirmed(facts) {
		t.Fatal("an unbound or stale confirmation was reported confirmed")
	}
}

// The confirmation survives a corrected-but-current source: the test above
// would otherwise be satisfied by never confirming anything.
func TestSourceProblemAcceptsTheBoundCurrentVersion(t *testing.T) {
	facts := FactIndex([]Fact{sourceFact("f_1", true)})
	p := boundPlaybook(facts, "f_1")
	if problem := p.SourceProblem(facts); problem != "" {
		t.Fatalf("current bound source rejected: %q", problem)
	}
	if !p.Confirmed(facts) {
		t.Fatal("a qualified source was not confirmed")
	}
}

// T6: A playbook whose source exists, matches its bound claim version, carries
// evidence, and is not withdrawn is confirmed; withdrawing the source
// immediately downgrades Confirmed() to false without rewriting the row.
func TestPlaybookConfirmedAllowsPlainSourceAndDowngradesOnWithdraw(t *testing.T) {
	facts := FactIndex([]Fact{sourceFact("f_1", true)})
	p := boundPlaybook(facts, "f_1")
	if problem := p.SourceProblem(facts); problem != "" {
		t.Fatalf("plain source with evidence rejected: %q", problem)
	}
	if !p.Confirmed(facts) {
		t.Fatal("plain source with evidence was not confirmed")
	}
	withdrawn := FactIndex([]Fact{withdrawnSource("f_1", true)})
	if p.Confirmed(withdrawn) {
		t.Fatal("withdrawn source still confirmed the playbook")
	}
	note := sourceFact("f_note", true)
	note.Kind = "note"
	noteFacts := FactIndex([]Fact{note})
	pNote := boundPlaybook(noteFacts, "f_note")
	if problem := pNote.SourceProblem(noteFacts); problem == "" || !strings.Contains(problem, "线索") {
		t.Fatalf("note source with evidence did not report clue refusal: %q", problem)
	}
	if pNote.Confirmed(noteFacts) {
		t.Fatal("note source with evidence confirmed the playbook")
	}
}

// A claim without bytes is still not proof of the tactic: the writer only
// asserted it.
func TestSourceProblemRequiresEvidence(t *testing.T) {
	facts := FactIndex([]Fact{sourceFact("f_1", false)})
	p := boundPlaybook(facts, "f_1")
	problem := p.SourceProblem(facts)
	if problem == "" || !strings.Contains(problem, "证据") {
		t.Fatalf("evidence-free source passed: %q", problem)
	}
	if p.Confirmed(facts) {
		t.Fatal("a source without evidence confirmed the playbook")
	}
}

// One bad source is enough to downgrade the whole row: confirmation is not
// partial, and the first bad source in the declared order is the reason.
func TestOneBadSourceDowngradesTheWholePlaybook(t *testing.T) {
	facts := FactIndex([]Fact{
		sourceFact("f_good", true),
		withdrawnSource("f_bad", true),
	})
	p := boundPlaybook(facts, "f_good", "f_bad")
	if problem := p.SourceProblem(facts); problem == "" {
		t.Fatal("a partial source set was accepted")
	}
	if p.Confirmed(facts) {
		t.Fatal("partial confirmation was reported as confirmed")
	}
}

func TestConfirmedAcceptsOnlyQualifiedSources(t *testing.T) {
	facts := FactIndex([]Fact{
		sourceFact("f_1", true),
		sourceFact("f_2", true),
	})
	p := boundPlaybook(facts, "f_1", "f_2")
	if problem := p.SourceProblem(facts); problem != "" {
		t.Fatalf("qualified sources were rejected: %q", problem)
	}
	if !p.Confirmed(facts) {
		t.Fatal("a fully qualified playbook was not confirmed")
	}
	// The writer's declared status is part of the answer: a commander nomination
	// never becomes confirmed just because its sources are good.
	candidate := p
	candidate.Status = PlaybookCandidate
	if candidate.Confirmed(facts) {
		t.Fatal("a candidate became confirmed from its sources alone")
	}
}

// WithSourceState annotates a copy: a confirmation that no longer rests on the
// current claims is visible as SourceChanged, while the stored declaration is
// left untouched.
func TestWithSourceStateMarksAStaleConfirmation(t *testing.T) {
	moved := sourceFact("f_1", true)
	moved.ClaimVersion = 2
	p := Playbook{Title: "tactic", Status: PlaybookConfirmed, FromFactIDs: []string{"f_1"}, FromFactClaims: map[string]uint64{"f_1": 1}}
	annotated := p.WithSourceState(FactIndex([]Fact{moved}))
	if !annotated.SourceChanged || annotated.SourceChange == "" {
		t.Fatalf("stale confirmation not marked: %+v", annotated)
	}
	if p.SourceChanged || p.SourceChange != "" {
		t.Fatal("WithSourceState wrote back into the stored row")
	}
	current := p
	current.FromFactClaims = map[string]uint64{"f_1": 2}
	if annotated := current.WithSourceState(FactIndex([]Fact{moved})); annotated.SourceChanged {
		t.Fatalf("current confirmation marked stale: %+v", annotated)
	}
}

// The executor records a tactic it just discovered; without a provenance the
// label must stay a candidate. Zero sources is the same answer: the row is kept
// and recalled, but never labelled confirmed.
func TestZeroSourcePlaybookIsNeverConfirmed(t *testing.T) {
	facts := FactIndex(nil)
	p := confirmedPlaybook()
	if p.Confirmed(facts) {
		t.Fatal("a playbook without any source was confirmed")
	}
	if problem := p.SourceProblem(facts); problem != "" {
		t.Fatalf("no sources is not a per-source problem: %q", problem)
	}
}

// contentBoundPlaybook is a row confirmed the way the store writes it: the
// newest receipt binds both the source claim versions and the content version
// and digest that existed at confirmation time.
func contentBoundPlaybook(facts map[string]Fact, sources []string) Playbook {
	p := Playbook{
		Title: "tactic", When: "当条件 A", Doc: "curl /a", Outcome: PlaybookSuccess,
		Status: PlaybookConfirmed, FromFactIDs: sources,
		FromFactClaims: map[string]uint64{},
	}
	for _, id := range sources {
		if f, ok := facts[id]; ok {
			p.FromFactClaims[id] = f.ClaimVersion
		}
	}
	p.Confirmations = []PlaybookConfirmation{{
		At: time.Unix(1, 0), Origin: PlaybookFromExecutor,
		FromFactIDs:    append([]string(nil), sources...),
		FromFactClaims: copyClaimVersions(p.FromFactClaims),
		ContentVersion: p.ContentVersion, ContentHash: p.ContentDigest(),
	}}
	return p
}

func copyClaimVersions(in map[string]uint64) map[string]uint64 {
	out := make(map[string]uint64, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// The canonical text is the formatting layer of the content version: line
// endings, blank lines and redundant whitespace do not make a new assertion,
// while moving a line break or changing any of When/Doc/Outcome does. The
// fallback is deliberately conservative (a Unicode spelling difference hashes
// differently) because a false "changed" only asks for one re-confirmation,
// while a false "same" would keep a confirmation on content it never covered.
func TestPlaybookContentDigestSeparatesFormattingFromAssertion(t *testing.T) {
	formatOnly := [][2]string{
		{"  curl -s   /a  ", "curl -s /a"},
		{"a\r\nb\r\n", "a\nb"},
		{"a\n\n\nb", "a\nb"},
		{"a\t b", "a b"},
	}
	for _, pair := range formatOnly {
		if CanonicalPlaybookText(pair[0]) != CanonicalPlaybookText(pair[1]) {
			t.Fatalf("formatting-only difference treated as substantive: %q vs %q", pair[0], pair[1])
		}
	}
	assertionChanges := [][2]string{
		{"a\nb", "a b"}, // line break position is prose structure, not whitespace padding
		{"curl -s /a", "curl -s /b"},
		{"当条件 A", "当条件 B"},
	}
	for _, pair := range assertionChanges {
		if CanonicalPlaybookText(pair[0]) == CanonicalPlaybookText(pair[1]) {
			t.Fatalf("assertion change normalised away: %q vs %q", pair[0], pair[1])
		}
	}
	base := PlaybookContentDigest("当条件 A", "curl /a", PlaybookSuccess)
	if base != PlaybookContentDigest(" 当条件 A\r\n", "curl   /a ", PlaybookSuccess) {
		t.Fatal("formatting-only rewrite changed the content digest")
	}
	for name, digest := range map[string]string{
		"when":    PlaybookContentDigest("当条件 B", "curl /a", PlaybookSuccess),
		"doc":     PlaybookContentDigest("当条件 A", "curl /b", PlaybookSuccess),
		"outcome": PlaybookContentDigest("当条件 A", "curl /a", PlaybookDeadEnd),
	} {
		if digest == base {
			t.Fatalf("changing %s did not change the content digest", name)
		}
	}
}

// Confirmation belongs to a content version: a substantive rewrite moves the
// version, so the newest receipt no longer covers the row even when every source
// is still qualified. This is the bug the rule exists to close — an edit that
// changed the applicability without new evidence cannot keep the confirmed label.
func TestConfirmedRequiresTheBoundContentVersion(t *testing.T) {
	facts := FactIndex([]Fact{sourceFact("f_1", true)})
	p := contentBoundPlaybook(facts, []string{"f_1"})
	if !p.Confirmed(facts) || p.ContentProblem() != "" {
		t.Fatalf("freshly bound content was not confirmed: %+v", p.ContentProblem())
	}

	rewritten := p
	rewritten.When = "当条件 B"
	rewritten.ContentVersion = p.ContentVersion + 1
	if rewritten.Confirmed(facts) {
		t.Fatal("content rewritten without a new receipt kept the confirmed label")
	}
	problem := rewritten.ContentProblem()
	if !strings.Contains(problem, "旧内容") || !strings.Contains(problem, "v1") {
		t.Fatalf("content change not explained: %q", problem)
	}
	annotated := rewritten.WithSourceState(facts)
	if !annotated.ContentChanged || annotated.ContentChange == "" {
		t.Fatalf("content change not exposed for reading: %+v", annotated)
	}
	if rewritten.ContentChanged || rewritten.ContentChange != "" {
		t.Fatal("WithSourceState wrote back into the stored row")
	}
	if annotated.SourceChanged {
		t.Fatal("a content-only change was reported as a source change")
	}

	// The receipt is still the one written at confirmation time: history is
	// append-only, so the old binding must survive the rewrite untouched.
	if len(rewritten.Confirmations) != 1 || rewritten.Confirmations[0].ContentVersion != p.ContentVersion || rewritten.Confirmations[0].ContentHash != p.ContentDigest() {
		t.Fatalf("the old receipt was rewritten: %+v", rewritten.Confirmations)
	}
}

// The digest is part of the binding, not only the version counter: a receipt
// that names the same version but a different content digest cannot confirm the
// row (this is what protects against any path that rewrites text without bumping
// the version).
func TestConfirmedRejectsAReceiptForAnotherDigest(t *testing.T) {
	facts := FactIndex([]Fact{sourceFact("f_1", true)})
	p := contentBoundPlaybook(facts, []string{"f_1"})
	tampered := p
	tampered.Confirmations = append([]PlaybookConfirmation(nil), p.Confirmations...)
	tampered.Confirmations[0].ContentHash = PlaybookContentDigest("别的内容", "", PlaybookSuccess)
	if tampered.Confirmed(facts) {
		t.Fatal("a receipt for different content still confirmed the row")
	}
	if problem := tampered.ContentProblem(); !strings.Contains(problem, "当前内容已不是") {
		t.Fatalf("digest mismatch not explained: %q", problem)
	}
}

// Legacy receipts predate content versioning. They carry no content hash and the
// row's ContentVersion starts at 0, so "no observed substantive rewrite" is the
// honest reading: the source rule alone still decides. Once the row has been
// rewritten under versioning, an unbound receipt can no longer cover it and the
// label must fail even though the row is otherwise source-qualified.
func TestLegacyConfirmationWithoutContentBinding(t *testing.T) {
	facts := FactIndex([]Fact{sourceFact("f_1", true)})
	legacy := contentBoundPlaybook(facts, []string{"f_1"})
	legacy.Confirmations = []PlaybookConfirmation{{
		At: time.Unix(1, 0), Origin: PlaybookFromExecutor,
		FromFactIDs: []string{"f_1"}, FromFactClaims: copyClaimVersions(legacy.FromFactClaims),
	}}
	if problem := legacy.ContentProblem(); problem != "" {
		t.Fatalf("a legacy receipt on unversioned content was treated as stale: %q", problem)
	}
	if !legacy.Confirmed(facts) {
		t.Fatal("a legacy confirmation lost its label before any rewrite")
	}

	rewritten := legacy
	rewritten.When = "当条件 B"
	rewritten.ContentVersion = 1
	if rewritten.Confirmed(facts) {
		t.Fatal("an unbound legacy receipt covered content rewritten under versioning")
	}
	if problem := rewritten.ContentProblem(); !strings.Contains(problem, "没有绑定内容版本") {
		t.Fatalf("legacy rewrite not explained: %q", problem)
	}
}

// A row declared before confirmation receipts existed has nothing to compare.
// It falls back to the source-only reading rather than losing every historical
// label on upgrade; the first substantive rewrite through the store drops it to
// candidate and writes versioned receipts from then on.
func TestPlaybookWithoutAnyReceiptFallsBackToSourceRule(t *testing.T) {
	facts := FactIndex([]Fact{sourceFact("f_1", true)})
	p := Playbook{
		Title: "tactic", Status: PlaybookConfirmed, FromFactIDs: []string{"f_1"},
		FromFactClaims: map[string]uint64{"f_1": 1},
	}
	if p.ContentProblem() != "" {
		t.Fatalf("a receipt-less legacy row reported a content problem: %q", p.ContentProblem())
	}
	if !p.Confirmed(facts) {
		t.Fatal("a receipt-less legacy row with a qualified source was not confirmed")
	}
}
