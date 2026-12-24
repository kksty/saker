package main

import (
	"regexp"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/api"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

var (
	taskBookTools = regexp.MustCompile("saker_([a-z]+)")
)

func TestTaskBookNamesOnlyRealReadTools(t *testing.T) {
	prompt := api.BuildPrompt(store.DB{}, model.Intent{Title: "t"}, "", "", "", 0, true)
	named := map[string]bool{}
	for _, m := range taskBookTools.FindAllStringSubmatch(prompt, -1) {
		named[m[1]] = true
		if !cliVerbNames[m[1]] {
			t.Errorf("task book advertises saker_%s, which is not a CLI read verb", m[1])
		}
	}
	for _, verb := range []string{"focus", "facts"} {
		if !named[verb] {
			t.Errorf("task book does not name the native read tool saker_%s", verb)
		}
	}
	if !strings.Contains(prompt, "参数、分页与 trailer 语义见工具说明，命令细节见 `collaborate` skill") {
		t.Fatal("task book lost the tool/skill pointer for read details")
	}
}
