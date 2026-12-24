package buildinfo

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

func executableSuffix(goos string) string {
	if goos == "windows" {
		return ".exe"
	}
	return ""
}

func TargetPlatform() (goos, goarch string) { return targetPlatform() }

func ExecutableSuffix() string {
	goos, _ := targetPlatform()
	return executableSuffix(goos)
}

func targetPlatform() (goos, goarch string) {
	goos = goEnv("GOOS")
	goarch = goEnv("GOARCH")
	if goos == "" {
		goos = runtime.GOOS
	}
	if goarch == "" {
		goarch = runtime.GOARCH
	}
	return goos, goarch
}

func goEnv(name string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", "env", name)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return ""
	}
	return strings.TrimSpace(stdout.String())
}

func collectPlatform(goos, goarch string) Platform {
	p := Platform{
		GOOS:   goos,
		GOARCH: goarch,
		Errors: map[string]string{},
	}
	if out, err := probeCommand("go", "version"); err != nil {
		p.Errors["go"] = err.Error()
		p.GOVersion = runtime.Version()
	} else {
		p.GOVersion = out
	}
	p.NodeVersion = probeVersion("node", "node", &p)
	p.PNPMVersion = probeVersion("pnpm", "pnpm", &p)
	p.GitVersion = probeVersion("git", "git", &p)
	if len(p.Errors) == 0 {
		p.Errors = nil
	}
	return p
}

func probeVersion(field, command string, p *Platform) *string {
	out, err := probeCommand(command, "--version")
	if err != nil {
		p.Errors[field] = err.Error()
		return nil
	}
	return ptr(out)
}

func probeCommand(name string, args ...string) (string, error) {
	path, err := exec.LookPath(name)
	if err != nil {
		return "", fmt.Errorf("找不到 %s（PATH 中不可执行）", name)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(buf.String())
		if msg != "" {
			return "", fmt.Errorf("%s 执行失败（%s）：%s", name, path, clipText(msg, 300))
		}
		return "", fmt.Errorf("%s 执行失败（%s）：%w", name, path, err)
	}
	return strings.TrimSpace(buf.String()), nil
}

func clipText(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n]) + "…"
}
