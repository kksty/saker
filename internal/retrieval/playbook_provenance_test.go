package retrieval

import (
	"path/filepath"
	"testing"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func playbookSource(t *testing.T, s *store.Store, withdrawn bool, evidence bool) model.Fact {
	t.Helper()
	title := "活跃来源"
	if withdrawn {
		title = "撤回来源"
	}
	f := model.Fact{Kind: "vuln", Title: title}
	if evidence {
		ev, err := s.AddEvidence(model.Evidence{URI: "in_1/proof.txt", Name: "proof.txt"})
		if err != nil {
			t.Fatal(err)
		}
		f.EvidenceIDs = []string{ev.ID}
	}
	out, err := s.AddFact(f)
	if err != nil {
		t.Fatal(err)
	}
	if withdrawn {
		out, err = s.WithdrawFact(out.ID, "operator", "", "fixture 撤回")
		if err != nil {
			t.Fatal(err)
		}
	}
	return out
}

func declaredPlaybook(t *testing.T, s *store.Store, title string, sources ...string) model.Playbook {
	t.Helper()
	p, _, err := s.UpsertPlaybook(model.Playbook{
		Title: title, When: "适用条件", Doc: "步骤",
		Origin: model.PlaybookFromExecutor, Status: model.PlaybookConfirmed,
		FromFactIDs: sources,
	})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func recalled(t *testing.T, s *store.Store, id string) Experience {
	t.Helper()
	for _, row := range ExperienceCandidates(s.Snapshot(), ExperienceQuery{}) {
		if row.Playbook.ID == id {
			return row
		}
	}
	t.Fatalf("playbook %s was not recalled at all", id)
	return Experience{}
}

func TestActiveSourceWithEvidenceRecallsConfirmed(t *testing.T) {
	s := ledger(t)
	src := playbookSource(t, s, false, true)
	p := declaredPlaybook(t, s, "游标注入", src.ID)
	if got := recalled(t, s, p.ID); got.Playbook.Status != model.PlaybookConfirmed {
		t.Fatalf("active source with evidence recalled as %q, want confirmed", got.Playbook.Status)
	}
	bare := playbookSource(t, s, false, false)
	p2 := declaredPlaybook(t, s, "无证据打法", bare.ID)
	if got := recalled(t, s, p2.ID); got.Playbook.Status != model.PlaybookCandidate {
		t.Fatalf("evidence-free source recalled as %q, want candidate", got.Playbook.Status)
	}
}

func TestActiveSourceKeepsThePlaybookConfirmed(t *testing.T) {
	s := ledger(t)
	src := playbookSource(t, s, false, true)
	p := declaredPlaybook(t, s, "游标注入", src.ID)
	if got := recalled(t, s, p.ID); got.Playbook.Status != model.PlaybookConfirmed {
		t.Fatalf("active source recalled as %q, want confirmed", got.Playbook.Status)
	}
}

func TestWithdrawingTheSourceDowngradesTheRecalledPlaybook(t *testing.T) {
	s := ledger(t)
	src := playbookSource(t, s, false, true)
	p := declaredPlaybook(t, s, "游标注入", src.ID)
	if got := recalled(t, s, p.ID); got.Playbook.Status != model.PlaybookConfirmed {
		t.Fatalf("fixture source was not confirmed: %q", got.Playbook.Status)
	}
	if _, err := s.WithdrawFact(src.ID, "operator", "", "来源不成立"); err != nil {
		t.Fatal(err)
	}
	if got := recalled(t, s, p.ID); got.Playbook.Status != model.PlaybookCandidate {
		t.Fatalf("a withdrawn source still recalled as %q", got.Playbook.Status)
	}
	stored, ok := s.PlaybookByID(p.ID)
	if !ok || stored.Status != model.PlaybookConfirmed {
		t.Fatalf("the stored declaration was rewritten by a read: %+v", stored)
	}
}

func TestRecallCarriesStateFlagsAndTacticReference(t *testing.T) {
	s := ledger(t)
	ownEv, err := s.AddEvidence(model.Evidence{URI: "in_1/own-proof.txt", Name: "own-proof.txt"})
	if err != nil {
		t.Fatal(err)
	}
	otherEv, err := s.AddEvidence(model.Evidence{URI: "in_1/other-proof.txt", Name: "other-proof.txt"})
	if err != nil {
		t.Fatal(err)
	}
	ownSrc, err := s.AddFact(model.Fact{Kind: "vuln", Title: "本目标来源", EntityRef: "host:own", EvidenceIDs: []string{ownEv.ID}})
	if err != nil {
		t.Fatal(err)
	}
	otherSrc, err := s.AddFact(model.Fact{Kind: "vuln", Title: "异目标来源", EntityRef: "host:other", EvidenceIDs: []string{otherEv.ID}})
	if err != nil {
		t.Fatal(err)
	}
	ownPB := declaredPlaybook(t, s, "本目标 own 打法", ownSrc.ID)
	editPB := declaredPlaybook(t, s, "待改正文 own 打法", ownSrc.ID)
	otherPB := declaredPlaybook(t, s, "异目标 own 打法", otherSrc.ID)
	in, err := s.CreateIntent(model.Intent{Title: "只打 own", InterestEntityRefs: []string{"host:own"}})
	if err != nil {
		t.Fatal(err)
	}
	recall := func() map[string]Experience {
		out := map[string]Experience{}
		for _, row := range ExperienceCandidates(s.Snapshot(), ExperienceQuery{Intent: in.ID}) {
			out[row.Playbook.ID] = row
		}
		return out
	}

	rows := recall()
	if rows[ownPB.ID].TacticReference {
		t.Fatal("same-target source was labelled as a tactic reference")
	}
	if !rows[otherPB.ID].TacticReference {
		t.Fatal("other-target source was not labelled as a tactic reference")
	}

	when := "新条件"
	doc := "新步骤"
	if _, err := s.EditPlaybook(editPB.ID, editPB.UpdatedAt, "operator", store.PlaybookEdit{When: &when, Doc: &doc}); err != nil {
		t.Fatal(err)
	}
	rows = recall()
	if !rows[editPB.ID].Playbook.ContentChanged || rows[editPB.ID].Playbook.ContentChange == "" {
		t.Fatalf("recall lost content_changed after edit: %+v", rows[editPB.ID].Playbook)
	}

	if _, err := s.WithdrawFact(otherSrc.ID, "operator", "", "来源不成立"); err != nil {
		t.Fatal(err)
	}
	rows = recall()
	if !rows[otherPB.ID].Playbook.SourceChanged || rows[otherPB.ID].Playbook.SourceChange == "" {
		t.Fatalf("recall lost source_changed after withdrawal: %+v", rows[otherPB.ID].Playbook)
	}
}

func TestCommanderNominationStaysACandidateWithGoodSources(t *testing.T) {
	s := ledger(t)
	src := playbookSource(t, s, false, true)
	p, _, err := s.UpsertPlaybook(model.Playbook{
		Title: "ThinkPHP 反序列化", When: "5.1 再试",
		Origin: model.PlaybookFromCommander, Status: model.PlaybookCandidate,
		FromFactIDs: []string{src.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := recalled(t, s, p.ID); got.Playbook.Status != model.PlaybookCandidate {
		t.Fatalf("a nomination was promoted by its sources alone: %q", got.Playbook.Status)
	}
}

func TestPlaybookListCountsAndFilterUseTheDerivedLabel(t *testing.T) {
	s := ledger(t)
	good := playbookSource(t, s, false, true)
	bad := playbookSource(t, s, false, false)
	qualified := declaredPlaybook(t, s, "合格打法", good.ID)
	unqualified := declaredPlaybook(t, s, "来源无证据的打法", bad.ID)
	if _, _, err := s.UpsertPlaybook(model.Playbook{
		Title: "提名候选", When: "w", Origin: model.PlaybookFromCommander, Status: model.PlaybookCandidate,
	}); err != nil {
		t.Fatal(err)
	}

	page, err := Playbooks(s, PlaybookQuery{Status: "confirmed"})
	if err != nil {
		t.Fatal(err)
	}
	if page.Counts[model.PlaybookConfirmed] != 1 || page.Counts[model.PlaybookCandidate] != 2 {
		t.Fatalf("counts = %v, want 1 confirmed / 2 candidates", page.Counts)
	}
	if len(page.Playbooks) != 1 || page.Playbooks[0].ID != qualified.ID {
		t.Fatalf("confirmed filter = %+v", page.Playbooks)
	}
	candidates, err := Playbooks(s, PlaybookQuery{Status: "candidate"})
	if err != nil {
		t.Fatal(err)
	}
	if len(candidates.Playbooks) != 2 {
		t.Fatalf("candidate filter = %+v", candidates.Playbooks)
	}
	for _, p := range candidates.Playbooks {
		if p.ID == unqualified.ID && p.Status != model.PlaybookCandidate {
			t.Fatalf("downgraded row kept its declaration: %+v", p)
		}
	}
	all, err := Playbooks(s, PlaybookQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if len(all.Playbooks) == 0 || all.Playbooks[0].ID != qualified.ID {
		t.Fatalf("confirmed entry did not lead: %+v", all.Playbooks)
	}
}

func TestReadingDoesNotRewriteTheStoredDeclaration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger.sqlite")
	s, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	src := playbookSource(t, s, false, true)
	p := declaredPlaybook(t, s, "读取不写回", src.ID)
	if _, err := Playbooks(s, PlaybookQuery{}); err != nil {
		t.Fatal(err)
	}
	version := p.FromFactVersions[src.ID]
	if version == 0 {
		t.Fatalf("provenance version was not recorded: %+v", p)
	}
	if _, err := s.ArchivePlaybook(p.ID, p.UpdatedAt, true, "operator"); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	got, ok := reopened.PlaybookByID(p.ID)
	if !ok {
		t.Fatal("playbook missing after reopen")
	}
	if got.Status != model.PlaybookConfirmed {
		t.Fatalf("an archive write changed the declaration: %+v", got)
	}
	if got.FromFactVersions[src.ID] != version {
		t.Fatalf("provenance versions changed: %v -> %v", version, got.FromFactVersions)
	}
}
