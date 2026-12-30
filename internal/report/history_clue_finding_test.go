package report

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
)

func TestHistoryFlagsClueCorrectedIntoFindingWhileUnrelatedIntentStaysCurrent(t *testing.T) {
	cases := []struct {
		name    string
		clue    func(evidenceID string) model.Fact
		promote func(f *model.Fact, evidenceID string)
	}{
		{
			name: "role clue later gets evidence",
			clue: func(string) model.Fact {
				return model.Fact{
					IntentID: "in_1", Kind: "vuln", Title: "待核实越权", Summary: "当时没有可核对原件",
					Origin: model.OriginDeclared,
				}
			},
			promote: func(f *model.Fact, evidenceID string) {
				f.EvidenceIDs = []string{evidenceID}
			},
		},
		{
			name: "non-finding clue is corrected into a finding",
			clue: func(evidenceID string) model.Fact {
				return model.Fact{
					IntentID: "in_1", Kind: "note", Title: "待核实越权", Summary: "当时只记为线索",
					EvidenceIDs: []string{evidenceID}, Origin: model.OriginDeclared,
				}
			},
			promote: func(f *model.Fact, _ string) {
				f.Kind = "vuln"
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st, caseRoot, _, ev := sourceMaterialFixture(t)
			clue, err := st.AddFact(tc.clue(ev.ID))
			if err != nil {
				t.Fatal(err)
			}
			ex := &hookExec{run: func(_ context.Context, req executor.Request, _ func(executor.Event)) (executor.Result, error) {
				body := "# 报告\n\n## 范围与材料\n\n## 已观察结果\n\n## 局限与未覆盖\n\n## 发现清单\n\n本次没有可收录的发现。\n"
				if err := os.WriteFile(filepath.Join(req.WorkDir, IndexFile), []byte(body), 0o644); err != nil {
					return executor.Result{}, err
				}
				if err := os.WriteFile(filepath.Join(req.WorkDir, Findings), []byte("[]"), 0o644); err != nil {
					return executor.Result{}, err
				}
				return executor.Result{ExitCode: 0, StopReason: "completed"}, nil
			}}
			scope := "范围：in_1/main.go"
			g := &Generator{Store: st, Exec: ex, CaseRoot: caseRoot, Scope: scope}
			meta, err := g.Generate(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if meta.Status != StatusReady {
				t.Fatalf("generated report status = %s, checks = %+v", meta.Status, meta.Checks)
			}
			dir := g.Dir(meta.ID)
			assess := func(t *testing.T) HistoryReport {
				t.Helper()
				db := st.Snapshot()
				h, err := AssessHistory(HistoryOptions{CaseRoot: caseRoot, Dir: dir, Store: st, DB: &db, Scope: scope})
				if err != nil {
					t.Fatal(err)
				}
				return h
			}

			row, ok := allSnapshotRows(readSnapshotFile(t, dir))[clue.ID]
			if !ok || row.Role != "clue" || row.ClaimVersion != clue.ClaimVersion {
				t.Fatalf("clue was not frozen as a clue in the snapshot: %+v (exists=%v)", row, ok)
			}
			before := assess(t)
			if before.Status != StatusReady || !before.Current.Deliverable || !before.Current.Latest || !before.Current.Consistent {
				t.Fatalf("baseline report should be current: status=%s current=%+v", before.Status, before.Current)
			}

			if _, err := st.CreateIntent(model.Intent{Title: "后续整理无关笔记"}); err != nil {
				t.Fatal(err)
			}
			withIntent := assess(t)
			if withIntent.Status != StatusReady || !withIntent.Current.Deliverable || !withIntent.Current.Latest {
				t.Fatalf("unrelated intent must not block current delivery: status=%s current=%+v", withIntent.Status, withIntent.Current)
			}
			if len(withIntent.Changes.NewIntents) != 1 || len(withIntent.Changes.NewFindings) != 0 {
				t.Fatalf("unrelated intent leaked into findings or was not listed: intents=%+v findings=%+v",
					withIntent.Changes.NewIntents, withIntent.Changes.NewFindings)
			}

			updated, err := st.UpdateFact(clue.ID, func(f *model.Fact) { tc.promote(f, ev.ID) })
			if err != nil {
				t.Fatal(err)
			}
			if updated.ClaimVersion <= clue.ClaimVersion {
				t.Fatalf("clue correction did not advance the claim version: before=%d after=%d", clue.ClaimVersion, updated.ClaimVersion)
			}

			h := assess(t)
			if h.Status != StatusStale || h.Current.Deliverable || h.Current.Latest || h.Current.Consistent {
				t.Fatalf("old report must stop being current after its clue becomes a finding: status=%s current=%+v", h.Status, h.Current)
			}
			if h.Current.Reason != "new_findings" || len(h.Current.Reasons) != 1 || h.Current.Reasons[0] != "new_findings" {
				t.Fatalf("blocking reason = %q / %+v, want new_findings", h.Current.Reason, h.Current.Reasons)
			}
			if len(h.Changes.NewFindings) != 1 {
				t.Fatalf("new findings = %+v, want the corrected clue", h.Changes.NewFindings)
			}
			nf := h.Changes.NewFindings[0]
			if nf.Fact != clue.ID || nf.ClaimVersion != updated.ClaimVersion || nf.Status != "not_included" || !nf.AffectsCurrent {
				t.Fatalf("new finding = %+v, want fact=%s version=%d not_included affects_current", nf, clue.ID, updated.ClaimVersion)
			}
			if !strings.Contains(nf.Detail, "线索") || !strings.Contains(nf.Detail, "未收录为发现") {
				t.Fatalf("new finding detail does not explain the missed clue transition: %q", nf.Detail)
			}
			if len(h.Changes.CitedFacts) != 0 {
				t.Fatalf("a clue transition must not be misreported as a cited-fact change: %+v", h.Changes.CitedFacts)
			}
			if !containsString(h.Current.Affected, clue.ID) {
				t.Fatalf("affected = %v, want %s", h.Current.Affected, clue.ID)
			}
			if len(h.Changes.NewIntents) != 1 {
				t.Fatalf("unrelated intent should remain only an informational change: %+v", h.Changes.NewIntents)
			}
		})
	}
}
