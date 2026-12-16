package model

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestEvidenceReadoutStates(t *testing.T) {
	cases := []struct {
		name       string
		fact       Fact
		evidence   int
		declared   int
		incomplete bool
		noteParts  []string
		badParts   []string
	}{
		{
			name:      "no evidence at all",
			fact:      Fact{},
			evidence:  0,
			noteParts: nil,
		},
		{
			name:     "registered only",
			fact:     Fact{EvidenceIDs: []string{"e1", "e2"}},
			evidence: 2,
		},
		{
			name: "partial preservation: 2 registered, 3 declared",
			fact: Fact{
				EvidenceIDs:     []string{"e1", "e2"},
				PendingEvidence: []string{"raw/a", "raw/b", "raw/c"},
			},
			evidence:   2,
			declared:   3,
			incomplete: true,
			noteParts:  []string{"已登记 2 份", "声明原件 3 份", "未完整保全", "声明路径（其中可能已有登记项）", "具体未登记项账本未记录，无法确定"},
			badParts:   []string{"未登记 2", "待登记", "另有声明但未登记", "收口时才登记"},
		},
		{
			name: "declared only: 0 registered, 3 declared",
			fact: Fact{
				PendingEvidence: []string{"raw/a", "raw/b", "raw/c"},
			},
			evidence:   0,
			declared:   3,
			incomplete: true,
			noteParts:  []string{"已登记 0 份", "声明原件 3 份", "可能尚未收口或保全未成功", "具体未登记项账本未记录，无法确定"},
			badParts:   []string{"收口时才登记", "未登记 3"},
		},
		{
			name: "more registered ids than declared paths is still uncertain",
			fact: Fact{
				EvidenceIDs:     []string{"e1", "e2", "e3"},
				PendingEvidence: []string{"raw/a", "raw/b"},
			},
			evidence:   3,
			declared:   2,
			incomplete: true,
			noteParts:  []string{"已登记 3 份", "未确认全部声明路径已登记", "具体未登记项账本未记录，无法确定"},
			badParts:   []string{"未完整保全", "未登记 1"},
		},
	}
	for _, tc := range cases {
		got := tc.fact.EvidenceReadout()
		if got.Evidence != tc.evidence || got.DeclaredEvidence != tc.declared ||
			got.EvidenceIncomplete != tc.incomplete {
			t.Fatalf("%s: readout = %+v, want evidence=%d declared=%d incomplete=%v",
				tc.name, got, tc.evidence, tc.declared, tc.incomplete)
		}
		if !tc.incomplete && (len(got.DeclaredEvidencePaths) != 0 || got.EvidenceNote != "") {
			t.Fatalf("%s: complete row carries pending fields: %+v", tc.name, got)
		}
		for _, want := range tc.noteParts {
			if !strings.Contains(got.EvidenceNote, want) {
				t.Fatalf("%s: note %q missing %q", tc.name, got.EvidenceNote, want)
			}
		}
		for _, bad := range tc.badParts {
			if strings.Contains(got.EvidenceNote, bad) {
				t.Fatalf("%s: note %q contains misleading %q", tc.name, got.EvidenceNote, bad)
			}
		}
	}
}

// The readout copies the declared paths and never edits the stored slice.
func TestEvidenceReadoutDoesNotMutateFact(t *testing.T) {
	paths := []string{"raw/a", "raw/b"}
	f := Fact{EvidenceIDs: []string{"e1"}, PendingEvidence: paths}
	got := f.EvidenceReadout()
	got.DeclaredEvidencePaths[0] = "changed"
	if paths[0] != "raw/a" || f.PendingEvidence[0] != "raw/a" {
		t.Fatalf("readout mutated stored pending paths: %v / %v", paths, f.PendingEvidence)
	}
}

// Old stored JSON still decodes: pending_evidence is the persisted legacy name
// for the full declared path set and its bytes are not rewritten. The model's
// own JSON keeps that stored name so persistence and old readers still decode
// it; read projections rename/expose it separately.
func TestLegacyStoredPendingJSONStillDecodesAndRoundTrips(t *testing.T) {
	var f Fact
	if err := json.Unmarshal([]byte(`{
		"id":"f_old","kind":"vuln","title":"旧行",
		"evidence_ids":["e1"],"pending_evidence":["raw/a","raw/b","raw/c"]
	}`), &f); err != nil {
		t.Fatal(err)
	}
	readout := f.EvidenceReadout()
	if readout.Evidence != 1 || readout.DeclaredEvidence != 3 || !readout.EvidenceIncomplete ||
		len(readout.DeclaredEvidencePaths) != 3 ||
		!strings.Contains(readout.EvidenceNote, "未完整保全") {
		t.Fatalf("legacy stored row readout = %+v", readout)
	}
	raw, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"pending_evidence":["raw/a","raw/b","raw/c"]`) {
		t.Fatalf("stored Fact JSON shape changed: %s", raw)
	}
}

// Refs are citations without bytes (a missing file, a URL, an artifact id).
// They are not evidence and not part of the retained resolvable-file declaration
// set: a refs-only fact has no evidence readout at all, and a fact carrying both
// keeps the declared set limited to its declared file paths.
func TestEvidenceReadoutKeepsRefsSeparateFromDeclaredOriginals(t *testing.T) {
	refsOnly := Fact{Refs: []Ref{
		{Scheme: RefFile, Locator: "raw/missing.txt"},
		{Scheme: RefURL, Locator: "https://target.example/admin"},
	}}
	got := refsOnly.EvidenceReadout()
	if got.Evidence != 0 || got.DeclaredEvidence != 0 || got.EvidenceIncomplete ||
		got.EvidenceNote != "" || len(got.DeclaredEvidencePaths) != 0 {
		t.Fatalf("refs-only readout = %+v, want an empty evidence readout", got)
	}

	both := Fact{
		EvidenceIDs:     []string{"e1"},
		PendingEvidence: []string{"raw/a", "raw/b"},
		Refs:            []Ref{{Scheme: RefFile, Locator: "raw/missing.txt"}},
	}
	got = both.EvidenceReadout()
	if got.Evidence != 1 || got.DeclaredEvidence != 2 || !got.EvidenceIncomplete ||
		len(got.DeclaredEvidencePaths) != 2 {
		t.Fatalf("mixed readout = %+v, want evidence=1 declared=2 incomplete", got)
	}
	for _, p := range got.DeclaredEvidencePaths {
		if strings.Contains(p, "missing") {
			t.Fatalf("refs leaked into declared paths: %v", got.DeclaredEvidencePaths)
		}
	}
	// The note describes the retained declared-file set only; refs are reported
	// separately by the read surfaces and never counted here.
	if strings.Contains(got.EvidenceNote, "missing") {
		t.Fatalf("note counted refs: %q", got.EvidenceNote)
	}
}
