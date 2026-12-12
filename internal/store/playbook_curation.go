package store

// Curation of the playbook table: an explicit text edit, archival, restore or
// retirement. All three writers (operator, commander, executor) may do all of
// them, on any entry of the project, and each act appends one
// PlaybookCuration so the ledger says who changed what, when and why.
//
// The edit is narrower than the row: title, origin, source fields, status,
// pattern, required tags, archival and confirmation receipts are not writable
// here. Title is the key an executor's next declaration matches on
// (playbookIndexLocked), so renaming an entry would silently fork it.

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/kksty/saker/internal/model"
)

// ErrPlaybookEditInvalid means the patch cannot be stored as asked. Nothing is
// truncated: an explicit edit that is too long is refused, so the writer learns
// what did not land (the declaration path clips instead).
var ErrPlaybookEditInvalid = errors.New("战场知识修改无效")

// Playbook text limits. They are the same caps the declaration path clips to.
const (
	maxPlaybookWhenRunes = 300
	maxPlaybookDocRunes  = 4000
)

// PlaybookEdit is one explicit patch of an entry's text. A nil field means "not
// in the request": only the fields the caller names are written. Tags replace as
// a group (an empty list clears them) and Doc may be cleared to "".
type PlaybookEdit struct {
	When    *string
	Doc     *string
	Tags    *[]string
	Outcome *string
}

// Empty reports whether the patch names nothing it may write.
func (e PlaybookEdit) Empty() bool {
	return e.When == nil && e.Doc == nil && e.Tags == nil && e.Outcome == nil
}

// EditPlaybook rewrites one entry's text under an explicit version check.
// byExecutor says the writer is the executor that ran the tactic; it is what
// decides whether a confirmed row keeps its label (see below).
//
// Confirmation belongs to the text the executor used. An operator's or the
// commander's edit of a confirmed entry therefore drops it back to candidate;
// the executor's own edit keeps the status, and the next declaration of the same
// title returns to confirmed through the normal upsert. Candidate and retired
// entries keep their status whoever edits them.
func (s *Store) EditPlaybook(id string, expected time.Time, by string, byExecutor bool, edit PlaybookEdit) (model.Playbook, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if idx := s.playbookIndexByIDLocked(id); idx >= 0 {
		cur := &s.db.Playbooks[idx]
		if err := validatePlaybookEdit(edit); err != nil {
			return model.Playbook{}, err
		}
		if !cur.UpdatedAt.Equal(expected) {
			return model.Playbook{}, ErrPlaybookChanged
		}
		now := time.Now()
		if edit.When != nil {
			cur.When = strings.TrimSpace(*edit.When)
		}
		if edit.Doc != nil {
			cur.Doc = strings.TrimSpace(*edit.Doc)
		}
		if edit.Tags != nil {
			cur.Tags = cleanTags(*edit.Tags)
		}
		if edit.Outcome != nil {
			cur.Outcome = *edit.Outcome
		}
		if cur.Status == model.PlaybookConfirmed && !byExecutor {
			cur.Status = model.PlaybookCandidate
		}
		cur.UpdatedAt = now
		cur.Curations = append(cur.Curations, model.PlaybookCuration{At: now, By: by, Action: model.PlaybookCurateEdit})
		return detachPlaybook(*cur), s.flush("playbook")
	}
	return model.Playbook{}, os.ErrNotExist
}

func (s *Store) playbookIndexByIDLocked(id string) int {
	for i := range s.db.Playbooks {
		if s.db.Playbooks[i].ID == id {
			return i
		}
	}
	return -1
}

func validatePlaybookEdit(edit PlaybookEdit) error {
	if edit.Empty() {
		return fmt.Errorf("%w：没有可修改的字段（when / doc / tags / outcome）", ErrPlaybookEditInvalid)
	}
	if edit.When != nil {
		when := strings.TrimSpace(*edit.When)
		if when == "" {
			return fmt.Errorf("%w：when 不能为空", ErrPlaybookEditInvalid)
		}
		if len([]rune(when)) > maxPlaybookWhenRunes {
			return fmt.Errorf("%w：when 超过 %d 个字符，未写入", ErrPlaybookEditInvalid, maxPlaybookWhenRunes)
		}
	}
	if edit.Doc != nil && len([]rune(strings.TrimSpace(*edit.Doc))) > maxPlaybookDocRunes {
		return fmt.Errorf("%w：doc 超过 %d 个字符，未写入", ErrPlaybookEditInvalid, maxPlaybookDocRunes)
	}
	if edit.Outcome != nil && *edit.Outcome != model.PlaybookSuccess && *edit.Outcome != model.PlaybookDeadEnd {
		return fmt.Errorf("%w：outcome 只能是 %s 或 %s", ErrPlaybookEditInvalid, model.PlaybookSuccess, model.PlaybookDeadEnd)
	}
	return nil
}
