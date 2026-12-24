package api

import (
	"path/filepath"
	"strings"

	"github.com/kksty/saker/internal/skills"
)

type runSkills struct {
	selected             []string
	discoverable         []string
	discoverableSelected bool
	discoverableGap      string
}

func stageRunSkills(workDir, skillsDir string, selected []string) (runSkills, error) {
	var out runSkills
	var order []string
	seen := make(map[string]bool, len(selected)+1)
	add := func(abs string) {
		if abs == "" || seen[abs] {
			return
		}
		seen[abs] = true
		order = append(order, abs)
	}

	optional := ""
	if strings.TrimSpace(skillsDir) == "" {
		out.discoverableGap = "实例没有配置技能目录"
	} else if got, err := skills.Resolve([]string{skills.Collaborate}, skillsDir); err != nil {
		out.discoverableGap = "实例未安装或无法读取 collaborate skill"
	} else if len(got) == 1 {
		optional = got[0]
		add(optional)
	}

	explicit := make(map[string]bool, len(selected))
	for _, p := range selected {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		abs, err := filepath.Abs(p)
		if err != nil {
			abs = p
		}
		explicit[abs] = true
		add(abs)
	}
	if len(order) == 0 {
		return out, nil
	}
	staged, err := skills.Stage(workDir, order)
	if err != nil {
		return runSkills{}, err
	}
	rel := make(map[string]string, len(order))
	for i, abs := range order {
		rel[abs] = staged[i]
	}
	if optional != "" {
		out.discoverable = append(out.discoverable, rel[optional])
		out.discoverableSelected = explicit[optional]
	}
	seenSelected := make(map[string]bool, len(selected))
	for _, p := range selected {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		abs, err := filepath.Abs(p)
		if err != nil {
			abs = p
		}
		if !explicit[abs] || seenSelected[abs] {
			continue
		}
		seenSelected[abs] = true
		out.selected = append(out.selected, rel[abs])
	}
	return out, nil
}
