package host

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func fakeGit(t *testing.T) string {
	t.Helper()
	pf := t.TempDir()
	bin := filepath.Join(pf, "Git", "usr", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "ls.exe"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	return bin
}

func TestChildEnvAddsCoreutilsOnWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows PATH fixup")
	}
	bin := fakeGit(t)
	t.Setenv("ProgramFiles", filepath.Dir(filepath.Dir(filepath.Dir(bin))))
	t.Setenv("ProgramFiles(x86)", "")
	t.Setenv("LOCALAPPDATA", "")
	t.Setenv("PATH", `C:\Windows\System32`)

	h := &Host{cfg: Config{Logf: func(string, ...any) {}}}
	path := envValue(h.childEnv(nil), "PATH")
	if !strings.HasPrefix(path, bin+string(os.PathListSeparator)) {
		t.Fatalf("PATH = %q, want it to start with %q", path, bin)
	}
	if !hasExe(path, "ls.exe") {
		t.Fatalf("ls.exe still not resolvable: %q", path)
	}
}

func TestChildEnvLeavesGoodPathAlone(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows PATH fixup")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ls.exe"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)

	h := &Host{cfg: Config{Logf: func(string, ...any) {}}}
	if got := envValue(h.childEnv(nil), "PATH"); got != dir {
		t.Fatalf("PATH = %q, want %q", got, dir)
	}
}

func TestChildEnvAppliesOverrides(t *testing.T) {
	t.Setenv("SAKER_HOST_TEST", "old")
	h := &Host{cfg: Config{Logf: func(string, ...any) {}}}
	env := h.childEnv([]string{"SAKER_HOST_TEST=new"})
	if got := envValue(env, "SAKER_HOST_TEST"); got != "new" {
		t.Fatalf("override = %q", got)
	}
	n := 0
	for _, kv := range env {
		if strings.HasPrefix(kv, "SAKER_HOST_TEST=") {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("SAKER_HOST_TEST appears %d times", n)
	}
}

func TestChildEnvDropsInheritedPrefixes(t *testing.T) {
	t.Setenv("CYBER_API_KEY", "inherited-key")
	t.Setenv("cyber_base_url", "http://inherited:1")
	t.Setenv("CYBER_MODEL", "inherited-model")
	h := &Host{cfg: Config{
		Logf:            func(string, ...any) {},
		DropEnvPrefixes: []string{"CYBER_"},
		Env:             []string{"CYBER_MODEL=profile-model"},
	}}
	env := h.childEnv(h.cfg.Env)
	if got := envValue(env, "CYBER_API_KEY"); got != "" {
		t.Fatalf("inherited key survived: %q", got)
	}
	if got := envValue(env, "CYBER_BASE_URL"); got != "" {
		t.Fatalf("inherited base URL survived: %q", got)
	}
	if got := envValue(env, "CYBER_MODEL"); got != "profile-model" {
		t.Fatalf("profile model = %q", got)
	}
}

func TestChildEnvKeepsHarnessToolExclusions(t *testing.T) {
	t.Setenv("CYBER_EXCLUDE_TOOLS", "ioa")
	h := &Host{cfg: Config{Logf: t.Logf}}
	if got := envValue(h.childEnv(nil), "CYBER_EXCLUDE_TOOLS"); got != "ioa" {
		t.Fatalf("inherited tool exclusion = %q, want ioa", got)
	}
	h.cfg.DropEnvPrefixes = []string{"CYBER_"}
	if got := envValue(h.childEnv([]string{"CYBER_EXCLUDE_TOOLS=subagent"}), "CYBER_EXCLUDE_TOOLS"); got != "subagent" {
		t.Fatalf("explicit tool exclusion = %q, want subagent", got)
	}
}

func TestEnvValueIsCaseInsensitive(t *testing.T) {
	env := []string{"Path=C:\\a", "PATH=C:\\b"}
	if got := envValue(env, "PATH"); got != `C:\b` {
		t.Fatalf("envValue = %q", got)
	}
	setEnv(&env, "path", `C:\c`)
	if got := envValue(env, "PATH"); got != `C:\c` {
		t.Fatalf("after setEnv = %q (%v)", got, env)
	}
}
