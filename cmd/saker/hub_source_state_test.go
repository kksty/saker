package main

import (
	"path/filepath"
	"testing"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/project"
	"github.com/kksty/saker/internal/store"
	"github.com/kksty/saker/internal/vulnlib"
)

// The vulnerability library is a frozen copy: it must carry the read-time
// provenance class so a missing proof is never shown as the dynamic default
// after the project is gone, and a legacy observed/dynamic copy stays marked as
// legacy rather than becoming a declaration.
func TestRecordVulnCarriesSourceStates(t *testing.T) {
	lib, err := vulnlib.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	p := &project.Project{
		Manifest: project.Manifest{ID: "p_1", Name: "proj"},
		CaseDir:  t.TempDir(),
		Store:    st,
	}
	h := &hub{vulns: lib}
	h.recordVuln(p, model.Fact{
		ID: "f_explicit", Kind: "vuln", Title: "显式声明",
		DeclaredConfidence: "observed", ConfidenceSource: model.ValueSourceDeclared,
		Proof: "static", ProofSource: model.ValueSourceDeclared,
	}, nil)
	h.recordVuln(p, model.Fact{
		ID: "f_legacy", Kind: "vuln", Title: "旧行",
		DeclaredConfidence: "observed", Proof: "dynamic",
	}, nil)
	h.recordVuln(p, model.Fact{
		ID: "f_empty", Kind: "vuln", Title: "未声明",
	}, nil)

	bySource := map[string]vulnlib.Entry{}
	for _, e := range lib.List("p_1", "", 10) {
		bySource[e.SourceID] = e
	}
	if got := bySource["f_explicit"]; got.ConfidenceState != model.ValueStateDeclared ||
		got.ProofState != model.ValueStateDeclared || got.Proof != "static" {
		t.Fatalf("explicit entry = %+v", got)
	}
	if got := bySource["f_legacy"]; got.ConfidenceState != model.ValueStateLegacyUnrecorded ||
		got.ProofState != model.ValueStateLegacyUnrecorded {
		t.Fatalf("legacy entry = %+v", got)
	}
	if got := bySource["f_empty"]; got.ConfidenceState != model.ValueStateNotRecorded ||
		got.ProofState != model.ValueStateNotRecorded || got.Proof != "" {
		t.Fatalf("unrecorded entry = %+v", got)
	}
}
