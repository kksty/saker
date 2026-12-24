package host

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"sort"
	"strings"

	"github.com/kksty/saker/internal/platform"
)

type procInfo struct {
	PID            int    `json:"ProcessId"`
	ParentPID      int    `json:"ParentProcessId"`
	Name           string `json:"Name"`
	CommandLine    string `json:"CommandLine"`
	ExecutablePath string `json:"ExecutablePath"`
}

type OrphanSweep struct {
	Candidates int
	Reaped     int
	Failed     int
	DryRun     bool
	Details    []string
}

var listProcesses = listProcessesPlatform

var terminateProcess = terminateProcessPlatform

func SweepOrphans(ctx context.Context, dataDir string, logf func(string, ...any)) (OrphanSweep, error) {
	if logf == nil {
		logf = func(string, ...any) {}
	}
	out := OrphanSweep{DryRun: cleanupDryRun()}
	if strings.TrimSpace(dataDir) == "" {
		return out, nil
	}
	procs, err := listProcesses(ctx)
	if err != nil {
		return out, fmt.Errorf("枚举宿主进程：%w", err)
	}
	rec, _, _ := ReadRecord(dataDir)
	targets := orphanCandidates(procs, dataDir, os.Getpid())
	out.Candidates = len(targets)
	for _, p := range targets {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		detail := fmt.Sprintf("pid=%d cmd=%s", p.PID, clipCommand(p.CommandLine, 200))
		if out.DryRun {
			logf("host_event=orphan_candidate pid=%d cmd=%q", p.PID, clipCommand(p.CommandLine, 300))
			out.Details = append(out.Details, "candidate "+detail)
			continue
		}
		gentle := rec.PID > 0 && p.PID == rec.PID
		logf("host_event=orphan_reaped pid=%d cmd=%q", p.PID, clipCommand(p.CommandLine, 300))
		if err := terminateProcess(p.PID, gentle); err != nil {
			out.Failed++
			logf("host_event=orphan_kill_failed pid=%d err=%q", p.PID, err.Error())
			continue
		}
		out.Reaped++
		out.Details = append(out.Details, "reaped "+detail)
	}
	return out, nil
}

func cleanupDryRun() bool {
	return strings.EqualFold(strings.TrimSpace(os.Getenv("SAKER_HOST_CLEANUP")), "dry")
}

func orphanCandidates(procs []procInfo, dataDir string, selfPID int) []procInfo {
	return orphanCandidatesFor(runtime.GOOS, procs, dataDir, selfPID)
}

func orphanCandidatesFor(goos string, procs []procInfo, dataDir string, selfPID int) []procInfo {
	protected := familyPIDs(procs, selfPID)
	var out []procInfo
	for _, p := range procs {
		if p.PID <= 0 || protected[p.PID] {
			continue
		}
		if !isHarnessName(p.Name) && !isHarnessName(platform.ExecutableBase(p.ExecutablePath)) {
			continue
		}
		if !commandBelongsToFor(goos, p.CommandLine, dataDir) {
			continue
		}
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PID < out[j].PID })
	return out
}

func familyPIDs(procs []procInfo, selfPID int) map[int]bool {
	if selfPID <= 0 {
		return map[int]bool{}
	}
	parent := make(map[int]int, len(procs))
	children := make(map[int][]int, len(procs))
	for _, p := range procs {
		parent[p.PID] = p.ParentPID
		if p.ParentPID != 0 {
			children[p.ParentPID] = append(children[p.ParentPID], p.PID)
		}
	}
	protected := map[int]bool{selfPID: true}
	for pid, depth := selfPID, 0; depth < 64; depth++ {
		pp := parent[pid]
		if pp <= 0 || protected[pp] {
			break
		}
		protected[pp] = true
		pid = pp
	}
	queue := []int{selfPID}
	for len(queue) > 0 {
		pid := queue[0]
		queue = queue[1:]
		for _, child := range children[pid] {
			if protected[child] {
				continue
			}
			protected[child] = true
			queue = append(queue, child)
		}
	}
	return protected
}

func isHarnessName(name string) bool {
	base := strings.ToLower(platform.TrimExecutableSuffix(strings.TrimSpace(platform.ExecutableBase(name))))
	switch base {
	case "aiscan", "aiscan-full", "cyber-harness", "cyber-scan":
		return true
	}
	return false
}

func commandBelongsTo(commandLine, dataDir string) bool {
	return commandBelongsToFor(runtime.GOOS, commandLine, dataDir)
}

func commandBelongsToFor(goos, commandLine, dataDir string) bool {
	return platform.ContainsPathSegment(goos, commandLine, dataDir)
}

func clipCommand(s string, n int) string {
	s = strings.TrimSpace(s)
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[:n]) + "…"
}

func parseProcessJSON(data []byte) ([]procInfo, error) {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" {
		return nil, nil
	}
	if strings.HasPrefix(trimmed, "{") {
		var one procInfo
		if err := json.Unmarshal([]byte(trimmed), &one); err != nil {
			return nil, err
		}
		return []procInfo{one}, nil
	}
	var many []procInfo
	if err := json.Unmarshal([]byte(trimmed), &many); err != nil {
		return nil, err
	}
	return many, nil
}
