package retrieval

import (
	"fmt"
	"sort"
	"strings"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

type ExperienceQuery struct {
	Q      string `json:"q,omitempty"`
	Intent string `json:"intent,omitempty"`
	Cursor string `json:"-"`
	Limit  int    `json:"-"`
}
type Experience struct {
	Method          string         `json:"match_method"`
	Structure       PatternResult  `json:"structure"`
	Playbook        model.Playbook `json:"playbook"`
	SupportingFacts []string       `json:"supporting_facts"`
	MissingTags     []string       `json:"missing_tags"`
	SourceFacts     []Boundary     `json:"source_facts"`
	TacticReference bool           `json:"tactic_reference,omitempty"`
	Match           string         `json:"precondition_match"`
	Score           int            `json:"score"`
}
type ExperiencePage struct {
	Candidates []Experience `json:"candidates"`
	PageInfo
}

func ExperienceCandidates(db store.DB, q ExperienceQuery) []Experience {
	facts := model.FactIndex(db.Facts)
	contextIDs := TaskSources(db, q.Intent)
	if q.Intent == "" {
		for _, f := range db.Facts {
			contextIDs = append(contextIDs, f.ID)
		}
	}
	query := q.Q
	var target map[string]bool
	for _, in := range db.Intents {
		if in.ID == q.Intent {
			query += " " + in.Title + " " + in.Description
			target = intentTargetRefs(in, facts)
		}
	}
	terms := strings.Fields(strings.ToLower(query))
	out := []Experience{}
	var context *patternContext
	for _, p := range db.Playbooks {
		if p.Archived || p.Status == model.PlaybookRetired || p.Outcome == model.PlaybookDeadEnd {
			continue
		}
		p = p.WithSourceState(facts)
		if !p.Confirmed(facts) && p.Status != model.PlaybookCandidate {
			p.Status = model.PlaybookCandidate
		}
		v := Experience{Playbook: p, SupportingFacts: []string{}, MissingTags: []string{}, SourceFacts: []Boundary{}, TacticReference: target != nil && playbookCrossesTarget(p, facts, target), Match: "unspecified"}
		v.Method = "tags"
		text := strings.ToLower(p.Title + " " + p.When + " " + p.Doc + " " + strings.Join(p.Tags, " "))
		for _, term := range terms {
			if strings.Contains(text, term) {
				v.Score++
			}
		}
		matched := map[string]bool{}
		for _, required := range p.RequiredTags {
			found := false
			for _, id := range contextIDs {
				f := facts[id]
				if f.Unusable() {
					continue
				}
				for _, tag := range f.Tags {
					if strings.EqualFold(tag, required) {
						found = true
						matched[id] = true
					}
				}
			}
			if !found {
				v.MissingTags = append(v.MissingTags, required)
			}
		}
		for _, id := range contextIDs {
			if matched[id] {
				v.SupportingFacts = append(v.SupportingFacts, id)
			}
		}
		if len(p.RequiredTags) > 0 {
			v.Match = "matched"
			if len(v.MissingTags) > 0 {
				v.Match = "missing"
			}
			v.Score += len(p.RequiredTags) - len(v.MissingTags)
		}
		v.Structure = PatternResult{State: "unspecified", Bindings: map[string]string{}}
		if p.Pattern != nil {
			if context == nil {
				context = newPatternContext(db, contextIDs)
			}
			v.Structure = matchPattern(p.Pattern, context)
		}
		if p.Pattern != nil {
			v.Method = "recorded_graph"
			v.Match = v.Structure.State
			if v.Match == "matched" {
				if len(v.MissingTags) > 0 {
					v.Match = "missing"
				} else {
					v.Score += len(p.Pattern.Nodes) + len(p.Pattern.Edges)
				}
				for _, ref := range v.Structure.Bindings {
					if strings.HasPrefix(ref, "fact:") {
						id := strings.TrimPrefix(ref, "fact:")
						if !matched[id] {
							v.SupportingFacts = append(v.SupportingFacts, id)
							matched[id] = true
						}
					}
				}
			}
		}
		sort.Strings(v.SupportingFacts)
		for _, id := range p.FromFactIDs {
			state := "missing"
			if f, ok := facts[id]; ok {
				state = "active"
				if f.Withdrawn() {
					state = "withdrawn"
				}
			}
			v.SourceFacts = append(v.SourceFacts, Boundary{id, state})
		}
		if strings.TrimSpace(query) != "" && v.Score == 0 {
			continue
		}
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].Playbook.ID < out[j].Playbook.ID
	})
	return out
}

func intentTargetRefs(in model.Intent, facts map[string]model.Fact) map[string]bool {
	set := map[string]bool{}
	for _, ref := range in.InterestEntityRefs {
		if ref = strings.TrimSpace(ref); ref != "" {
			set[ref] = true
		}
	}
	if len(set) > 0 {
		return set
	}
	add := func(ids []string) {
		for _, id := range ids {
			if f, ok := facts[id]; ok {
				if ref := strings.TrimSpace(f.EntityRef); ref != "" {
					set[ref] = true
				}
			}
		}
	}
	add(in.FromFactIDs)
	if len(set) > 0 {
		return set
	}
	add(in.ContextFactIDs)
	add(in.PinnedFactIDs)
	return set
}

func playbookCrossesTarget(p model.Playbook, facts map[string]model.Fact, target map[string]bool) bool {
	for _, id := range p.FromFactIDs {
		f, ok := facts[id]
		if !ok {
			continue
		}
		if ref := strings.TrimSpace(f.EntityRef); ref != "" && !target[ref] {
			return true
		}
	}
	return false
}

func Experiences(s *store.Store, q ExperienceQuery) (ExperiencePage, error) {
	key := queryKey(struct {
		Type  string
		Query ExperienceQuery
	}{"experience", q})
	db, c, e := read(s, q.Cursor, key)
	if e != nil {
		return ExperiencePage{}, e
	}
	rows := ExperienceCandidates(db, q)
	out := ExperiencePage{Candidates: []Experience{}, PageInfo: PageInfo{Total: len(rows), Version: c.Version}}
	if c.Offset > len(rows) {
		return out, fmt.Errorf("invalid_cursor")
	}
	end := c.Offset + pageLimit(q.Limit)
	if end > len(rows) {
		end = len(rows)
	}
	out.Candidates = rows[c.Offset:end]
	out.HasMore = end < len(rows)
	if out.HasMore {
		c.Offset = end
		out.NextCursor = encode(c)
	}
	return out, nil
}
