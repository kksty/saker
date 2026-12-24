package host

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/kksty/saker/internal/aopexec"
)

const (
	staleSuffix        = ".stale"
	staleInvalidSuffix = ".stale.invalid"
	maxSweepDetails    = 20
)

type Swept struct {
	Cleaned int
	Kept    int
	Failed  int
	Details []string
}

func SweepStaleSessions(ctx context.Context, dataDir, currentEndpoint string, logf func(string, ...any), agentID ...string) (Swept, error) {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	agent := LocalAgent
	if len(agentID) > 0 {
		agent = agentID[0]
	}
	var out Swept
	if strings.TrimSpace(dataDir) == "" {
		return out, nil
	}
	currentEndpoint = strings.TrimRight(strings.TrimSpace(currentEndpoint), "/")
	patterns := []string{
		filepath.Join(dataDir, "projects", "*", "cases", "*", ".saker", "aop-session.json"),
		filepath.Join(dataDir, "projects", "*", "commander", ".saker", "aop-session.json"),
	}
	for _, pattern := range patterns {
		paths, err := filepath.Glob(pattern)
		if err != nil {
			return out, fmt.Errorf("扫描会话指针：%w", err)
		}
		for _, path := range paths {
			if err := ctx.Err(); err != nil {
				return out, err
			}
			sweepMarker(path, currentEndpoint, agent, &out, logf)
		}
	}
	return out, nil
}

func sweepMarker(path, currentEndpoint, agent string, out *Swept, logf func(string, ...any)) {
	workDir := filepath.Dir(filepath.Dir(path))
	info, ok := aopexec.ReadSession(workDir)
	if !ok {
		renameStale(path, staleInvalidSuffix, "invalid", out, logf)
		return
	}
	if !IsLoopbackEndpoint(info.URL) {
		out.Kept++
		return
	}
	if info.Node != "" && info.Node != "local" {
		out.Kept++
		return
	}
	if sameEndpoint(info.URL, currentEndpoint) {
		if info.Agent == "" || info.Agent == agent {
			out.Kept++
			return
		}
		out.Kept++
		return
	}
	renameStale(path, staleSuffix, "endpoint "+info.URL+" != "+currentEndpoint, out, logf)
}

func sameEndpoint(a, b string) bool {
	a = strings.TrimRight(strings.TrimSpace(a), "/")
	b = strings.TrimRight(strings.TrimSpace(b), "/")
	if a == "" || b == "" {
		return false
	}
	return strings.EqualFold(a, b)
}

func renameStale(path, suffix, why string, out *Swept, logf func(string, ...any)) {
	target := path + suffix
	_ = os.Remove(target)
	if err := os.Rename(path, target); err != nil {
		out.Failed++
		logf("host_event=session_marker_stale_failed path=%s err=%q", path, err.Error())
		return
	}
	out.Cleaned++
	if len(out.Details) < maxSweepDetails {
		out.Details = append(out.Details, fmt.Sprintf("%s -> %s（%s）", path, filepath.Base(target), why))
	}
	logf("host_event=session_marker_stale path=%s reason=%q", path, why)
}
