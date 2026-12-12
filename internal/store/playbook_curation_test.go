package store

// Curation of the playbook table: an explicit text edit, archival, restore or
// retirement is open to the operator, the commander and an executor. The tests
// below pin the two rules that make it safe to share: the edit is narrower than
// the row, and confirmation belongs to the text the executor used.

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

// An explicit edit writes only the fields it names. Everything a later
// declaration matches on — title and provenance — and every receipt already on
// the row is left exactly as written, and the edit survives a restart.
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

	after, err := s.EditPlaybook(before.ID, before.UpdatedAt, "pt_in_1", true, PlaybookEdit{When: editString("当条件 B")})
	if err != nil {
		t.Fatal(err)
	}
	if after.When != "当条件 B" {
		t.Fatalf("when = %q, want the edited text", after.When)
	}
	if after.Title != before.Title || after.Doc != before.Doc || !reflect.DeepEqual(after.Tags, before.Tags) || after.Outcome != before.Outcome {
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
	if after.Status != model.PlaybookConfirmed {
		t.Fatalf("the executor's own edit changed status to %q", after.Status)
	}
	if !after.UpdatedAt.After(before.UpdatedAt) {
		t.Fatalf("updated_at did not advance: %v -> %v", before.UpdatedAt, after.UpdatedAt)
	}
	if len(after.Curations) != 1 || after.Curations[0].Action != model.PlaybookCurateEdit ||
		after.Curations[0].By != "pt_in_1" || after.Curations[0].At.IsZero() {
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
	if !ok || stored.When != "当条件 B" || len(stored.Curations) != 1 || stored.Curations[0].Action != model.PlaybookCurateEdit {
		t.Fatalf("edit did not survive a restart: %+v ok=%v", stored, ok)
	}
}

// Confirmation belongs to the text the executor used: an operator's or the
// commander's edit of a confirmed entry drops it back to candidate, while the
// executor's own edit keeps it. Candidate and retired rows keep their status
// whoever edits them.
func TestPlaybookEditStatusFollowsWhoWroteTheText(t *testing.T) {
	s := open(t)
	mk := func(t *testing.T, title, status string) model.Playbook {
		t.Helper()
		origin := model.PlaybookFromExecutor
		if status == model.PlaybookCandidate {
			origin = model.PlaybookFromCommander
		}
		p, _, err := s.UpsertPlaybook(model.Playbook{Title: title, When: "w", Origin: origin})
		if err != nil {
			t.Fatal(err)
		}
		if status == model.PlaybookRetired {
			if _, err := s.RetirePlaybook(p.ID, time.Time{}, "operator", ""); err != nil {
				t.Fatal(err)
			}
		}
		cur, _ := s.PlaybookByID(p.ID)
		return cur
	}
	for _, tc := range []struct {
		name       string
		status     string
		by         string
		byExecutor bool
		want       string
	}{
		{"executor edits confirmed", model.PlaybookConfirmed, "pt_in_1", true, model.PlaybookConfirmed},
		{"operator edits confirmed", model.PlaybookConfirmed, "operator", false, model.PlaybookCandidate},
		{"commander edits confirmed", model.PlaybookConfirmed, "commander", false, model.PlaybookCandidate},
		{"operator edits candidate", model.PlaybookCandidate, "operator", false, model.PlaybookCandidate},
		{"executor edits candidate", model.PlaybookCandidate, "pt_in_1", true, model.PlaybookCandidate},
		{"operator edits retired", model.PlaybookRetired, "operator", false, model.PlaybookRetired},
		{"executor edits retired", model.PlaybookRetired, "pt_in_1", true, model.PlaybookRetired},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := mk(t, "打法-"+tc.name, tc.status)
			got, err := s.EditPlaybook(p.ID, p.UpdatedAt, tc.by, tc.byExecutor, PlaybookEdit{Doc: editString("新正文")})
			if err != nil {
				t.Fatal(err)
			}
			if got.Status != tc.want || got.Doc != "新正文" {
				t.Fatalf("status = %q doc = %q, want %q", got.Status, got.Doc, tc.want)
			}
		})
	}
}

// The version check is the only thing standing between two writers and a lost
// edit: a stale expected time is refused without touching the row, and an
// unknown id is absent rather than silently created.
func TestPlaybookEditRefusesStaleVersionAndUnknownID(t *testing.T) {
	s := open(t)
	p, _, err := s.UpsertPlaybook(model.Playbook{Title: "并发写法", When: "w", Doc: "old", Origin: model.PlaybookFromExecutor})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.EditPlaybook(p.ID, p.UpdatedAt.Add(time.Second), "operator", false, PlaybookEdit{Doc: editString("lost")}); !errors.Is(err, ErrPlaybookChanged) {
		t.Fatalf("stale edit = %v, want ErrPlaybookChanged", err)
	}
	stored, _ := s.PlaybookByID(p.ID)
	if stored.Doc != "old" || stored.Status != model.PlaybookConfirmed || !stored.UpdatedAt.Equal(p.UpdatedAt) || len(stored.Curations) != 0 {
		t.Fatalf("refused edit changed the row: %+v", stored)
	}

	if _, err := s.EditPlaybook("pb_missing", time.Now(), "operator", false, PlaybookEdit{Doc: editString("x")}); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unknown id = %v, want os.ErrNotExist", err)
	}
}

// Validation refuses rather than truncating: an explicit edit that is too long
// tells the writer what did not land, unlike the declaration path which clips.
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
			if _, err := s.EditPlaybook(p.ID, p.UpdatedAt, "operator", false, tc.edit); !errors.Is(err, ErrPlaybookEditInvalid) {
				t.Fatalf("err = %v, want ErrPlaybookEditInvalid", err)
			}
		})
	}
	stored, _ := s.PlaybookByID(p.ID)
	if stored.When != "w" || stored.Doc != "old" || !stored.UpdatedAt.Equal(p.UpdatedAt) || len(stored.Curations) != 0 {
		t.Fatalf("a refused edit changed the row: %+v", stored)
	}

	// The boundary itself is accepted: 300 runes of when and 4000 of doc.
	ok, err := s.EditPlaybook(p.ID, p.UpdatedAt, "operator", true, PlaybookEdit{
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

// Archive, restore and retire each leave one record; reasons travel on the
// retirement only. A retirement with no expected version skips the check, which
// is how the operator's console calls it.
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

	// No expected version: the console's retire call.
	other, _, err := s.UpsertPlaybook(model.Playbook{Title: "控制台退役", When: "w", Origin: model.PlaybookFromExecutor})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.RetirePlaybook(other.ID, time.Time{}, "operator", ""); err != nil {
		t.Fatalf("unchecked retire = %v", err)
	}

	if _, err := s.ArchivePlaybook("pb_missing", time.Now(), true, "operator"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("archive unknown = %v, want os.ErrNotExist", err)
	}
	if _, err := s.RetirePlaybook("pb_missing", time.Time{}, "operator", ""); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("retire unknown = %v, want os.ErrNotExist", err)
	}
}
