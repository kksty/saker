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

const (
	experienceLexicalCap      = 6
	experienceConfirmedWeight = 2
	experienceRequiredWeight  = 2
	experiencePatternWeight   = 2
)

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
	terms := distinctExperienceTerms(query)
	contextTags := contextTagIndex(facts, contextIDs)
	out := []Experience{}
	var context *patternContext
	for _, p := range db.Playbooks {
		if p.Archived || p.Status == model.PlaybookRetired {
			continue
		}
		p = p.WithSourceState(facts)
		confirmed := p.Confirmed(facts)
		if !confirmed && p.Status != model.PlaybookCandidate {
			p.Status = model.PlaybookCandidate
		}
		v := Experience{Playbook: p, SupportingFacts: []string{}, MissingTags: []string{}, SourceFacts: []Boundary{}, TacticReference: target != nil && playbookCrossesTarget(p, facts, target), Match: "unspecified"}
		v.Method = "tags"
		text := strings.ToLower(p.Title + " " + p.When + " " + p.Doc + " " + strings.Join(model.NormalizeTags(p.Tags, 0), " "))
		relevance := 0
		for _, term := range terms {
			if relevance >= experienceLexicalCap {
				break
			}
			if strings.Contains(text, term) {
				relevance++
			}
		}
		matched := map[string]bool{}
		required := model.NormalizeTags(p.RequiredTags, 0)
		for _, requirement := range required {
			ids := contextTags[model.TagKey(requirement)]
			if len(ids) == 0 {
				v.MissingTags = append(v.MissingTags, requirement)
				continue
			}
			for _, id := range ids {
				matched[id] = true
			}
		}
		tagsMatched := len(required) == 0 || len(v.MissingTags) == 0
		if len(required) > 0 && tagsMatched {
			relevance += experienceRequiredWeight
		}
		v.Structure = PatternResult{State: "unspecified", Bindings: map[string]string{}}
		if p.Pattern != nil {
			if context == nil {
				context = newPatternContext(db, contextIDs)
			}
			v.Structure = matchPattern(p.Pattern, context)
		}
		structureMatched := p.Pattern != nil && v.Structure.State == "matched"
		if structureMatched {
			for _, ref := range v.Structure.Bindings {
				if strings.HasPrefix(ref, "fact:") {
					matched[strings.TrimPrefix(ref, "fact:")] = true
				}
			}
		}
		if p.Pattern != nil {
			v.Method = "recorded_graph"
		}
		switch {
		case len(v.MissingTags) > 0:
			v.Match = "missing"
		case p.Pattern != nil && v.Structure.State == "missing":
			v.Match = "missing"
		case p.Pattern != nil && v.Structure.State == "unknown":
			v.Match = "unknown"
		case p.Pattern == nil && len(required) == 0:
			v.Match = "unspecified"
		default:
			v.Match = "matched"
		}
		if structureMatched && tagsMatched {
			relevance += experiencePatternWeight
		}
		v.Score = relevance
		if confirmed {
			v.Score += experienceConfirmedWeight
		}
		for id := range matched {
			v.SupportingFacts = append(v.SupportingFacts, id)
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
		if strings.TrimSpace(query) != "" && relevance == 0 {
			continue
		}
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		if a, b := experienceMatchOrder(out[i].Match), experienceMatchOrder(out[j].Match); a != b {
			return a > b
		}
		if a, b := experienceOutcomeOrder(out[i].Playbook.Outcome), experienceOutcomeOrder(out[j].Playbook.Outcome); a != b {
			return a < b
		}
		return out[i].Playbook.ID < out[j].Playbook.ID
	})
	return out
}

func distinctExperienceTerms(query string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, term := range strings.Fields(strings.ToLower(query)) {
		if term == "" || seen[term] {
			continue
		}
		seen[term] = true
		out = append(out, term)
	}
	return out
}

func contextTagIndex(facts map[string]model.Fact, ids []string) map[string][]string {
	index := map[string][]string{}
	seenFacts := map[string]bool{}
	for _, id := range ids {
		if seenFacts[id] {
			continue
		}
		seenFacts[id] = true
		f, ok := facts[id]
		if !ok || f.Unusable() {
			continue
		}
		seenTags := map[string]bool{}
		for _, tag := range f.Tags {
			key := model.TagKey(tag)
			if key == "" || seenTags[key] {
				continue
			}
			seenTags[key] = true
			index[key] = append(index[key], id)
		}
	}
	return index
}

func experienceMatchOrder(state string) int {
	switch state {
	case "matched":
		return 3
	case "unspecified":
		return 2
	case "missing":
		return 1
	default:
		return 0
	}
}

func experienceOutcomeOrder(outcome string) int {
	if outcome == model.PlaybookDeadEnd {
		return 1
	}
	return 0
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
