package retrieval

import (
	"testing"

	"github.com/kksty/saker/internal/model"
)

func TestPlaybookTagFilterUsesCanonicalKey(t *testing.T) {
	s := ledger(t)
	p, _, err := s.UpsertPlaybook(model.Playbook{
		Title: "tagged", When: "条件", Tags: []string{" Redis "},
		Origin: model.PlaybookFromCommander, Status: model.PlaybookCandidate,
	})
	if err != nil {
		t.Fatal(err)
	}
	page, err := Playbooks(s, PlaybookQuery{Tag: "  rEdIs  "})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Playbooks) != 1 || page.Playbooks[0].ID != p.ID {
		t.Fatalf("trimmed/case-folded tag filter = %+v, want %s", page.Playbooks, p.ID)
	}
}
