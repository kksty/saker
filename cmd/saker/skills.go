package main

import (
	"fmt"
	"path/filepath"

	"github.com/kksty/saker/internal/skills"
)

func prepareSkills(data string) (string, error) {
	skillDir := filepath.Join(data, "skills")
	if _, err := skills.Ensure(skillDir); err != nil {
		return "", fmt.Errorf("skills: %w", err)
	}
	discovery := filepath.Join(data, ".cyber", "skills")
	for _, name := range []string{skills.Commander, skills.Collaborate} {
		if _, err := skills.Install(name, discovery); err != nil {
			return "", fmt.Errorf("%s skill: %w", name, err)
		}
	}
	return skillDir, nil
}
