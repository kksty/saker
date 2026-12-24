package model

import (
	"testing"
	"time"
)

func TestAttemptResultReadsTheStructuredConvention(t *testing.T) {
	cases := []struct {
		name string
		fact Fact
		want string
		ok   bool
	}{
		{name: "denied", fact: Fact{Kind: "note", Tags: []string{"attempt", "result:denied"}}, want: "denied", ok: true},
		{name: "blocked, case-insensitive tag", fact: Fact{Kind: "note", Tags: []string{"Attempt", "RESULT:BLOCKED"}}, want: "BLOCKED", ok: true},
		{name: "attempt without result", fact: Fact{Kind: "note", Tags: []string{"attempt"}}, want: "", ok: true},
		{name: "plain note is not an attempt", fact: Fact{Kind: "note", Tags: []string{"clue"}}, want: "", ok: false},
		{name: "other kind with attempt tags is not a dead end", fact: Fact{Kind: "vuln", Tags: []string{"attempt", "result:denied"}}, want: "", ok: false},
	}
	for _, tc := range cases {
		got, ok := AttemptResult(tc.fact)
		if got != tc.want || ok != tc.ok {
			t.Fatalf("%s: AttemptResult = %q/%v, want %q/%v", tc.name, got, ok, tc.want, tc.ok)
		}
	}

	withdrawn := Fact{Kind: "note", Tags: []string{"attempt", "result:denied"}, RetractedAt: ptrTime(time.Now())}
	if _, ok := AttemptResult(withdrawn); ok {
		t.Fatal("a withdrawn attempt must not be shown as a path already tried")
	}
}

func ptrTime(t time.Time) *time.Time { return &t }
