package buildinfo

import (
	"fmt"
	"path/filepath"
)

const EmbeddedDir = "internal/web/static"

func CheckEmbeddedFreshness(root string, build func() error) (*EmbeddedArtifacts, error) {
	dir := filepath.Join(root, filepath.FromSlash(EmbeddedDir))
	before, err := SnapshotTree(dir)
	if err != nil {
		return nil, fmt.Errorf("快照 %s：%w", EmbeddedDir, err)
	}
	beforeStatus := gitStatusOrNote(root, EmbeddedDir)
	if err := build(); err != nil {
		return nil, err
	}
	after, err := SnapshotTree(dir)
	if err != nil {
		return nil, fmt.Errorf("快照 %s：%w", EmbeddedDir, err)
	}
	artifacts := &EmbeddedArtifacts{
		Dir:          EmbeddedDir,
		BeforeStatus: beforeStatus,
		AfterStatus:  gitStatusOrNote(root, EmbeddedDir),
		BeforeSHA256: before.AggregateSHA256(),
		AfterSHA256:  after.AggregateSHA256(),
		Changed:      DiffTreeSnapshots(before, after),
	}
	return artifacts, nil
}

func gitStatusOrNote(root, pathspec string) []string {
	state, err := GitStatusPaths(root, pathspec)
	if err != nil {
		return []string{"git status 失败：" + err.Error()}
	}
	return state
}
