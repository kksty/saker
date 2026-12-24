package main

import (
	"path/filepath"

	"github.com/kksty/saker/internal/settings"
)

func runtimeHarnessArgs(st *settings.Store, dataDir string) (hubArgs, scanArgs []string, err error) {
	dir := filepath.Join(dataDir, "host", "config")
	scanPath, err := st.RuntimeConfig(dir)
	if err != nil {
		return nil, nil, err
	}
	hubPath, err := st.SharedRuntimeConfig(dir)
	if err != nil {
		return nil, nil, err
	}
	return []string{"--config", hubPath}, []string{"--config", scanPath}, nil
}
