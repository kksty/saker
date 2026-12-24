package pocs

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

type Poc struct {
	ID            string `json:"id"`
	Name          string `json:"name,omitempty"`
	Severity      string `json:"severity,omitempty"`
	Tags          string `json:"tags,omitempty"`
	Author        string `json:"author,omitempty"`
	File          string `json:"file"`
	Size          int64  `json:"size"`
	MetadataOnly  bool   `json:"metadata_only,omitempty"`
	MetadataError string `json:"metadata_error,omitempty"`
}

type Store struct {
	Dir string

	mu       sync.Mutex
	cache    []Poc
	sig      string
	importMu sync.Mutex
}

func New(dir string) *Store { return &Store{Dir: dir} }

func (s *Store) List() []Poc {
	if s == nil || s.Dir == "" {
		return nil
	}
	entries, err := os.ReadDir(s.Dir)
	if err != nil {
		s.invalidate()
		return nil
	}
	type fileEntry struct {
		name string
		size int64
		mod  int64
	}
	metas := make([]fileEntry, 0, len(entries))
	var sig strings.Builder
	for _, e := range entries {
		if !e.Type().IsRegular() || !isYAML(e.Name()) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		m := fileEntry{name: e.Name(), size: info.Size(), mod: info.ModTime().UnixNano()}
		metas = append(metas, m)
		fmt.Fprintf(&sig, "%s\x00%d\x00%d\n", m.name, m.size, m.mod)
	}
	key := sig.String()

	s.mu.Lock()
	if key == s.sig {
		out := make([]Poc, len(s.cache))
		copy(out, s.cache)
		s.mu.Unlock()
		return out
	}
	s.mu.Unlock()

	out := make([]Poc, 0, len(metas))
	for _, m := range metas {
		poc, err := parseFile(filepath.Join(s.Dir, m.name))
		if err != nil {
			poc.MetadataError = err.Error()
		}
		if poc.ID == "" {
			poc.ID = strings.TrimSuffix(m.name, filepath.Ext(m.name))
			if poc.MetadataError == "" {
				poc.MetadataError = "缺少 id 字段"
			}
		}
		poc.File = m.name
		poc.Size = m.size
		out = append(out, poc)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID < out[j].ID })

	s.mu.Lock()
	s.sig = key
	s.cache = out
	clone := make([]Poc, len(out))
	copy(clone, out)
	s.mu.Unlock()
	return clone
}

func (s *Store) invalidate() {
	s.mu.Lock()
	s.sig = ""
	s.cache = nil
	s.mu.Unlock()
}

func Page(all []Poc, q, severity string, offset, limit int) (page []Poc, matched int, severities map[string]int) {
	if offset < 0 {
		offset = 0
	}
	needle := strings.ToLower(strings.TrimSpace(q))
	severity = strings.ToLower(strings.TrimSpace(severity))
	page = make([]Poc, 0)
	severities = make(map[string]int)
	for _, p := range all {
		if needle != "" && !matches(p, needle) {
			continue
		}
		level := strings.ToLower(strings.TrimSpace(p.Severity))
		severities[level]++
		if severity != "" && severity != level {
			continue
		}
		matched++
		if matched <= offset {
			continue
		}
		if limit > 0 && len(page) >= limit {
			continue
		}
		page = append(page, p)
	}
	return page, matched, severities
}

func matches(p Poc, needle string) bool {
	return strings.Contains(strings.ToLower(p.ID), needle) ||
		strings.Contains(strings.ToLower(p.Name), needle) ||
		strings.Contains(strings.ToLower(p.Tags), needle) ||
		strings.Contains(strings.ToLower(p.Author), needle) ||
		strings.Contains(strings.ToLower(p.File), needle)
}

func isYAML(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".yaml", ".yml":
		return true
	}
	return false
}
