package store

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/kksty/saker/internal/model"
)

var ErrPlaybookEditInvalid = errors.New("战场知识修改无效")

const (
	maxPlaybookWhenRunes = 300
	maxPlaybookDocRunes  = 4000
)

type PlaybookEdit struct {
	When        *string
	Doc         *string
	Tags        *[]string
	Outcome     *string
	FromFactIDs *[]string
}

func (e PlaybookEdit) Empty() bool {
	return e.When == nil && e.Doc == nil && e.Tags == nil && e.Outcome == nil && e.FromFactIDs == nil
}

func (s *Store) EditPlaybook(id string, expected time.Time, by string, edit PlaybookEdit) (model.Playbook, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := s.playbookIndexByIDLocked(id)
	if idx < 0 {
		return model.Playbook{}, os.ErrNotExist
	}
	cur := &s.db.Playbooks[idx]
	if err := validatePlaybookEdit(edit); err != nil {
		return model.Playbook{}, err
	}
	if !cur.UpdatedAt.Equal(expected) {
		return model.Playbook{}, ErrPlaybookChanged
	}

	now := time.Now()
	if edit.FromFactIDs != nil && cur.Status == model.PlaybookRetired {
		return model.Playbook{}, fmt.Errorf("%w：已退役的条目不能通过改写重新确认；执行者重新声明同名打法才能恢复", ErrPlaybookEditInvalid)
	}

	next := detachPlaybook(*cur)
	if edit.When != nil {
		next.When = strings.TrimSpace(*edit.When)
	}
	if edit.Doc != nil {
		next.Doc = strings.TrimSpace(*edit.Doc)
	}
	if edit.Tags != nil {
		next.Tags = cleanTags(*edit.Tags)
	}
	if edit.Outcome != nil {
		next.Outcome = *edit.Outcome
	}
	substantive := next.ContentDigest() != cur.ContentDigest()
	if substantive {
		next.ContentVersion++
	}

	curation := model.PlaybookCuration{At: now, By: by, Action: model.PlaybookCurateEdit}
	if substantive {
		curation.Reason = fmt.Sprintf("实质性改写（内容版本 v%d→v%d）", cur.ContentVersion, next.ContentVersion)
		if len(cur.Confirmations) > 0 {
			curation.Reason += "；原确认绑定旧内容，不覆盖当前内容"
		}
	}
	switch {
	case edit.FromFactIDs != nil:
		if err := s.bindPlaybookSourcesLocked(&next, *edit.FromFactIDs); err != nil {
			return model.Playbook{}, err
		}
		if problem := next.SourceProblem(s.playbookFactsLocked(next.FromFactIDs)); problem != "" {
			return model.Playbook{}, fmt.Errorf("%w：这次引用不足以重新确认（%s）", ErrPlaybookEditInvalid, problem)
		}
		next.Status = model.PlaybookConfirmed
		s.appendPlaybookConfirmationLocked(&next, now)
		curation.Reason = joinCurationReason(curation.Reason, "按引用的来源事实重新确认")
	case substantive && cur.Status == model.PlaybookConfirmed:
		next.Status = model.PlaybookCandidate
	}
	next.UpdatedAt = now
	next.Curations = append(next.Curations, curation)
	*cur = next
	return detachPlaybook(*cur), s.flush("playbook")
}

func joinCurationReason(base, extra string) string {
	if base == "" {
		return extra
	}
	return base + "；" + extra
}

func (s *Store) bindPlaybookSourcesLocked(p *model.Playbook, ids []string) error {
	ids = cleanFactIDs(ids)
	if len(ids) == 0 {
		return fmt.Errorf("%w：from_fact_ids 至少需要一条已有事实 id", ErrPlaybookEditInvalid)
	}
	for _, id := range ids {
		f, ok := s.playbookFactLocked(id)
		if !ok {
			return fmt.Errorf("%w：来源事实 %s 不存在", ErrPlaybookEditInvalid, id)
		}
		if !model.ReviewableKind(f.Kind) {
			return fmt.Errorf("%w：来源事实 %s 是线索（%s），不能作为确认依据", ErrPlaybookEditInvalid, id, f.Kind)
		}
		if len(f.EvidenceIDs) == 0 {
			return fmt.Errorf("%w：来源事实 %s 没有原始证据", ErrPlaybookEditInvalid, id)
		}
		if f.Unusable() {
			return fmt.Errorf("%w：来源事实 %s 已撤回或已否定", ErrPlaybookEditInvalid, id)
		}
	}
	p.FromFactIDs = mergeIDs(p.FromFactIDs, ids)
	s.stampPlaybookSourcesLocked(p, ids)
	return nil
}

func cleanFactIDs(ids []string) []string {
	out := make([]string, 0, len(ids))
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

func (s *Store) playbookFactLocked(id string) (model.Fact, bool) {
	if r, ok := s.records[recordKey("fact", id)]; ok {
		if f, ok := r.value.(model.Fact); ok {
			return detachFact(f), true
		}
	}
	for i := range s.db.Facts {
		if s.db.Facts[i].ID == id {
			return detachFact(s.db.Facts[i]), true
		}
	}
	return model.Fact{}, false
}

func (s *Store) playbookFactsLocked(ids []string) map[string]model.Fact {
	index := make(map[string]model.Fact, len(ids))
	for _, id := range ids {
		if f, ok := s.playbookFactLocked(id); ok {
			index[id] = f
		}
	}
	return index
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
		return fmt.Errorf("%w：没有可修改的字段（when / doc / tags / outcome / from_fact_ids）", ErrPlaybookEditInvalid)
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
	if edit.FromFactIDs != nil {
		if len(cleanFactIDs(*edit.FromFactIDs)) == 0 {
			return fmt.Errorf("%w：from_fact_ids 至少需要一条已有事实 id", ErrPlaybookEditInvalid)
		}
		if len(cleanFactIDs(*edit.FromFactIDs)) != len(*edit.FromFactIDs) {
			return fmt.Errorf("%w：from_fact_ids 不能含空 id 或重复 id", ErrPlaybookEditInvalid)
		}
	}
	return nil
}
