package buildinfo

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

func gitOutput(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return stdout.String(), fmt.Errorf("git %s: %s", strings.Join(args, " "), msg)
	}
	return stdout.String(), nil
}

func gitStat(dir string, args ...string) (string, error) {
	return gitOutput(dir, append([]string{"-c", "core.fileMode=false"}, args...)...)
}

func splitLines(out string) []string {
	var lines []string
	for _, line := range strings.Split(out, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

func hasGit() error {
	if _, err := exec.LookPath("git"); err != nil {
		return fmt.Errorf("找不到 git：清单需要 git 才能记录源码身份（Windows 用 Git for Windows，Linux 用发行版 git）")
	}
	return nil
}

func collectSource(root string) (SourceIdentity, error) {
	if err := hasGit(); err != nil {
		return SourceIdentity{}, err
	}
	commit, err := gitOutput(root, "rev-parse", "HEAD")
	if err != nil || strings.TrimSpace(commit) == "" {
		return SourceIdentity{}, fmt.Errorf("不是 git 仓库（%s）：清单必须记录源码提交，请在仓库根目录运行", root)
	}
	src := SourceIdentity{Root: filepath.ToSlash(root), Commit: strings.TrimSpace(commit)}
	if branch, err := gitOutput(root, "rev-parse", "--abbrev-ref", "HEAD"); err == nil {
		src.Branch = strings.TrimSpace(branch)
	}
	if subject, err := gitOutput(root, "log", "-1", "--format=%s"); err == nil {
		src.Subject = strings.TrimSpace(subject)
	}
	status, err := gitStat(root, "status", "--porcelain")
	if err != nil {
		return SourceIdentity{}, err
	}
	src.Status = splitLines(status)
	src.Dirty = len(src.Status) > 0

	sha, untracked, err := collectPatch(root)
	if err != nil {
		return SourceIdentity{}, err
	}
	src.PatchSHA256 = sha
	src.Untracked = untracked

	submodules, subErr := collectSubmodules(root)
	src.Submodules = submodules
	src.SubmoduleError = subErr
	return src, nil
}

func collectPatch(root string) (string, []UntrackedFile, error) {
	diff, err := gitStat(root, "diff", "HEAD", "--binary", "--no-ext-diff", "--no-color")
	if err != nil {
		return "", nil, fmt.Errorf("读取工作树补丁失败：%w", err)
	}
	out, err := gitOutput(root, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return "", nil, fmt.Errorf("列出未跟踪文件失败：%w", err)
	}
	paths := make([]string, 0)
	for _, p := range strings.Split(out, "\x00") {
		if p != "" {
			paths = append(paths, filepath.ToSlash(p))
		}
	}
	sort.Strings(paths)

	h := sha256.New()
	_, _ = io.WriteString(h, "saker-build-manifest-patch-v1\n")
	_, _ = io.WriteString(h, "diff:\n")
	_, _ = io.WriteString(h, diff)
	_, _ = io.WriteString(h, "\nuntracked:\n")

	untracked := make([]UntrackedFile, 0, len(paths))
	for _, p := range paths {
		size, sum, kind, err := hashFile(filepath.Join(root, filepath.FromSlash(p)))
		if err != nil {
			return "", nil, fmt.Errorf("摘要未跟踪文件 %s：%w", p, err)
		}
		untracked = append(untracked, UntrackedFile{Path: p, Kind: kind, Size: size, SHA256: sum})
		fmt.Fprintf(h, "%s\x00%s\x00%s\x00%d\n", p, kind, sum, size)
	}
	return hex.EncodeToString(h.Sum(nil)), untracked, nil
}

func collectSubmodules(root string) ([]Submodule, *string) {
	pinned := map[string]string{}
	if out, err := gitOutput(root, "ls-tree", "HEAD"); err == nil {
		for _, line := range strings.Split(out, "\n") {
			tab := strings.IndexByte(line, '\t')
			if tab < 0 {
				continue
			}
			fields := strings.Fields(line[:tab])
			if len(fields) < 3 || fields[0] != "160000" {
				continue
			}
			pinned[filepath.ToSlash(line[tab+1:])] = fields[2]
		}
	}
	checkedOut := map[string]Submodule{}
	out, err := gitOutput(root, "submodule", "status", "--recursive")
	if err != nil {
		msg := strings.TrimSpace(err.Error())
		if len(pinned) == 0 {
			return nil, &msg
		}
	} else {
		for _, line := range strings.Split(out, "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			flag := byte(' ')
			if c := line[0]; c == ' ' || c == '+' || c == '-' || c == 'U' {
				flag = c
				line = line[1:]
			}
			fields := strings.Fields(line)
			if len(fields) < 2 {
				continue
			}
			path := filepath.ToSlash(fields[1])
			checkedOut[path] = Submodule{
				Path:         path,
				Commit:       fields[0],
				PinnedCommit: pinned[path],
				Initialized:  flag != '-',
			}
		}
	}
	paths := map[string]struct{}{}
	for p := range pinned {
		paths[p] = struct{}{}
	}
	for p := range checkedOut {
		paths[p] = struct{}{}
	}
	ordered := make([]string, 0, len(paths))
	for p := range paths {
		ordered = append(ordered, p)
	}
	sort.Strings(ordered)
	subs := make([]Submodule, 0, len(ordered))
	for _, p := range ordered {
		if sub, ok := checkedOut[p]; ok {
			if sub.PinnedCommit == "" {
				sub.PinnedCommit = pinned[p]
			}
			subs = append(subs, sub)
			continue
		}
		subs = append(subs, Submodule{Path: p, Commit: pinned[p], PinnedCommit: pinned[p]})
	}
	return subs, nil
}

func gitIdentity(dir string) (commit, branch, subject *string, dirty *bool, err error) {
	c, err := gitOutput(dir, "rev-parse", "HEAD")
	if err != nil || strings.TrimSpace(c) == "" {
		return nil, nil, nil, nil, fmt.Errorf("%s 不是 git checkout", dir)
	}
	commit = ptr(strings.TrimSpace(c))
	if b, err := gitOutput(dir, "rev-parse", "--abbrev-ref", "HEAD"); err == nil {
		branch = ptr(strings.TrimSpace(b))
	}
	if s, err := gitOutput(dir, "log", "-1", "--format=%s"); err == nil {
		subject = ptr(strings.TrimSpace(s))
	}
	status, err := gitStat(dir, "status", "--porcelain")
	if err != nil {
		return nil, nil, nil, nil, err
	}
	d := len(splitLines(status)) > 0
	dirty = &d
	return commit, branch, subject, dirty, nil
}

func hashFile(path string) (size int64, sum, kind string, err error) {
	info, err := os.Lstat(path)
	if err != nil {
		return 0, "", "", err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(path)
		if err != nil {
			return 0, "", "", err
		}
		h := sha256.Sum256([]byte(target))
		return int64(len(target)), hex.EncodeToString(h[:]), "symlink", nil
	}
	if info.IsDir() {
		return 0, "", "", errors.New("是一个目录，不是文件")
	}
	f, err := os.Open(path)
	if err != nil {
		return 0, "", "", err
	}
	defer f.Close()

	head := make([]byte, 8192)
	n, err := io.ReadFull(f, head)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return 0, "", "", err
	}
	head = head[:n]
	binary := false
	for _, b := range head {
		if b == 0 {
			binary = true
			break
		}
	}
	if binary {
		h := sha256.New()
		h.Write(head)
		rest, err := io.Copy(h, f)
		if err != nil {
			return 0, "", "", err
		}
		return int64(n) + rest, hex.EncodeToString(h.Sum(nil)), "file", nil
	}
	rest, err := io.ReadAll(f)
	if err != nil {
		return 0, "", "", err
	}
	data := append(head, rest...)
	if bytesContainsCRLF(data) {
		data = bytesReplaceCRLF(data)
	}
	h := sha256.Sum256(data)
	return int64(len(data)), hex.EncodeToString(h[:]), "file", nil
}

func bytesContainsCRLF(data []byte) bool {
	for i := 1; i < len(data); i++ {
		if data[i] == '\n' && data[i-1] == '\r' {
			return true
		}
	}
	return false
}

func bytesReplaceCRLF(data []byte) []byte {
	out := make([]byte, 0, len(data))
	for i := 0; i < len(data); i++ {
		if data[i] == '\r' && i+1 < len(data) && data[i+1] == '\n' {
			continue
		}
		out = append(out, data[i])
	}
	return out
}

func GitStatusPaths(root, pathspec string) ([]string, error) {
	out, err := gitStat(root, "status", "--porcelain", "--", pathspec)
	if err != nil {
		return nil, err
	}
	return splitLines(out), nil
}

type HarnessSource struct {
	Dir    string
	Origin string
	Found  bool
}

func ResolveHarnessSource(root, explicit string) HarnessSource {
	if p := strings.TrimSpace(explicit); p != "" {
		dir := absFrom(root, p)
		return HarnessSource{Dir: dir, Origin: "flag -harness-dir", Found: isHarnessDir(dir)}
	}
	if p := strings.TrimSpace(os.Getenv("HARNESS_DIR")); p != "" {
		dir := absFrom(root, p)
		return HarnessSource{Dir: dir, Origin: "environment HARNESS_DIR", Found: isHarnessDir(dir)}
	}
	for _, candidate := range []struct {
		path   string
		origin string
	}{
		{filepath.Join(root, ".build", "harness-src"), "default .build/harness-src"},
		{filepath.Join(root, "..", "cyber-harness"), "sibling ../cyber-harness"},
	} {
		if isHarnessDir(candidate.path) {
			abs, err := filepath.Abs(candidate.path)
			if err != nil {
				abs = candidate.path
			}
			return HarnessSource{Dir: abs, Origin: candidate.origin, Found: true}
		}
	}
	return HarnessSource{Dir: filepath.Join(root, ".build", "harness-src"), Origin: "default .build/harness-src"}
}

func isHarnessDir(dir string) bool {
	if dir == "" {
		return false
	}
	info, err := os.Stat(filepath.Join(dir, "go.mod"))
	return err == nil && !info.IsDir()
}

func HarnessCloneHint(root string) string {
	return "找不到 harness 源码：本仓库不内置 harness/。先单独 clone kksty/cyber-harness 的 saker/fixes：" +
		"\n  git clone --branch saker/fixes https://github.com/kksty/cyber-harness.git " + filepath.Join(root, ".build", "harness-src") +
		"\n或把已有 checkout 用 -harness-dir（Go 参数）、HARNESS_DIR 环境变量或 .build/harness-src 指过来。"
}

func absFrom(root, p string) string {
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Join(root, p)
}

func manifestPath(root, path string) string {
	abs := absFrom(root, path)
	if rel, err := filepath.Rel(root, abs); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return filepath.ToSlash(rel)
	}
	return filepath.ToSlash(abs)
}

func ptr[T any](v T) *T { return &v }
