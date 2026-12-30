package store

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
)

func editTags(tags []string) *[]string { return &tags }

func editFactIDs(ids []string) *[]string { return &ids }

func contentConfirmedRow(t *testing.T, s *Store, title, status string) (model.Playbook, model.Fact) {
	t.Helper()
	src := mustVerifiedSource(t, s, "来源-"+title)
	origin, declared := model.PlaybookFromExecutor, model.PlaybookConfirmed
	if status == model.PlaybookCandidate {
		origin, declared = model.PlaybookFromCommander, model.PlaybookCandidate
	}
	p, _, err := s.UpsertPlaybook(model.Playbook{
		Title: title, When: "当条件 A", Doc: "原来的正文", Outcome: model.PlaybookSuccess,
		Tags: []string{"product:x"}, Origin: origin, Status: declared,
		FromFactIDs: []string{src.ID}, SourceRunID: "run_1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if status == model.PlaybookRetired {
		if _, err := s.RetirePlaybook(p.ID, p.UpdatedAt, "operator", "测试退役"); err != nil {
			t.Fatal(err)
		}
		reloaded, ok := s.PlaybookByID(p.ID)
		if !ok {
			t.Fatalf("retired row %s vanished", p.ID)
		}
		p = reloaded
	}
	return p, src
}

func TestExecutorRedeclarationWithoutSourcesCannotBindOldReceiptToChangedContent(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "ledger.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	before, source := contentConfirmedRow(t, s, "来源绑定", model.PlaybookConfirmed)
	after, _, err := s.UpsertPlaybook(model.Playbook{
		ID: before.ID, Origin: model.PlaybookFromExecutor, Title: before.Title, Doc: "改过的内容",
	})
	if err != nil {
		t.Fatal(err)
	}
	if after.Status != model.PlaybookCandidate || len(before.Confirmations) != 1 || !reflect.DeepEqual(after.Confirmations, before.Confirmations) {
		t.Fatalf("未声明来源的更改获得了确认 %+v", after)
	}
	again, _, err := s.UpsertPlaybook(model.Playbook{
		ID: before.ID, Origin: model.PlaybookFromExecutor, Title: before.Title, FromFactIDs: []string{source.ID},
	})
	if err != nil || len(again.Confirmations) != 2 || !again.Confirmed(map[string]model.Fact{source.ID: source}) {
		t.Fatalf("重新确认失败 %+v %v", again, err)
	}
}

func TestExecutorRedeclarationSameContentWithoutSourcesKeepsConfirmation(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "ledger.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	before, source := contentConfirmedRow(t, s, "同内容重声明", model.PlaybookConfirmed)
	facts := model.FactIndex(s.Snapshot().Facts)
	if !before.Confirmed(facts) || len(before.Confirmations) != 1 {
		t.Fatalf("fixture not freshly confirmed: %+v", before)
	}

	same, _, err := s.UpsertPlaybook(model.Playbook{
		Title: before.Title, When: before.When, Doc: before.Doc, Outcome: before.Outcome,
		Origin: model.PlaybookFromExecutor, SourceRunID: "run_2",
	})
	if err != nil {
		t.Fatal(err)
	}
	if same.ID != before.ID || same.Status != model.PlaybookConfirmed || same.ContentVersion != before.ContentVersion ||
		len(same.Confirmations) != len(before.Confirmations) || !same.Confirmed(facts) {
		t.Fatalf("同内容无新来源重声明丢失确认：%+v", same)
	}

	changed, _, err := s.UpsertPlaybook(model.Playbook{
		Title: before.Title, When: before.When, Doc: "改过的内容", Outcome: before.Outcome,
		Origin: model.PlaybookFromExecutor, SourceRunID: "run_3",
	})
	if err != nil {
		t.Fatal(err)
	}
	if changed.ID != before.ID || changed.Status != model.PlaybookCandidate ||
		changed.ContentVersion != before.ContentVersion+1 || changed.ContentProblem() == "" ||
		len(changed.Confirmations) != len(before.Confirmations) {
		t.Fatalf("内容变化但未声明来源却保留了确认：%+v", changed)
	}

	reconfirmed, _, err := s.UpsertPlaybook(model.Playbook{
		Title: before.Title, When: before.When, Doc: "改过的内容", Outcome: before.Outcome,
		Origin: model.PlaybookFromExecutor, SourceRunID: "run_4", FromFactIDs: []string{source.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	if reconfirmed.ID != before.ID || reconfirmed.Status != model.PlaybookConfirmed ||
		len(reconfirmed.Confirmations) != len(before.Confirmations)+1 || !reconfirmed.Confirmed(facts) {
		t.Fatalf("显式有效来源未能重新确认：%+v", reconfirmed)
	}
}

func TestPlaybookEditWritesOnlyNamedFieldsAndKeepsProvenance(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger.sqlite")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	src := mustVerifiedSource(t, s, "来源事实")
	before, _, err := s.UpsertPlaybook(model.Playbook{
		Title: "复用打法", When: "当条件 A", Doc: "curl -s /a", Tags: []string{"product:x"},
		Outcome: model.PlaybookSuccess, Origin: model.PlaybookFromExecutor,
		FromFactIDs: []string{src.ID}, SourceRunID: "run_1", IntentID: "in_1",
	})
	if err != nil {
		t.Fatal(err)
	}

	after, err := s.EditPlaybook(before.ID, before.UpdatedAt, "pt_in_1", PlaybookEdit{Tags: editTags([]string{"product:y"})})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(after.Tags, []string{"product:y"}) {
		t.Fatalf("tags = %v, want the edited group", after.Tags)
	}
	if after.Title != before.Title || after.When != before.When || after.Doc != before.Doc || after.Outcome != before.Outcome {
		t.Fatalf("edit touched fields it did not name: %+v", after)
	}
	if after.Origin != model.PlaybookFromExecutor || after.IntentID != before.IntentID ||
		!reflect.DeepEqual(after.FromFactIDs, before.FromFactIDs) ||
		!reflect.DeepEqual(after.FromFactVersions, before.FromFactVersions) ||
		!reflect.DeepEqual(after.FromFactClaims, before.FromFactClaims) {
		t.Fatalf("edit rewrote provenance: %+v", after)
	}
	if after.Archived || !reflect.DeepEqual(after.Confirmations, before.Confirmations) {
		t.Fatalf("edit touched archival or receipts: %+v", after)
	}
	if after.Status != model.PlaybookConfirmed || after.ContentVersion != before.ContentVersion {
		t.Fatalf("a formatting-only edit moved status/version: %+v", after)
	}
	if !after.Confirmed(model.FactIndex(s.Snapshot().Facts)) {
		t.Fatal("a tag-only edit lost the confirmed label")
	}
	if !after.UpdatedAt.After(before.UpdatedAt) {
		t.Fatalf("updated_at did not advance: %v -> %v", before.UpdatedAt, after.UpdatedAt)
	}
	if len(after.Curations) != 1 || after.Curations[0].Action != model.PlaybookCurateEdit ||
		after.Curations[0].By != "pt_in_1" || after.Curations[0].At.IsZero() || after.Curations[0].Reason != "" {
		t.Fatalf("curation record = %+v", after.Curations)
	}

	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	stored, ok := reopened.PlaybookByID(before.ID)
	if !ok || !reflect.DeepEqual(stored.Tags, []string{"product:y"}) || len(stored.Curations) != 1 || stored.Curations[0].Action != model.PlaybookCurateEdit {
		t.Fatalf("edit did not survive a restart: %+v ok=%v", stored, ok)
	}
}

func TestPlaybookEditStatusFollowsContentAndEvidence(t *testing.T) {
	for _, tc := range []struct {
		name         string
		start        string
		by           string
		edit         func(src model.Fact) PlaybookEdit
		wantStatus   string
		wantVersion  uint64
		wantReceipts int
		wantReason   string
	}{
		{
			name:  "executor changes the applicability without new evidence",
			start: model.PlaybookConfirmed, by: "pt_in_1",
			edit:        func(model.Fact) PlaybookEdit { return PlaybookEdit{When: editString("当条件 B")} },
			wantStatus:  model.PlaybookCandidate,
			wantVersion: 1, wantReceipts: 1, wantReason: "原确认绑定旧内容",
		},
		{
			name:  "operator changes the body without new evidence",
			start: model.PlaybookConfirmed, by: "operator",
			edit:        func(model.Fact) PlaybookEdit { return PlaybookEdit{Doc: editString("操作员改的正文")} },
			wantStatus:  model.PlaybookCandidate,
			wantVersion: 1, wantReceipts: 1, wantReason: "实质性改写",
		},
		{
			name:  "commander changes the result without new evidence",
			start: model.PlaybookConfirmed, by: "commander",
			edit:        func(model.Fact) PlaybookEdit { return PlaybookEdit{Outcome: editString(model.PlaybookDeadEnd)} },
			wantStatus:  model.PlaybookCandidate,
			wantVersion: 1, wantReceipts: 1, wantReason: "实质性改写",
		},
		{
			name:  "executor re-tags a confirmed entry",
			start: model.PlaybookConfirmed, by: "pt_in_1",
			edit:       func(model.Fact) PlaybookEdit { return PlaybookEdit{Tags: editTags([]string{"product:z"})} },
			wantStatus: model.PlaybookConfirmed, wantVersion: 0, wantReceipts: 1,
		},
		{
			name:  "executor rewrites only whitespace and line endings",
			start: model.PlaybookConfirmed, by: "pt_in_1",
			edit: func(model.Fact) PlaybookEdit {
				return PlaybookEdit{When: editString("  当条件 A \r\n"), Doc: editString("原来的正文\n")}
			},
			wantStatus: model.PlaybookConfirmed, wantVersion: 0, wantReceipts: 1,
		},
		{
			name:  "executor changes a candidate body",
			start: model.PlaybookCandidate, by: "pt_in_1",
			edit:        func(model.Fact) PlaybookEdit { return PlaybookEdit{When: editString("当条件 B")} },
			wantStatus:  model.PlaybookCandidate,
			wantVersion: 1, wantReceipts: 0, wantReason: "实质性改写",
		},
		{
			name:  "commander changes a retired entry's body",
			start: model.PlaybookRetired, by: "commander",
			edit:        func(model.Fact) PlaybookEdit { return PlaybookEdit{Doc: editString("修订后的正文")} },
			wantStatus:  model.PlaybookRetired,
			wantVersion: 1, wantReceipts: 1, wantReason: "实质性改写",
		},
		{
			name:  "operator rewrites and cites the existing source",
			start: model.PlaybookConfirmed, by: "operator",
			edit: func(src model.Fact) PlaybookEdit {
				return PlaybookEdit{When: editString("当条件 B"), FromFactIDs: editFactIDs([]string{src.ID})}
			},
			wantStatus: model.PlaybookConfirmed, wantVersion: 1, wantReceipts: 2, wantReason: "按引用的来源事实重新确认",
		},
		{
			name:  "commander rewrites and cites the existing source",
			start: model.PlaybookCandidate, by: "commander",
			edit: func(src model.Fact) PlaybookEdit {
				return PlaybookEdit{When: editString("当条件 B"), FromFactIDs: editFactIDs([]string{src.ID})}
			},
			wantStatus: model.PlaybookConfirmed, wantVersion: 1, wantReceipts: 1, wantReason: "按引用的来源事实重新确认",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := open(t)
			defer s.Close()
			row, src := contentConfirmedRow(t, s, "内容规则-"+tc.name, tc.start)
			beforeReceipts := append([]model.PlaybookConfirmation(nil), row.Confirmations...)

			got, err := s.EditPlaybook(row.ID, row.UpdatedAt, tc.by, tc.edit(src))
			if err != nil {
				t.Fatal(err)
			}
			if got.Status != tc.wantStatus {
				t.Fatalf("status = %q, want %q", got.Status, tc.wantStatus)
			}
			if got.ContentVersion != tc.wantVersion {
				t.Fatalf("content version = %d, want %d", got.ContentVersion, tc.wantVersion)
			}
			if len(got.Confirmations) != tc.wantReceipts {
				t.Fatalf("receipts = %d, want %d: %+v", len(got.Confirmations), tc.wantReceipts, got.Confirmations)
			}
			for i, before := range beforeReceipts {
				if !reflect.DeepEqual(got.Confirmations[i], before) {
					t.Fatalf("receipt %d was rewritten: %+v -> %+v", i, before, got.Confirmations[i])
				}
			}
			last := got.Curations[len(got.Curations)-1]
			if last.Action != model.PlaybookCurateEdit || last.By != tc.by {
				t.Fatalf("curation = %+v", last)
			}
			if tc.wantReason == "" && last.Reason != "" {
				t.Fatalf("formatting-only edit recorded a status reason: %q", last.Reason)
			}
			if tc.wantReason != "" && !strings.Contains(last.Reason, tc.wantReason) {
				t.Fatalf("curation reason = %q, want it to contain %q", last.Reason, tc.wantReason)
			}
			facts := model.FactIndex(s.Snapshot().Facts)
			annotated := got.WithSourceState(facts)
			switch tc.wantStatus {
			case model.PlaybookConfirmed:
				if !got.Confirmed(facts) {
					t.Fatalf("confirmed row failed the derived label: %+v", annotated)
				}
				if annotated.ContentChanged {
					t.Fatalf("a bound confirmation was reported as content-changed: %+v", annotated)
				}
			case model.PlaybookCandidate:
				if got.Confirmed(facts) {
					t.Fatal("a candidate row passed the confirmed label")
				}
				if tc.start == model.PlaybookConfirmed && !annotated.ContentChanged {
					t.Fatalf("a rewritten row did not expose content_changed: %+v", annotated)
				}
			}
			if len(got.Confirmations) > len(beforeReceipts) {
				newest := got.Confirmations[len(got.Confirmations)-1]
				if newest.ContentVersion != got.ContentVersion || newest.ContentHash != got.ContentDigest() {
					t.Fatalf("new receipt does not bind the current content: %+v content v%d %s", newest, got.ContentVersion, got.ContentDigest())
				}
				if tc.edit(src).FromFactIDs != nil && newest.FromFactClaims[src.ID] != src.ClaimVersion {
					t.Fatalf("new receipt did not stamp the cited claim version: %+v", newest)
				}
			}
		})
	}
}

func TestPlaybookEditReconfirmsOnlyWithQualifiedEvidence(t *testing.T) {
	mk := func(t *testing.T, s *Store) (model.Playbook, model.Fact, model.Fact) {
		t.Helper()
		row, src := contentConfirmedRow(t, s, "依据校验", model.PlaybookConfirmed)
		other := mustVerifiedSource(t, s, "第二条来源")
		return row, src, other
	}

	t.Run("unknown fact", func(t *testing.T) {
		s := open(t)
		defer s.Close()
		row, _, _ := mk(t, s)
		if _, err := s.EditPlaybook(row.ID, row.UpdatedAt, "pt_in_1", PlaybookEdit{
			When: editString("当条件 B"), FromFactIDs: editFactIDs([]string{"f_missing"}),
		}); !errors.Is(err, ErrPlaybookEditInvalid) || !strings.Contains(err.Error(), "不存在") {
			t.Fatalf("unknown citation = %v", err)
		}
		stored, _ := s.PlaybookByID(row.ID)
		if stored.When != row.When || stored.ContentVersion != row.ContentVersion || len(stored.Curations) != 0 {
			t.Fatalf("a refused citation changed the row: %+v", stored)
		}
	})
	t.Run("note kind", func(t *testing.T) {
		s := open(t)
		defer s.Close()
		row, _, _ := mk(t, s)
		note := mustFactForTest(t, s, model.Fact{Kind: "note", Title: "线索来源", EvidenceIDs: []string{proofEvidenceForTest(t, s)}})
		if _, err := s.EditPlaybook(row.ID, row.UpdatedAt, "pt_in_1", PlaybookEdit{
			When: editString("当条件 B"), FromFactIDs: editFactIDs([]string{note.ID}),
		}); !errors.Is(err, ErrPlaybookEditInvalid) || !strings.Contains(err.Error(), "线索") {
			t.Fatalf("note citation = %v", err)
		}
	})
	t.Run("without original evidence", func(t *testing.T) {
		s := open(t)
		defer s.Close()
		row, _, _ := mk(t, s)
		bare := mustFactForTest(t, s, model.Fact{Kind: "vuln", Title: "无证据来源"})
		if _, err := s.EditPlaybook(row.ID, row.UpdatedAt, "pt_in_1", PlaybookEdit{
			When: editString("当条件 B"), FromFactIDs: editFactIDs([]string{bare.ID}),
		}); !errors.Is(err, ErrPlaybookEditInvalid) || !strings.Contains(err.Error(), "原始证据") {
			t.Fatalf("evidence-free citation = %v", err)
		}
	})
	t.Run("withdrawn fact", func(t *testing.T) {
		s := open(t)
		defer s.Close()
		row, src, _ := mk(t, s)
		if _, err := s.WithdrawFact(src.ID, "operator", "", "来源不成立"); err != nil {
			t.Fatal(err)
		}
		if _, err := s.EditPlaybook(row.ID, row.UpdatedAt, "pt_in_1", PlaybookEdit{
			When: editString("当条件 B"), FromFactIDs: editFactIDs([]string{src.ID}),
		}); !errors.Is(err, ErrPlaybookEditInvalid) || !strings.Contains(err.Error(), "撤回") {
			t.Fatalf("withdrawn citation = %v", err)
		}
	})
	t.Run("empty citation list", func(t *testing.T) {
		s := open(t)
		defer s.Close()
		row, _, _ := mk(t, s)
		if _, err := s.EditPlaybook(row.ID, row.UpdatedAt, "pt_in_1", PlaybookEdit{FromFactIDs: editFactIDs(nil)}); !errors.Is(err, ErrPlaybookEditInvalid) {
			t.Fatalf("empty citation = %v", err)
		}
	})
	t.Run("duplicate citation ids", func(t *testing.T) {
		s := open(t)
		defer s.Close()
		row, src, _ := mk(t, s)
		if _, err := s.EditPlaybook(row.ID, row.UpdatedAt, "pt_in_1", PlaybookEdit{
			FromFactIDs: editFactIDs([]string{src.ID, src.ID}),
		}); !errors.Is(err, ErrPlaybookEditInvalid) {
			t.Fatalf("duplicate citation = %v", err)
		}
	})
	t.Run("retired row cannot be re-confirmed", func(t *testing.T) {
		s := open(t)
		defer s.Close()
		row, src := contentConfirmedRow(t, s, "退役不复确认", model.PlaybookRetired)
		if _, err := s.EditPlaybook(row.ID, row.UpdatedAt, "pt_in_1", PlaybookEdit{
			FromFactIDs: editFactIDs([]string{src.ID}),
		}); !errors.Is(err, ErrPlaybookEditInvalid) || !strings.Contains(err.Error(), "退役") {
			t.Fatalf("retired re-confirmation = %v", err)
		}
	})
}

func mustFactForTest(t *testing.T, s *Store, f model.Fact) model.Fact {
	t.Helper()
	out, err := s.AddFact(f)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func proofEvidenceForTest(t *testing.T, s *Store) string {
	t.Helper()
	ev, err := s.AddEvidence(model.Evidence{IntentID: "in_1", URI: "in_1/proof.txt", Name: "proof.txt"})
	if err != nil {
		t.Fatal(err)
	}
	return ev.ID
}

func TestPlaybookEditRefusesStaleVersionAndUnknownID(t *testing.T) {
	s := open(t)
	p, _, err := s.UpsertPlaybook(model.Playbook{Title: "并发写法", When: "w", Doc: "old", Origin: model.PlaybookFromExecutor})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.EditPlaybook(p.ID, p.UpdatedAt.Add(time.Second), "operator", PlaybookEdit{Doc: editString("lost")}); !errors.Is(err, ErrPlaybookChanged) {
		t.Fatalf("stale edit = %v, want ErrPlaybookChanged", err)
	}
	stored, _ := s.PlaybookByID(p.ID)
	if stored.Doc != "old" || stored.Status != p.Status || !stored.UpdatedAt.Equal(p.UpdatedAt) || len(stored.Curations) != 0 {
		t.Fatalf("refused edit changed the row: %+v", stored)
	}

	if _, err := s.EditPlaybook("pb_missing", time.Now(), "operator", PlaybookEdit{Doc: editString("x")}); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unknown id = %v, want os.ErrNotExist", err)
	}
}

func TestPlaybookEditValidatesBeforeWriting(t *testing.T) {
	s := open(t)
	p, _, err := s.UpsertPlaybook(model.Playbook{Title: "边界写法", When: "w", Doc: "old", Origin: model.PlaybookFromExecutor})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		edit PlaybookEdit
	}{
		{"empty when", PlaybookEdit{When: editString("   ")}},
		{"when too long", PlaybookEdit{When: editString(strings.Repeat("长", 301))}},
		{"doc too long", PlaybookEdit{Doc: editString(strings.Repeat("x", 4001))}},
		{"unknown outcome", PlaybookEdit{Outcome: editString("maybe")}},
		{"no editable field", PlaybookEdit{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := s.EditPlaybook(p.ID, p.UpdatedAt, "operator", tc.edit); !errors.Is(err, ErrPlaybookEditInvalid) {
				t.Fatalf("err = %v, want ErrPlaybookEditInvalid", err)
			}
		})
	}
	stored, _ := s.PlaybookByID(p.ID)
	if stored.When != "w" || stored.Doc != "old" || !stored.UpdatedAt.Equal(p.UpdatedAt) || len(stored.Curations) != 0 {
		t.Fatalf("a refused edit changed the row: %+v", stored)
	}

	ok, err := s.EditPlaybook(p.ID, p.UpdatedAt, "operator", PlaybookEdit{
		When: editString(strings.Repeat("长", 300)), Doc: editString(strings.Repeat("x", 4000)), Tags: editTags(nil),
	})
	if err != nil {
		t.Fatal(err)
	}
	if stored := ok.When; len([]rune(stored)) != 300 {
		t.Fatalf("boundary when = %d runes", len([]rune(stored)))
	}
	if len(ok.Tags) != 0 {
		t.Fatalf("an empty tags list must clear the group: %v", ok.Tags)
	}
}

func TestPlaybookArchiveAndRetireAppendCurationRecords(t *testing.T) {
	s := open(t)
	p, _, err := s.UpsertPlaybook(model.Playbook{Title: "可整理打法", When: "w", Origin: model.PlaybookFromExecutor})
	if err != nil {
		t.Fatal(err)
	}
	archived, err := s.ArchivePlaybook(p.ID, p.UpdatedAt, true, "commander")
	if err != nil {
		t.Fatal(err)
	}
	restored, err := s.ArchivePlaybook(p.ID, archived.UpdatedAt, false, "pt_in_2")
	if err != nil {
		t.Fatal(err)
	}
	if len(restored.Curations) != 2 ||
		restored.Curations[0].Action != model.PlaybookCurateArchive || restored.Curations[0].By != "commander" ||
		restored.Curations[1].Action != model.PlaybookCurateRestore || restored.Curations[1].By != "pt_in_2" {
		t.Fatalf("archive curations = %+v", restored.Curations)
	}

	if _, err := s.RetirePlaybook(p.ID, restored.UpdatedAt.Add(time.Second), "operator", "理由"); !errors.Is(err, ErrPlaybookChanged) {
		t.Fatalf("stale retire = %v, want ErrPlaybookChanged", err)
	}
	if cur, _ := s.PlaybookByID(p.ID); cur.Status == model.PlaybookRetired || len(cur.Curations) != 2 {
		t.Fatalf("refused retire changed the row: %+v", cur)
	}
	retired, err := s.RetirePlaybook(p.ID, restored.UpdatedAt, "pt_in_2", "入口已修")
	if err != nil {
		t.Fatal(err)
	}
	last := retired.Curations[len(retired.Curations)-1]
	if last.Action != model.PlaybookCurateRetire || last.Reason != "入口已修" || last.By != "pt_in_2" || last.At.IsZero() {
		t.Fatalf("retire curation = %+v", last)
	}

	other, _, err := s.UpsertPlaybook(model.Playbook{Title: "控制台退役", When: "w", Origin: model.PlaybookFromExecutor})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.RetirePlaybook(other.ID, time.Time{}, "operator", ""); !errors.Is(err, ErrPlaybookEditInvalid) {
		t.Fatalf("unchecked retire = %v", err)
	}

	if _, err := s.ArchivePlaybook("pb_missing", time.Now(), true, "operator"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("archive unknown = %v, want os.ErrNotExist", err)
	}
	if _, err := s.RetirePlaybook("pb_missing", time.Time{}, "operator", ""); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("retire unknown = %v, want os.ErrNotExist", err)
	}
}

func TestArchiveRestorePreservesProvenanceAndConfirmation(t *testing.T) {
	s := open(t)
	p, _ := contentConfirmedRow(t, s, "归档保全", model.PlaybookConfirmed)
	var err error
	if p, err = s.EditPlaybook(p.ID, p.UpdatedAt, "pt_in_1", PlaybookEdit{Tags: editTags([]string{"product:kept"})}); err != nil {
		t.Fatal(err)
	}

	archived, err := s.ArchivePlaybook(p.ID, p.UpdatedAt, true, "operator")
	if err != nil {
		t.Fatal(err)
	}
	restored, err := s.ArchivePlaybook(p.ID, archived.UpdatedAt, false, "pt_in_1")
	if err != nil {
		t.Fatal(err)
	}
	if restored.Archived {
		t.Fatal("restore left the row archived")
	}
	if restored.ContentVersion != p.ContentVersion || !reflect.DeepEqual(restored.Confirmations, p.Confirmations) {
		t.Fatalf("archive/restore rewrote content or receipts: %+v", restored)
	}
	if !reflect.DeepEqual(restored.FromFactIDs, p.FromFactIDs) || !reflect.DeepEqual(restored.FromFactClaims, p.FromFactClaims) ||
		!reflect.DeepEqual(restored.FromFactVersions, p.FromFactVersions) {
		t.Fatalf("archive/restore rewrote provenance: %+v", restored)
	}
	if len(restored.Curations) != len(p.Curations)+2 || !reflect.DeepEqual(restored.Curations[:len(p.Curations)], p.Curations) {
		t.Fatalf("archive/restore changed the prior curation history: %+v", restored.Curations)
	}
	if restored.Curations[len(restored.Curations)-2].Action != model.PlaybookCurateArchive ||
		restored.Curations[len(restored.Curations)-1].Action != model.PlaybookCurateRestore {
		t.Fatalf("archive/restore curations = %+v", restored.Curations)
	}
	if !restored.Confirmed(model.FactIndex(s.Snapshot().Facts)) {
		t.Fatal("a restored row lost the confirmation it already had")
	}
}

func TestExecutorRedeclarationBindsTheNewContentVersion(t *testing.T) {
	s := open(t)
	src := mustVerifiedSource(t, s, "来源事实")
	p, _, err := s.UpsertPlaybook(model.Playbook{
		Title: "重新声明", When: "当条件 A", Doc: "第一步", Origin: model.PlaybookFromExecutor,
		FromFactIDs: []string{src.ID}, SourceRunID: "run_1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if p.ContentVersion != 0 || len(p.Confirmations) != 1 || p.Confirmations[0].ContentVersion != 0 || p.Confirmations[0].ContentHash != p.ContentDigest() {
		t.Fatalf("initial binding = %+v v%d", p.Confirmations, p.ContentVersion)
	}

	updated, _, err := s.UpsertPlaybook(model.Playbook{
		Title: p.Title, Doc: "第二步", Origin: model.PlaybookFromExecutor,
		FromFactIDs: []string{src.ID}, SourceRunID: "run_2",
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.ContentVersion != 1 || len(updated.Confirmations) != 2 {
		t.Fatalf("changed declaration = v%d receipts %+v", updated.ContentVersion, updated.Confirmations)
	}
	if !reflect.DeepEqual(updated.Confirmations[0], p.Confirmations[0]) {
		t.Fatal("re-declaration rewrote the old receipt")
	}
	last := updated.Confirmations[1]
	if last.ContentVersion != 1 || last.ContentHash != updated.ContentDigest() {
		t.Fatalf("new receipt does not bind the new content: %+v", last)
	}
	if !updated.Confirmed(model.FactIndex(s.Snapshot().Facts)) {
		t.Fatal("the executor's re-declaration did not confirm the new content")
	}

	same, _, err := s.UpsertPlaybook(model.Playbook{
		Title: p.Title, Doc: "第二步", Origin: model.PlaybookFromExecutor,
		FromFactIDs: []string{src.ID}, SourceRunID: "run_2",
	})
	if err != nil {
		t.Fatal(err)
	}
	if same.ContentVersion != 1 || len(same.Confirmations) != 2 {
		t.Fatalf("identical re-declaration duplicated the receipt: v%d %+v", same.ContentVersion, same.Confirmations)
	}
}
