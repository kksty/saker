package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kksty/saker/internal/ledger"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/project"
	"github.com/kksty/saker/internal/store"
)

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("saker-repair", flag.ContinueOnError)
	dir := fs.String("project", "", "暂停项目的绝对目录（先停止 saker）")
	intent := fs.String("intent", "", "精确的意图 ID")
	ingest := fs.Bool("ingest", false, "幂等补写该意图最近一次未完成的事实/证据入账（不重跑执行者）")
	reconcilePlaybooks := fs.Bool("reconcile-playbooks", false, "按当前来源与内容规则校正已有打法的存储状态；只降级，不自动重新确认")
	reclassifyService := fs.Bool("reclassify-service", false, "离线规划存量 kind=service 事实的迁移；默认只预览，--commit 才写库")
	includeReview := fs.Bool("include-review", false, "与 --reclassify-service --commit 连用：同时执行被标记为需人工复核的改判")
	decisionsPath := fs.String("decisions", "", "与 --reclassify-service 连用：JSON 文件，fact_id -> 目标 kind（note/host/vuln/access/cred/keep）")
	repairHost := fs.Bool("repair-host-titles", false, "离线修复历史 kind=host 事实的标题原值；默认只预览，--commit 才写库")
	hostDecisions := fs.String("host-decisions", "", "与 --repair-host-titles 连用：JSON 文件，fact_id -> 新主机标题（用于人工复核项）")
	exportAudit := fs.String("export-migration-audit", "", "从账本重新导出已保存的迁移审计（审计 ID 或 latest）到项目的 migrations 目录")
	commit := fs.Bool("commit", false, "执行已校对的修复；默认只预览")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *exportAudit != "" && (*reclassifyService || *reconcilePlaybooks || *ingest || *includeReview || *decisionsPath != "" || *repairHost || *hostDecisions != "") {
		return fmt.Errorf("--export-migration-audit 不能与其他修复操作同时使用")
	}
	if *reconcilePlaybooks && *ingest {
		return fmt.Errorf("--reconcile-playbooks 不能与 --ingest 同时使用")
	}
	if *reclassifyService && *ingest {
		return fmt.Errorf("--reclassify-service 不能与 --ingest 同时使用")
	}
	if *reclassifyService && *reconcilePlaybooks {
		return fmt.Errorf("--reclassify-service 不能与 --reconcile-playbooks 同时使用")
	}
	if *repairHost && (*ingest || *reclassifyService || *reconcilePlaybooks) {
		return fmt.Errorf("--repair-host-titles 不能与其他修复操作同时使用")
	}
	if *includeReview && !*reclassifyService {
		return fmt.Errorf("--include-review 只能与 --reclassify-service 同时使用")
	}
	if *decisionsPath != "" && !*reclassifyService {
		return fmt.Errorf("--decisions 只能与 --reclassify-service 同时使用")
	}
	if *hostDecisions != "" && !*repairHost {
		return fmt.Errorf("--host-decisions 只能与 --repair-host-titles 同时使用")
	}
	if !filepath.IsAbs(*dir) {
		if *reclassifyService || *repairHost || *exportAudit != "" {
			return fmt.Errorf("必须提供暂停项目的绝对路径 --project")
		}
		return fmt.Errorf("必须提供 --project 和精确的 --intent")
	}
	if !*reconcilePlaybooks && !*reclassifyService && !*repairHost && *exportAudit == "" && (!filepath.IsLocal(*intent) || *intent == "." || filepath.Base(*intent) != *intent || strings.ContainsAny(*intent, "/\\")) {
		return fmt.Errorf("必须提供 --project 和精确的 --intent")
	}
	raw, err := os.ReadFile(filepath.Join(*dir, project.ManifestFile))
	if err != nil {
		return err
	}
	var manifest project.Manifest
	if err = json.Unmarshal(raw, &manifest); err != nil {
		return err
	}
	if err := project.ValidateAutoEvidenceLimit(manifest.AutoEvidenceLimit); err != nil {
		return err
	}
	if !manifest.Paused {
		return fmt.Errorf("项目必须暂停，且修复时 saker 必须已停止")
	}
	ledgerPath := filepath.Join(*dir, "ledger.sqlite")
	if *exportAudit != "" {
		return runExportMigrationAudit(*dir, *exportAudit, stdout)
	}
	db, err := store.ReadSnapshot(ledgerPath)
	if err != nil {
		return err
	}
	if *repairHost {
		return runHostTitleRepair(*dir, *commit, *hostDecisions, stdout, db)
	}
	if *reclassifyService {
		return runServiceReclassify(*dir, *commit, *includeReview, *decisionsPath, stdout, db)
	}
	if *reconcilePlaybooks {
		return reconcileStoredPlaybooks(*dir, *commit, stdout, db)
	}
	known := false
	for _, in := range db.Intents {
		if in.ID == *intent {
			known = true
			break
		}
	}
	if !known {
		return fmt.Errorf("项目中没有意图 %s", *intent)
	}
	work := filepath.Join(*dir, "cases", *intent)
	if *ingest {
		var run model.Run
		found := false
		for _, r := range db.Runs {
			if r.IntentID != *intent || r.Ingest == nil || r.Ingest.Committed {
				continue
			}
			if !found || r.StartedAt.After(run.StartedAt) {
				run, found = r, true
			}
		}
		if !found {
			return fmt.Errorf("意图 %s 没有未完成的事实/证据入账", *intent)
		}
		if now := ledger.Consumed(work); now != run.Ingest.CursorBefore {
			return fmt.Errorf("消费游标已从 %d 变为 %d（后续运行已处理），不能用 run %s 补写；先核对最新运行", run.Ingest.CursorBefore, now, run.ID)
		}
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(map[string]any{"run_id": run.ID, "ingest": run.Ingest}); err != nil || !*commit {
			return err
		}
		st, err := store.OpenSQLite(ledgerPath)
		if err != nil {
			return err
		}
		defer st.Close()
		backup := filepath.Join(*dir, "ledger-before-ingest-"+time.Now().Format("20060102-150405.000000000")+".sqlite")
		if err := st.BackupTo(backup); err != nil {
			return err
		}
		ing := &ledger.Ingestor{Store: st, EvidenceLimitSource: model.EvidenceLimitSourceUnset, RunsDir: filepath.Join(*dir, "runs")}
		if manifest.AutoEvidenceLimit != nil {
			ing.MaxEvidence = *manifest.AutoEvidenceLimit
			ing.EvidenceLimitSource = model.EvidenceLimitSourceProject
		}
		outcome := ing.Settle(run.ID, run.IntentID, filepath.Join(*dir, "cases"), work, run.StartedAt)
		body, _ := json.MarshalIndent(outcome, "", "  ")
		fmt.Fprintln(stdout, string(body))
		fmt.Fprintln(stdout, "修复前备份", backup)
		if !outcome.Committed {
			return fmt.Errorf("仍有 %d 条声明未补写，原因见 ingest.pending/reasons", len(outcome.Pending))
		}
		return nil
	}
	plan, err := ledger.PlanCursorRepair(db, filepath.Join(*dir, "cases"), work, *intent)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	if err = enc.Encode(plan); err != nil {
		return err
	}
	if !*commit {
		return nil
	}
	if plan.Through <= plan.Before {
		return fmt.Errorf("没有待修复游标")
	}
	if len(plan.Problems) > 0 {
		return fmt.Errorf("存在未核对的断言，未修改游标")
	}
	stamp := time.Now().Format("20060102-150405.000000000")
	record := filepath.Join(work, ledger.HandoffDir, "cursor-repair-"+stamp+".json")
	backup, _ := json.MarshalIndent(map[string]any{"plan": plan, "project": manifest.ID, "intent": *intent, "at": time.Now()}, "", "  ")
	if err = os.WriteFile(record, backup, 0600); err != nil {
		return err
	}
	if err = ledger.CommitCursorRepair(work, plan); err != nil {
		return err
	}
	fmt.Fprintln(stdout, "游标已修复；回滚时按审计文件中的 before 恢复 facts.offset。账本未改写。")
	return nil
}

func reconcileStoredPlaybooks(dir string, commit bool, stdout io.Writer, db store.DB) error {
	changes := store.PlanPlaybookReconcile(db)
	payload := map[string]any{
		"changes":   changes,
		"count":     len(changes),
		"committed": false,
	}
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	if !commit || len(changes) == 0 {
		return enc.Encode(payload)
	}
	ledgerPath := filepath.Join(dir, "ledger.sqlite")
	st, err := store.OpenSQLite(ledgerPath)
	if err != nil {
		return err
	}
	defer st.Close()
	backup := filepath.Join(dir, "ledger-before-playbooks-"+time.Now().Format("20060102-150405.000000000")+".sqlite")
	if err := st.BackupTo(backup); err != nil {
		return err
	}
	applied, err := st.ReconcilePlaybooks()
	if err != nil {
		return err
	}
	payload["committed"] = true
	payload["applied"] = len(applied)
	payload["backup"] = backup
	return enc.Encode(payload)
}

type serviceReclassifyCommitResult struct {
	Committed            bool                           `json:"committed"`
	Counts               ledger.Counts                  `json:"counts"`
	Applied              []string                       `json:"applied"`
	Skipped              []ledger.ServiceReclassifyItem `json:"skipped"`
	Backup               string                         `json:"backup"`
	Audit                string                         `json:"audit"`
	AuditID              string                         `json:"audit_id,omitempty"`
	PlaybooksToReconfirm []string                       `json:"playbooks_to_reconfirm"`
}

func runServiceReclassify(dir string, commit, includeReview bool, decisionsPath string, stdout io.Writer, db store.DB) error {
	decisions, err := readServiceReclassifyDecisions(decisionsPath)
	if err != nil {
		return err
	}
	plan := ledger.PlanServiceReclassify(db)
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	if !commit {
		return enc.Encode(plan)
	}
	ledgerPath := filepath.Join(dir, "ledger.sqlite")
	st, err := store.OpenSQLite(ledgerPath)
	if err != nil {
		return err
	}
	defer st.Close()
	if err := ledger.PreflightServiceReclassify(st, plan, includeReview, decisions); err != nil {
		return err
	}
	now := time.Now()
	stamp := now.Format("20060102-150405.000000000")
	backup := filepath.Join(dir, "ledger-before-reclassify-"+stamp+".sqlite")
	if err := st.BackupTo(backup); err != nil {
		return err
	}
	applied, skipped, audit, err := ledger.ApplyServiceReclassifyAudited(st, plan, includeReview, decisions, ledger.ServiceReclassifyAuditOptions{Backup: backup, At: now})
	if err != nil {
		return err
	}
	if applied == nil {
		applied = []string{}
	}
	if skipped == nil {
		skipped = []ledger.ServiceReclassifyItem{}
	}
	playbooks := audit.PlaybooksToReconfirm
	if playbooks == nil {
		playbooks = []string{}
	}
	auditPath := filepath.Join(dir, "migrations", "reclassify-service-"+stamp+".json")
	if err := writeServiceReclassifyAudit(auditPath, audit); err != nil {
		if len(audit.Applied) > 0 {
			return fmt.Errorf("写入迁移审计外部副本失败（账本已提交，审计 %s 已保存在账本，备份在 %s；可用 --export-migration-audit %s 重新导出）：%w", audit.ID, backup, audit.ID, err)
		}
		return fmt.Errorf("写入迁移审计外部副本失败（本次没有可提交的迁移变更，账本未修改）：%w", err)
	}
	return enc.Encode(serviceReclassifyCommitResult{
		Committed:            true,
		Counts:               plan.Counts,
		Applied:              applied,
		Skipped:              skipped,
		Backup:               backup,
		Audit:                auditPath,
		AuditID:              audit.ID,
		PlaybooksToReconfirm: playbooks,
	})
}

func readServiceReclassifyDecisions(path string) (map[string]string, error) {
	decisions := map[string]string{}
	if strings.TrimSpace(path) == "" {
		return decisions, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取 decisions 文件 %s 失败：%w", path, err)
	}
	if err := json.Unmarshal(raw, &decisions); err != nil {
		return nil, fmt.Errorf("decisions 文件必须是 fact_id → 目标 kind 的 JSON 对象：%w", err)
	}
	if decisions == nil {
		decisions = map[string]string{}
	}
	return decisions, nil
}

func writeServiceReclassifyAudit(path string, audit ledger.ServiceReclassifyAudit) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	if audit.Decisions == nil {
		audit.Decisions = map[string]string{}
	}
	if audit.Applied == nil {
		audit.Applied = []string{}
	}
	if audit.Skipped == nil {
		audit.Skipped = []ledger.ServiceReclassifyItem{}
	}
	if audit.PlaybooksToReconfirm == nil {
		audit.PlaybooksToReconfirm = []string{}
	}
	raw, err := json.MarshalIndent(audit, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	return os.WriteFile(path, raw, 0600)
}

func migrationAuditFilePrefix(kind string) (string, bool) {
	switch kind {
	case ledger.ServiceReclassifyAuditKind:
		return "reclassify-service", true
	case ledger.HostTitleRepairAuditKind:
		return "host-title-repair", true
	}
	return "", false
}

func runExportMigrationAudit(dir, auditID string, stdout io.Writer) error {
	st, err := store.OpenSQLite(filepath.Join(dir, "ledger.sqlite"))
	if err != nil {
		return err
	}
	defer st.Close()
	var audit store.MigrationAudit
	if strings.EqualFold(strings.TrimSpace(auditID), "latest") {
		audits := st.MigrationAudits()
		for i := len(audits) - 1; i >= 0; i-- {
			if _, ok := migrationAuditFilePrefix(audits[i].Kind); !ok {
				continue
			}
			audit = audits[i]
			break
		}
		if audit.ID == "" {
			return fmt.Errorf("账本中没有可导出的迁移审计")
		}
	} else {
		found, ok := st.MigrationAuditByID(auditID)
		if !ok {
			return fmt.Errorf("账本中没有迁移审计 %s", auditID)
		}
		audit = found
	}
	prefix, ok := migrationAuditFilePrefix(audit.Kind)
	if !ok {
		return fmt.Errorf("迁移审计 %s 的类型 %s 不支持导出", audit.ID, audit.Kind)
	}
	path := filepath.Join(dir, "migrations", prefix+"-"+audit.ID+".json")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	raw := append([]byte(nil), audit.Payload...)
	if !json.Valid(raw) {
		return fmt.Errorf("账本中的迁移审计 %s 不是有效 JSON", audit.ID)
	}
	raw = append(raw, '\n')
	if err := os.WriteFile(path, raw, 0600); err != nil {
		return err
	}
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(map[string]any{"audit": path, "id": audit.ID})
}
