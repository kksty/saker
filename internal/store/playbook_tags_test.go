package store

import (
	"reflect"
	"testing"

	"github.com/kksty/saker/internal/model"
)

func TestPlaybookTagsAreNormalizedDedupedAndCapped(t *testing.T) {
	s := open(t)
	p, _, err := s.UpsertPlaybook(model.Playbook{
		Title: "tagged", When: "条件", Origin: model.PlaybookFromCommander,
		Tags: []string{" Redis ", "redis", "REDIS", "", "a", "b", "c", "d", "e", "f", "g", "h"},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"Redis", "a", "b", "c", "d", "e", "f", "g"}
	if !reflect.DeepEqual(p.Tags, want) {
		t.Fatalf("tags = %#v, want %#v", p.Tags, want)
	}
	edited, err := s.EditPlaybook(p.ID, p.UpdatedAt, "pt_in_1", PlaybookEdit{Tags: editTags([]string{" Redis ", "redis", "X"})})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"Redis", "X"}; !reflect.DeepEqual(edited.Tags, want) {
		t.Fatalf("edited tags = %#v, want %#v", edited.Tags, want)
	}
}

func TestRequiredTagsDedupeWithoutTruncatingConditions(t *testing.T) {
	s := open(t)
	p, _, err := s.UpsertPlaybook(model.Playbook{
		Title: "conditions", When: "条件", Origin: model.PlaybookFromCommander,
		RequiredTags: []string{" A ", "a", "B", "C", "D", "E", "F", "G", "H", "I", "J", "K", "L"},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"A", "B", "C", "D", "E", "F", "G", "H", "I", "J", "K", "L"}
	if !reflect.DeepEqual(p.RequiredTags, want) {
		t.Fatalf("required_tags = %#v, want all %d unique conditions", p.RequiredTags, len(want))
	}
}
