package main

import (
	"regexp"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/api"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

// taskBookTools is the native read-tool list the executor task book prints.
// taskBookFallbackVerbs is the "$SAKER_BIN" fallback list printed beside it.
var (
	taskBookTools         = regexp.MustCompile("saker_([a-z]+)")
	taskBookFallbackVerbs = regexp.MustCompile("`\"\\$SAKER_BIN\"` 的 ([a-z/]+) 或")
)

// TestTaskBookNamesOnlyRealReadTools keeps both lists inside the read tools'
// closed set. Failure it guards: the task book and the collaborate skill went
// on listing an `inbox` verb after it was removed (messages are IOA-native), so
// every run that tried it paid a failed call; and a native tool name that does
// not exist would send every run down a failing call. Boundary: only the lists
// the task book prints are read here; the skill's own text is pinned by its
// test.
func TestTaskBookNamesOnlyRealReadTools(t *testing.T) {
	prompt := api.BuildPrompt(store.DB{}, model.Intent{Title: "t"}, "", "", "", 0, true)
	named := map[string]bool{}
	for _, m := range taskBookTools.FindAllStringSubmatch(prompt, -1) {
		named[m[1]] = true
		if !cliVerbNames[m[1]] {
			t.Errorf("task book advertises saker_%s, which is not a CLI read verb", m[1])
		}
	}
	for _, verb := range []string{"board", "wake", "focus", "facts", "changes", "readiness", "playbooks"} {
		if !named[verb] {
			t.Errorf("task book does not name the native read tool saker_%s", verb)
		}
	}
	fallback := taskBookFallbackVerbs.FindStringSubmatch(prompt)
	if fallback == nil {
		t.Fatalf("task book no longer names the fallback read verbs")
	}
	for _, verb := range strings.Split(fallback[1], "/") {
		if !cliVerbNames[verb] {
			t.Errorf("task book fallback advertises %q, which the CLI does not have", verb)
		}
	}
}
