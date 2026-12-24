package buildinfo

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type FileDigest struct {
	Kind   string `json:"kind"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

type TreeSnapshot struct {
	Exists bool                  `json:"exists"`
	Files  map[string]FileDigest `json:"files"`
}

func SnapshotTree(dir string) (*TreeSnapshot, error) {
	snap := &TreeSnapshot{Files: map[string]FileDigest{}}
	info, err := os.Stat(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return snap, nil
		}
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s 不是目录", dir)
	}
	snap.Exists = true
	err = filepath.WalkDir(dir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		size, sum, kind, err := hashFile(path)
		if err != nil {
			return fmt.Errorf("摘要 %s：%w", path, err)
		}
		snap.Files[filepath.ToSlash(rel)] = FileDigest{Kind: kind, Size: size, SHA256: sum}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return snap, nil
}

func (s *TreeSnapshot) AggregateSHA256() string {
	if s == nil {
		return ""
	}
	h := sha256.New()
	_, _ = io.WriteString(h, "saker-tree-v1\n")
	for _, path := range s.Paths() {
		f := s.Files[path]
		fmt.Fprintf(h, "%s\x00%s\x00%s\x00%d\n", path, f.Kind, f.SHA256, f.Size)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (s *TreeSnapshot) Paths() []string {
	if s == nil {
		return nil
	}
	paths := make([]string, 0, len(s.Files))
	for p := range s.Files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	return paths
}

func DiffTreeSnapshots(before, after *TreeSnapshot) []string {
	seen := map[string]struct{}{}
	for p := range before.Files {
		seen[p] = struct{}{}
	}
	for p := range after.Files {
		seen[p] = struct{}{}
	}
	changed := make([]string, 0)
	for p := range seen {
		b, inBefore := before.Files[p]
		a, inAfter := after.Files[p]
		if inBefore != inAfter || b != a {
			changed = append(changed, p)
		}
	}
	sort.Strings(changed)
	return changed
}

func FormatChangedPaths(changed []string, limit int) string {
	if len(changed) == 0 {
		return ""
	}
	shown := changed
	if limit > 0 && len(shown) > limit {
		shown = shown[:limit]
	}
	out := strings.Join(shown, ", ")
	if len(changed) > len(shown) {
		out += fmt.Sprintf(" 等 %d 个文件", len(changed))
	}
	return out
}
