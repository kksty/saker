//go:build windows

package host

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestChildEnvPathFixupOnWindows(t *testing.T) {
	gitDir := filepath.Join(t.TempDir(), "Git", "usr", "bin")
	if err := os.MkdirAll(gitDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(gitDir, "ls.exe"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ProgramFiles", filepath.Dir(filepath.Dir(filepath.Dir(gitDir))))
	t.Setenv("ProgramFiles(x86)", "")
	t.Setenv("LOCALAPPDATA", "")
	original := `C:\Windows\System32`
	t.Setenv("PATH", original)

	h := &Host{cfg: Config{Logf: func(string, ...any) {}}}
	env := h.childEnv(nil)
	path := envValue(env, "PATH")
	if path != gitDir+`;`+original {
		t.Fatalf("PATH = %q, want %q", path, gitDir+`;`+original)
	}
	n := 0
	for _, kv := range env {
		if k, _, ok := strings.Cut(kv, "="); ok && strings.EqualFold(k, "PATH") {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("PATH defined %d times", n)
	}
}

func TestChildEnvFindsPortableGitInChildPath(t *testing.T) {
	root := filepath.Join(t.TempDir(), "Portable Git")
	gitDir := filepath.Join(root, "cmd")
	coreutils := filepath.Join(root, "usr", "bin")
	for _, file := range []string{filepath.Join(gitDir, "git.exe"), filepath.Join(coreutils, "ls.exe")} {
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("ProgramFiles", "")
	t.Setenv("ProgramFiles(x86)", "")
	t.Setenv("LOCALAPPDATA", "")
	t.Setenv("PATH", `C:\Windows\System32`)

	h := &Host{cfg: Config{Logf: func(string, ...any) {}}}
	if got, want := envValue(h.childEnv([]string{"Path=" + gitDir}), "PATH"), coreutils+`;`+gitDir; got != want {
		t.Fatalf("PATH = %q, want %q", got, want)
	}
}
