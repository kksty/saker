package main

import (
	"regexp"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/api"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

// taskBookVerbs is the read-verb list the executor task book prints for
// "$SAKER_BIN".
var taskBookVerbs = regexp.MustCompile("`" + `"\$SAKER_BIN"` + "` 的 ([a-z/]+) 输出已格式化")

// TestTaskBookNamesOnlyRealCLIVerbs keeps that list inside the CLI's closed
// set. Failure it guards: the task book and the collaborate skill went on
// listing an `inbox` verb after it was removed (messages are IOA-native), so
// every run that tried it paid a failed call. Boundary: only the list the task
// book prints is read here; the skill's own text is pinned by its test.
func TestTaskBookNamesOnlyRealCLIVerbs(t *testing.T) {
	prompt := api.BuildPrompt(store.DB{}, model.Intent{Title: "t"}, "", "", "", 0, true)
	list := taskBookVerbs.FindStringSubmatch(prompt)
	if list == nil {
		t.Fatalf("task book no longer names the formatted read verbs")
	}
	verbs := strings.Split(list[1], "/")
	if len(verbs) == 0 {
		t.Fatal("task book names no read verb")
	}
	for _, verb := range verbs {
		if !cliVerbNames[verb] {
			t.Errorf("task book advertises %q, which the CLI does not have", verb)
		}
	}
}
