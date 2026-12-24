package api

import (
	"strings"
	"testing"

	"github.com/kksty/saker/internal/board"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func TestInferredDeclarationIsLabelledAssumptionInBriefAndGraph(t *testing.T) {
	inferred := model.Fact{
		ID: "f_inferred", Kind: "vuln",
		DeclaredConfidence: "inferred",
		Title:              "CAS 免跳转登录面", EvidenceIDs: []string{"e1"},
	}
	observed := model.Fact{
		ID: "f_observed", Kind: "vuln",
		DeclaredConfidence: "observed",
		Title:              "同一现场的直接观察", EvidenceIDs: []string{"e1"},
	}
	undeclared := model.Fact{
		ID: "f_undeclared", Kind: "vuln",
		Title: "未声明来源的行", EvidenceIDs: []string{"e1"},
	}

	if got := renderFact(inferred); !strings.Contains(got, model.AssumptionLabel) {
		t.Fatalf("inferred row lost the label in the brief:\n%s", got)
	}
	if got := renderFact(observed); strings.Contains(got, model.AssumptionLabel) {
		t.Fatalf("observed row is labelled as an assumption:\n%s", got)
	}
	if got := renderFact(undeclared); strings.Contains(got, model.AssumptionLabel) {
		t.Fatalf("a row with no declared base was labelled as an assumption:\n%s", got)
	}

	g := board.BuildGraph(store.DB{Facts: []model.Fact{inferred, observed, undeclared}}, "")
	labels := map[string]string{}
	for _, row := range g.Facts {
		labels[row.ID] = row.Label
	}
	if labels["f_inferred"] != model.AssumptionLabel {
		t.Fatalf("graph label for the inferred row = %q, want %q", labels["f_inferred"], model.AssumptionLabel)
	}
	if labels["f_undeclared"] != "" {
		t.Fatalf("graph labelled a row with no declared base: %q", labels["f_undeclared"])
	}
	if labels["f_observed"] != "" {
		t.Fatalf("graph labelled an observed row: %q", labels["f_observed"])
	}
}
