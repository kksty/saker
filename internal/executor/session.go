package executor

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

const (
	SessionDir  = "session"
	SessionFile = "session.aop.jsonl"
)

const (
	segmentPrefix = "turn-"
	segmentSuffix = ".aop.jsonl"
)

func SessionPath(workDir string) string {
	return filepath.Join(workDir, SessionFile)
}

func HasSession(workDir string) bool {
	if workDir == "" {
		return false
	}
	st, err := os.Stat(SessionPath(workDir))
	return err == nil && !st.IsDir() && st.Size() > 0
}

func segments(workDir string) []string {
	dir := filepath.Join(workDir, SessionDir)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	type seg struct {
		path string
		n    int
	}
	var found []seg
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !strings.HasPrefix(name, segmentPrefix) || !strings.HasSuffix(name, segmentSuffix) {
			continue
		}
		n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(name, segmentPrefix), segmentSuffix))
		if err != nil {
			continue
		}
		found = append(found, seg{filepath.Join(dir, name), n})
	}
	sort.Slice(found, func(i, j int) bool { return found[i].n < found[j].n })
	out := make([]string, 0, len(found))
	for _, s := range found {
		out = append(out, s.path)
	}
	return out
}

func nextSegment(workDir string) (string, error) {
	if workDir == "" {
		return "", fmt.Errorf("no work dir")
	}
	dir := filepath.Join(workDir, SessionDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	highest := 0
	for _, p := range segments(workDir) {
		name := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(p), segmentPrefix), segmentSuffix)
		if n, err := strconv.Atoi(name); err == nil && n > highest {
			highest = n
		}
	}
	return filepath.Join(SessionDir, fmt.Sprintf("%s%04d%s", segmentPrefix, highest+1, segmentSuffix)), nil
}

func MergeSession(workDir string) (int, error) {
	segs := segments(workDir)
	if len(segs) == 0 {
		return 0, nil
	}
	tmp, err := os.CreateTemp(filepath.Join(workDir, SessionDir), "merged-*.tmp")
	if err != nil {
		return 0, err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	for _, p := range segs {
		data, err := os.ReadFile(p)
		if err != nil {
			tmp.Close()
			return 0, err
		}
		if _, err := tmp.Write(completeLines(data)); err != nil {
			tmp.Close()
			return 0, err
		}
	}
	if err := tmp.Close(); err != nil {
		return 0, err
	}
	if err := os.Rename(tmpName, SessionPath(workDir)); err != nil {
		return 0, err
	}
	return len(segs), nil
}

func completeLines(data []byte) []byte {
	if len(data) == 0 || data[len(data)-1] == '\n' {
		return data
	}
	if i := strings.LastIndexByte(string(data), '\n'); i >= 0 {
		return data[:i+1]
	}
	return nil
}
