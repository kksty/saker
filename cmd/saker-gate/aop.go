package main

import (
	"errors"
	"fmt"

	"github.com/kksty/saker/internal/buildinfo"
)

type skipStep struct{ reason string }

func (s skipStep) Error() string { return s.reason }

func runAOPProtoCheck(root string, harness buildinfo.HarnessSource) (*buildinfo.AOPProtoInfo, error) {
	info := buildinfo.CheckAOPProto(root, harness.Dir)
	switch info.Status {
	case buildinfo.AOPProtoStatusSkipped:
		reason := ""
		if info.Reason != nil {
			reason = *info.Reason
		}
		return info, skipStep{reason: reason}
	case buildinfo.AOPProtoStatusMismatch:
		return info, errors.New(buildinfo.AOPProtoMismatchMessage(info))
	}
	return info, nil
}

func runCheckAOPProtos(cfg config) error {
	root, err := repoRoot()
	if err != nil {
		return err
	}
	harness := buildinfo.ResolveHarnessSource(root, cfg.harnessDir)
	info, err := runAOPProtoCheck(root, harness)
	fmt.Printf("saker-gate: %s\n", buildinfo.AOPProtoSummary(info))
	var skip skipStep
	if errors.As(err, &skip) {
		fmt.Println("saker-gate: AOP proto 检查跳过：harness 源缺失时与 gate 行为一致（记录 skip，不失败）")
		return nil
	}
	return err
}

func runSyncAOPProtos(cfg config) error {
	root, err := repoRoot()
	if err != nil {
		return err
	}
	harness := buildinfo.ResolveHarnessSource(root, cfg.harnessDir)
	if !harness.Found {
		return errors.New(buildinfo.HarnessCloneHint(root))
	}
	result, err := buildinfo.SyncAOPProto(root, harness.Dir, cfg.aopDryRun)
	if err != nil {
		return err
	}
	mode := "同步"
	if result.DryRun {
		mode = "dry-run（不写盘）"
	}
	fmt.Printf("saker-gate: %s AOP 生成代码 ← %s%s\n", mode, result.HarnessDir, aopCommitSuffix(result.HarnessCommit))
	written := 0
	for _, file := range result.Files {
		if !file.Written {
			continue
		}
		written++
		verb := "写入"
		if result.DryRun {
			verb = "将写入"
		}
		fmt.Printf("  %s %s ← %s\n", verb, file.Path, file.HarnessPath)
	}
	if written == 0 {
		fmt.Printf("  %d 个文件已是最新\n", len(result.Files))
	}

	info, err := runAOPProtoCheck(root, harness)
	fmt.Printf("saker-gate: %s\n", buildinfo.AOPProtoSummary(info))
	if result.DryRun {
		if err != nil {
			fmt.Println("saker-gate: dry-run 未写盘；重新运行不带 -aop-dry-run 即可应用上面的更新")
		}
		return nil
	}
	return err
}

func aopCommitSuffix(commit *string) string {
	if commit == nil || *commit == "" {
		return ""
	}
	return "@" + *commit
}
