package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kksty/saker/internal/ledger"
	"github.com/kksty/saker/internal/store"
)

type hostTitleRepairCommitResult struct {
	Committed bool                            `json:"committed"`
	Counts    ledger.HostTitleRepairCounts    `json:"counts"`
	Applied   []ledger.HostTitleRepairApplied `json:"applied"`
	Skipped   []ledger.HostTitleRepairItem    `json:"skipped"`
	Backup    string                          `json:"backup"`
	Audit     string                          `json:"audit"`
	AuditID   string                          `json:"audit_id,omitempty"`
}

func readHostTitleRepairDecisions(path string) (map[string]string, error) {
	decisions := map[string]string{}
	if strings.TrimSpace(path) == "" {
		return decisions, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取 host decisions 文件 %s 失败：%w", path, err)
	}
	if err := json.Unmarshal(raw, &decisions); err != nil {
		return nil, fmt.Errorf("host decisions 文件必须是 fact_id → 新标题的 JSON 对象：%w", err)
	}
	if decisions == nil {
		decisions = map[string]string{}
	}
	return decisions, nil
}

func runHostTitleRepair(dir string, commit bool, decisionsPath string, stdout io.Writer, db store.DB) error {
	decisions, err := readHostTitleRepairDecisions(decisionsPath)
	if err != nil {
		return err
	}
	plan := ledger.PlanHostTitleRepairs(db)
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	if !commit {
		return enc.Encode(plan)
	}
	st, err := store.OpenSQLite(filepath.Join(dir, "ledger.sqlite"))
	if err != nil {
		return err
	}
	defer st.Close()
	now := time.Now()
	stamp := now.Format("20060102-150405.000000000")
	backup := filepath.Join(dir, "ledger-before-host-repair-"+stamp+".sqlite")
	if err := st.BackupTo(backup); err != nil {
		return err
	}
	applied, skipped, audit, err := ledger.ApplyHostTitleRepairs(st, plan, decisions, ledger.HostTitleRepairAuditOptions{Backup: backup, At: now})
	if err != nil {
		return err
	}
	if applied == nil {
		applied = []ledger.HostTitleRepairApplied{}
	}
	if skipped == nil {
		skipped = []ledger.HostTitleRepairItem{}
	}
	auditPath := filepath.Join(dir, "migrations", "host-title-repair-"+stamp+".json")
	if err := writeHostTitleRepairAudit(auditPath, audit); err != nil {
		if len(audit.Applied) > 0 {
			return fmt.Errorf("写入 host 标题修复审计外部副本失败（账本已提交，审计 %s 已保存在账本，备份在 %s；可用 --export-migration-audit %s 重新导出）：%w", audit.ID, backup, audit.ID, err)
		}
		return fmt.Errorf("写入 host 标题修复审计外部副本失败（本次没有可提交的标题修复，账本未修改）：%w", err)
	}
	return enc.Encode(hostTitleRepairCommitResult{
		Committed: true, Counts: plan.Counts, Applied: applied, Skipped: skipped,
		Backup: backup, Audit: auditPath, AuditID: audit.ID,
	})
}

func writeHostTitleRepairAudit(path string, audit ledger.HostTitleRepairAudit) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	if audit.Decisions == nil {
		audit.Decisions = map[string]string{}
	}
	if audit.Applied == nil {
		audit.Applied = []ledger.HostTitleRepairApplied{}
	}
	if audit.Skipped == nil {
		audit.Skipped = []ledger.HostTitleRepairItem{}
	}
	raw, err := json.MarshalIndent(audit, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	return os.WriteFile(path, raw, 0600)
}
