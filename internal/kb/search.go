package kb

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

const (
	DefaultSearchLimit = 5
	MaxSearchLimit     = 20
)

var ErrInvalidPage = errors.New("分页参数无效")

func normalizedLimit(limit int) int {
	if limit <= 0 {
		return DefaultSearchLimit
	}
	if limit > MaxSearchLimit {
		return MaxSearchLimit
	}
	return limit
}

func parsePageInt(name, raw string) (int, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, nil
	}
	value, err := strconv.Atoi(s)
	if err != nil || value < 0 {
		return 0, fmt.Errorf("%w：%s 必须是非负整数", ErrInvalidPage, name)
	}
	return value, nil
}

func ParsePage(limitRaw, offsetRaw string) (limit, offset int, err error) {
	limit, err = parsePageInt("limit", limitRaw)
	if err != nil {
		return 0, 0, err
	}
	offset, err = parsePageInt("offset", offsetRaw)
	if err != nil {
		return 0, 0, err
	}
	return limit, offset, nil
}

func ParseTags(raw []string) []string {
	out := make([]string, 0, len(raw))
	seen := map[string]bool{}
	for _, group := range raw {
		for _, part := range strings.Split(group, ",") {
			tag := strings.TrimSpace(part)
			if tag == "" {
				continue
			}
			key := strings.ToLower(tag)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, tag)
		}
	}
	return out
}

func queryTerms(query string) []string {
	folded := strings.ToLower(strings.TrimSpace(query))
	parts := strings.FieldsFunc(folded, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	seen := map[string]bool{}
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if part == "" || seen[part] {
			continue
		}
		seen[part] = true
		out = append(out, part)
	}
	return out
}

func anyContains(values []string, term string) bool {
	for _, value := range values {
		if strings.Contains(value, term) {
			return true
		}
	}
	return false
}

func foldedAll(values []string) []string {
	out := make([]string, 0, len(values))
	for _, value := range values {
		out = append(out, strings.ToLower(value))
	}
	return out
}

func normalizedPhrase(value string) string {
	parts := strings.FieldsFunc(strings.ToLower(strings.TrimSpace(value)), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	return strings.Join(parts, " ")
}

func scoreEntry(e Entry, terms []string, phrase string) (int, bool) {
	title := strings.ToLower(e.Title)
	description := strings.ToLower(e.Description)
	detail := strings.ToLower(e.Detail)
	applicability := strings.ToLower(e.Applicability)
	aliases := foldedAll(e.Aliases)
	tags := foldedAll(e.Tags)
	score := 0
	if phrase != "" {
		if normalizedPhrase(e.Title) == phrase {
			score += 50
		}
		for _, value := range append(append([]string(nil), e.Aliases...), e.Tags...) {
			if normalizedPhrase(value) == phrase {
				score += 50
				break
			}
		}
	}
	for _, term := range terms {
		matched := false
		if strings.Contains(title, term) {
			score += 5
			matched = true
		}
		if anyContains(aliases, term) {
			score += 5
			matched = true
		}
		if strings.Contains(description, term) {
			score += 3
			matched = true
		}
		if anyContains(tags, term) {
			score += 4
			matched = true
		}
		if strings.Contains(detail, term) {
			score++
			matched = true
		}
		if strings.Contains(applicability, term) {
			score++
			matched = true
		}
		if !matched {
			return 0, false
		}
	}
	return score, true
}

func hasTags(e Entry, want []string) bool {
	for _, w := range want {
		found := false
		for _, t := range e.Tags {
			if strings.EqualFold(strings.TrimSpace(t), w) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func (l *Library) SearchPage(query string, tags []string, limit, offset int) ([]Entry, int, error) {
	if limit < 0 {
		return nil, 0, fmt.Errorf("%w：limit 必须是非负整数", ErrInvalidPage)
	}
	if offset < 0 {
		return nil, 0, fmt.Errorf("%w：offset 必须是非负整数", ErrInvalidPage)
	}
	limit = normalizedLimit(limit)
	if l == nil {
		return []Entry{}, 0, nil
	}
	terms := queryTerms(query)
	phrase := normalizedPhrase(query)
	wantTags := ParseTags(tags)
	type hit struct {
		e     Entry
		score int
	}
	hits := make([]hit, 0)
	for _, e := range l.Entries() {
		if !hasTags(e, wantTags) {
			continue
		}
		score, ok := scoreEntry(e, terms, phrase)
		if !ok {
			continue
		}
		score += 2 * len(wantTags)
		hits = append(hits, hit{e: e, score: score})
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].score != hits[j].score {
			return hits[i].score > hits[j].score
		}
		return hits[i].e.ID < hits[j].e.ID
	})
	total := len(hits)
	if offset >= total {
		return []Entry{}, total, nil
	}
	end := offset + limit
	if end > total {
		end = total
	}
	out := make([]Entry, 0, end-offset)
	for _, h := range hits[offset:end] {
		out = append(out, h.e)
	}
	return out, total, nil
}

func (l *Library) Search(query string, tags []string, limit int) []Entry {
	if limit < 0 {
		limit = 0
	}
	entries, _, err := l.SearchPage(query, tags, limit, 0)
	if err != nil {
		return nil
	}
	return entries
}

func briefFromEntry(e Entry) Brief {
	b := Brief{
		ID:            e.ID,
		Title:         e.Title,
		Description:   e.Description,
		Aliases:       append([]string(nil), e.Aliases...),
		Tags:          append([]string(nil), e.Tags...),
		Applicability: e.Applicability,
		Source:        e.Source,
		SourceRefs:    append([]string(nil), e.SourceRefs...),
		License:       e.License,
		HasDetail:     strings.TrimSpace(e.Detail) != "",
		NCommands:     len(e.Commands),
	}
	if e.UpdatedAt != nil {
		value := *e.UpdatedAt
		b.UpdatedAt = &value
	}
	return b
}

func emptyHitList() HitList {
	return HitList{Entries: []Brief{}, Revisions: map[string]string{}}
}

func (l *Library) SearchBriefsPage(query string, tags []string, limit, offset int) (HitList, error) {
	entries, total, err := l.SearchPage(query, tags, limit, offset)
	if err != nil {
		return HitList{}, err
	}
	briefs := make([]Brief, 0, len(entries))
	for _, e := range entries {
		briefs = append(briefs, briefFromEntry(e))
	}
	return HitList{
		Entries:   briefs,
		Revisions: Revisions(entries),
		Total:     total,
		Offset:    offset,
		Limit:     normalizedLimit(limit),
		HasMore:   offset+len(entries) < total,
	}, nil
}

func (l *Library) SearchBriefs(query string, tags []string, limit int) HitList {
	if limit < 0 {
		limit = 0
	}
	page, err := l.SearchBriefsPage(query, tags, limit, 0)
	if err != nil {
		return emptyHitList()
	}
	return page
}
