package ledger

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func findServiceReclassifyItem(t *testing.T, plan ServiceReclassifyPlan, factID string) ServiceReclassifyItem {
	t.Helper()
	for _, item := range plan.Items {
		if item.FactID == factID {
			return item
		}
	}
	t.Fatalf("plan has no item for fact %s", factID)
	return ServiceReclassifyItem{}
}

func TestPlanServiceReclassifyClassifiesShapesReviewsAndReferences(t *testing.T) {
	retractedAt := time.Now()
	db := store.DB{
		Facts: []model.Fact{
			{
				ID: "f_keep_plain", IntentID: "in_1", Kind: "service",
				Title: "10.0.0.5:443 TLS 指纹", Summary: "保留的合法原值",
				AppliesTo: &model.FactScope{Kind: model.ScopeService, Value: "443"},
				Tags:      []string{"tls"}, ClaimVersion: 1, EvidenceIDs: []string{"e_1", "e_2"},
			},
			{
				ID: "f_keep_host", IntentID: "in_1", Kind: "service",
				Title: "10.0.0.6:22 SSH", AppliesTo: &model.FactScope{Kind: model.ScopeHost, Value: "10.0.0.6"},
			},
			{
				ID: "f_keep_result", IntentID: "in_1", Kind: "service",
				Title: "10.0.0.7:80 HTTP", AppliesTo: &model.FactScope{Kind: model.ScopeService, Value: "80"},
				Tags: []string{"result:observed"},
			},
			{
				ID: "f_keep_playbook", IntentID: "in_1", Kind: "service",
				Title: "10.0.0.8:443 HTTPS", AppliesTo: &model.FactScope{Kind: model.ScopeService, Value: "443"},
			},
			{
				ID: "f_auto_endpoint", IntentID: "in_1", Kind: "service",
				Title: "10.0.0.9:8080 管理端", AppliesTo: &model.FactScope{Kind: model.ScopeEndpoint, Value: "/admin"},
			},
			{
				ID: "f_review_bypass", IntentID: "in_1", Kind: "service",
				Title: "WAF 绕过观察", Tags: []string{"BYPASS:waf"},
			},
			{
				ID: "f_review_service_title", IntentID: "in_1", Kind: "service",
				Title: "根路径统一拒绝", AppliesTo: &model.FactScope{Kind: model.ScopeService, Value: "443"},
			},
			{
				ID: "f_review_result", IntentID: "in_1", Kind: "service",
				Title: "写接口需 X-Studio-Client", Tags: []string{"result:accepted"},
			},
			{
				ID: "f_review_playbook", IntentID: "in_1", Kind: "service",
				Title: "端点行为观察", Summary: "来源事实", Tags: []string{"attempt"},
			},
			{
				ID: "f_withdrawn", IntentID: "in_1", Kind: "service",
				Title: "已撤回的端点观察", RetractedAt: &retractedAt,
			},
			{
				ID: "f_other_kind", IntentID: "in_1", Kind: "note",
				Title: "普通 note", AppliesTo: &model.FactScope{Kind: model.ScopeEndpoint, Value: "/x"},
			},
		},
		Playbooks: []model.Playbook{
			{ID: "pb_b", FromFactIDs: []string{"f_review_playbook", "f_keep_playbook", "f_withdrawn"}},
			{ID: "pb_a", FromFactIDs: []string{"f_review_playbook", "f_review_playbook", "f_keep_playbook"}},
		},
		Goals: []model.Goal{
			{ID: "g_b", From: []string{"f_auto_endpoint", "f_review_playbook", "f_review_playbook", "f_keep_plain"}},
			{ID: "g_a", From: []string{"f_review_playbook"}},
			{ID: "g_other", From: []string{"f_other_kind"}},
		},
	}

	plan := PlanServiceReclassify(db)

	if plan.Counts.Total != 10 || plan.Counts.Keep != 4 || plan.Counts.Reclassify != 5 || plan.Counts.Review != 4 || plan.Counts.Withdrawn != 1 || plan.Counts.PlaybooksAffected != 2 {
		t.Fatalf("counts = %+v", plan.Counts)
	}
	if len(plan.Items) != plan.Counts.Total {
		t.Fatalf("items = %d, counts.total = %d", len(plan.Items), plan.Counts.Total)
	}
	for _, item := range plan.Items {
		if item.FactID == "f_other_kind" {
			t.Fatalf("non-service fact leaked into plan: %+v", item)
		}
	}

	plain := findServiceReclassifyItem(t, plan, "f_keep_plain")
	if plain.Action != ServiceReclassifyActionKeep || plain.ProposedKind != "" || plain.Review || plain.Reason != "" {
		t.Fatalf("plain keep item = %+v", plain)
	}
	if plain.Scope == nil || plain.Scope.Kind != model.ScopeService || plain.Scope.Value != "443" {
		t.Fatalf("plain scope = %+v", plain.Scope)
	}
	if !reflect.DeepEqual(plain.Tags, []string{"tls"}) || plain.ClaimVersion != 1 || plain.EvidenceCount != 2 || plain.Result != "" {
		t.Fatalf("plain fact details = %+v", plain)
	}
	if !reflect.DeepEqual(plain.GoalRefs, []string{"g_b"}) || len(plain.PlaybookRefs) != 0 {
		t.Fatalf("plain refs = playbooks %v goals %v", plain.PlaybookRefs, plain.GoalRefs)
	}

	for _, id := range []string{"f_keep_host", "f_keep_result", "f_keep_playbook"} {
		item := findServiceReclassifyItem(t, plan, id)
		if item.Action != ServiceReclassifyActionKeep || item.ProposedKind != "" || item.Review {
			t.Fatalf("keep item %s = %+v, want keep without review", id, item)
		}
	}
	if refs := findServiceReclassifyItem(t, plan, "f_keep_playbook").PlaybookRefs; !reflect.DeepEqual(refs, []string{"pb_a", "pb_b"}) {
		t.Fatalf("keep playbook refs = %v, want sorted deduped [pb_a pb_b]", refs)
	}
	if result := findServiceReclassifyItem(t, plan, "f_keep_result").Result; result != "observed" {
		t.Fatalf("keep result = %q", result)
	}

	auto := findServiceReclassifyItem(t, plan, "f_auto_endpoint")
	if auto.Action != ServiceReclassifyActionReclassify || auto.ProposedKind != ServiceReclassifyProposedNote || auto.Review || auto.Reason == "" {
		t.Fatalf("auto endpoint item = %+v", auto)
	}
	if !strings.Contains(auto.Reason, "applies_to") || !strings.Contains(auto.Reason, "kind=endpoint") {
		t.Fatalf("auto endpoint reason = %q", auto.Reason)
	}
	if !reflect.DeepEqual(auto.GoalRefs, []string{"g_b"}) {
		t.Fatalf("auto endpoint goal refs = %v", auto.GoalRefs)
	}

	for _, id := range []string{"f_review_bypass", "f_review_service_title", "f_review_result"} {
		item := findServiceReclassifyItem(t, plan, id)
		if item.Action != ServiceReclassifyActionReclassify || item.ProposedKind != ServiceReclassifyProposedNote || !item.Review {
			t.Fatalf("review item %s = %+v", id, item)
		}
		if !strings.Contains(item.Reason, "host:port") {
			t.Fatalf("review item %s reason = %q, want host:port violation", id, item.Reason)
		}
	}

	reviewed := findServiceReclassifyItem(t, plan, "f_review_playbook")
	if reviewed.Action != ServiceReclassifyActionReclassify || reviewed.ProposedKind != ServiceReclassifyProposedNote || !reviewed.Review {
		t.Fatalf("playbook review item = %+v", reviewed)
	}
	if !reflect.DeepEqual(reviewed.PlaybookRefs, []string{"pb_a", "pb_b"}) || !reflect.DeepEqual(reviewed.GoalRefs, []string{"g_a", "g_b"}) {
		t.Fatalf("playbook review refs = playbooks %v goals %v", reviewed.PlaybookRefs, reviewed.GoalRefs)
	}
	if !strings.Contains(reviewed.Reason, "host:port") {
		t.Fatalf("playbook review reason = %q", reviewed.Reason)
	}

	withdrawn := findServiceReclassifyItem(t, plan, "f_withdrawn")
	if withdrawn.Action != ServiceReclassifyActionWithdrawn || withdrawn.ProposedKind != "" || withdrawn.Review || withdrawn.Reason != "" {
		t.Fatalf("withdrawn item = %+v", withdrawn)
	}
	if !reflect.DeepEqual(withdrawn.PlaybookRefs, []string{"pb_b"}) || len(withdrawn.GoalRefs) != 0 {
		t.Fatalf("withdrawn refs = playbooks %v goals %v", withdrawn.PlaybookRefs, withdrawn.GoalRefs)
	}
}

func seedServiceReclassifyStore(t *testing.T, facts ...model.Fact) (string, []model.Fact) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ledger.sqlite")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	seeded := make([]model.Fact, 0, len(facts))
	for _, fact := range facts {
		added, err := st.AddFact(fact)
		if err != nil {
			st.Close()
			t.Fatal(err)
		}
		seeded = append(seeded, added)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	return path, seeded
}

func openServiceReclassifyPlan(t *testing.T, path string) ServiceReclassifyPlan {
	t.Helper()
	db, err := store.ReadSnapshot(path)
	if err != nil {
		t.Fatal(err)
	}
	return PlanServiceReclassify(db)
}

func TestApplyServiceReclassifySkipsReviewByDefaultPreservesHistoryAndAppliesDecisions(t *testing.T) {
	path, seeded := seedServiceReclassifyStore(t,
		model.Fact{
			IntentID: "in_1", Kind: "service", Title: "10.0.0.9:8080 管理端", Summary: "端点行为",
			AppliesTo: &model.FactScope{Kind: model.ScopeEndpoint, Value: "/admin"},
			Tags:      []string{"result:unauthorized"}, EvidenceIDs: []string{"e_1"},
		},
		model.Fact{
			IntentID: "in_1", Kind: "service", Title: "根路径统一拒绝", Summary: "拒绝",
			AppliesTo: &model.FactScope{Kind: model.ScopeService, Value: "443"},
			Tags:      []string{"result:200"}, EvidenceIDs: []string{"e_2"},
		},
		model.Fact{
			IntentID: "in_1", Kind: "service", Title: "10.0.0.5:443 TLS",
			AppliesTo: &model.FactScope{Kind: model.ScopeHost, Value: "10.0.0.5"},
		},
		model.Fact{
			IntentID: "in_1", Kind: "service", Title: "10.0.0.6:22 SSH",
			AppliesTo: &model.FactScope{Kind: model.ScopeService, Value: "22"},
		},
	)
	auto, reviewed, keepHost, keepPlain := seeded[0], seeded[1], seeded[2], seeded[3]

	plan := openServiceReclassifyPlan(t, path)
	if plan.Counts.Total != 4 || plan.Counts.Keep != 2 || plan.Counts.Reclassify != 2 || plan.Counts.Review != 1 || plan.Counts.Withdrawn != 0 {
		t.Fatalf("plan counts = %+v", plan.Counts)
	}
	autoItem := findServiceReclassifyItem(t, plan, auto.ID)
	if autoItem.Review {
		t.Fatalf("endpoint-scope item must be auto reclassify without review: %+v", autoItem)
	}
	if reviewedItem := findServiceReclassifyItem(t, plan, reviewed.ID); !reviewedItem.Review {
		t.Fatalf("service-scope invalid title must be flagged for review: %+v", reviewedItem)
	}

	st, err := store.OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	applied, skipped, err := ApplyServiceReclassify(st, plan, false, nil)
	if err != nil {
		st.Close()
		t.Fatal(err)
	}
	if !reflect.DeepEqual(applied, []string{auto.ID}) {
		t.Fatalf("default applied = %v, want [%s]", applied, auto.ID)
	}
	if len(skipped) != 1 || skipped[0].FactID != reviewed.ID {
		t.Fatalf("default skipped = %+v, want review item %s", skipped, reviewed.ID)
	}

	got, ok := st.FactByID(auto.ID)
	if !ok {
		t.Fatal("applied fact disappeared")
	}
	if got.Kind != "note" || got.ClaimVersion != 2 || got.ClaimHash == auto.ClaimHash {
		t.Fatalf("applied fact = kind %q claim v%d hash changed=%v", got.Kind, got.ClaimVersion, got.ClaimHash != auto.ClaimHash)
	}
	if got.Title != auto.Title || got.Summary != auto.Summary || got.IntentID != auto.IntentID ||
		!reflect.DeepEqual(got.AppliesTo, auto.AppliesTo) || !reflect.DeepEqual(got.Tags, auto.Tags) || !reflect.DeepEqual(got.EvidenceIDs, auto.EvidenceIDs) {
		t.Fatalf("apply changed fields beyond kind:\n got  %+v\n want %+v", got, auto)
	}
	old, ok := st.FactAtClaim(auto.ID, 1)
	if !ok || old.Kind != "service" || old.Title != auto.Title {
		t.Fatalf("old claim version = %+v ok=%v, want service v1 preserved", old, ok)
	}
	if history, ok := st.FactHistorySnapshot(auto.ID); !ok || len(history.Changes) < 2 {
		t.Fatalf("fact history = %+v, want baseline + update", history.Changes)
	}
	if unchanged, _ := st.FactByID(reviewed.ID); unchanged.Kind != "service" || unchanged.ClaimVersion != 1 {
		t.Fatalf("review fact changed by default commit: %+v", unchanged)
	}
	if unchanged, _ := st.FactByID(keepPlain.ID); unchanged.Kind != "service" || unchanged.ClaimVersion != 1 {
		t.Fatalf("plain keep fact changed: %+v", unchanged)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	plan2 := openServiceReclassifyPlan(t, path)
	if plan2.Counts.Total != 3 || plan2.Counts.Keep != 2 || plan2.Counts.Reclassify != 1 || plan2.Counts.Review != 1 {
		t.Fatalf("replanned counts = %+v", plan2.Counts)
	}

	st, err = store.OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	applied2, skipped2, err := ApplyServiceReclassify(st, plan2, true, map[string]string{keepHost.ID: "host"})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(applied2, []string{reviewed.ID, keepHost.ID}) {
		t.Fatalf("include-review+decisions applied = %v, want [%s %s]", applied2, reviewed.ID, keepHost.ID)
	}
	if len(skipped2) != 0 {
		t.Fatalf("include-review+decisions skipped = %+v, want none", skipped2)
	}
	reviewedAfter, _ := st.FactByID(reviewed.ID)
	if reviewedAfter.Kind != "note" || reviewedAfter.ClaimVersion != 2 {
		t.Fatalf("reviewed fact after includeReview = %+v", reviewedAfter)
	}
	hostAfter, _ := st.FactByID(keepHost.ID)
	if hostAfter.Kind != "host" || hostAfter.ClaimVersion != 2 || hostAfter.Title != keepHost.Title || !reflect.DeepEqual(hostAfter.AppliesTo, keepHost.AppliesTo) {
		t.Fatalf("host-scope fact after decision = %+v", hostAfter)
	}
	if oldHost, ok := st.FactAtClaim(keepHost.ID, 1); !ok || oldHost.Kind != "service" {
		t.Fatalf("old host-scope version = %+v ok=%v", oldHost, ok)
	}
	if plainAfter, _ := st.FactByID(keepPlain.ID); plainAfter.Kind != "service" || plainAfter.ClaimVersion != 1 {
		t.Fatalf("plain keep fact changed by include-review: %+v", plainAfter)
	}
}

func TestApplyServiceReclassifyDecisionsOverrideReviewAndCanKeep(t *testing.T) {
	path, seeded := seedServiceReclassifyStore(t,
		model.Fact{
			IntentID: "in_1", Kind: "service", Title: "根路径统一拒绝",
			AppliesTo: &model.FactScope{Kind: model.ScopeService, Value: "443"},
			Tags:      []string{"result:200"},
		},
		model.Fact{
			IntentID: "in_1", Kind: "service", Title: "10.0.0.9:8080 管理端",
			AppliesTo: &model.FactScope{Kind: model.ScopeEndpoint, Value: "/admin"},
		},
	)
	reviewed, auto := seeded[0], seeded[1]
	plan := openServiceReclassifyPlan(t, path)

	st, err := store.OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	applied, skipped, err := ApplyServiceReclassify(st, plan, false, map[string]string{
		reviewed.ID: "note",
		auto.ID:     "keep",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(applied, []string{reviewed.ID}) {
		t.Fatalf("applied = %v, want explicit review decision %s", applied, reviewed.ID)
	}
	if len(skipped) != 1 || skipped[0].FactID != auto.ID {
		t.Fatalf("skipped = %+v, want decision keep for %s", skipped, auto.ID)
	}
	if got, _ := st.FactByID(reviewed.ID); got.Kind != "note" || got.ClaimVersion != 2 {
		t.Fatalf("reviewed fact = %+v", got)
	}
	if got, _ := st.FactByID(auto.ID); got.Kind != "service" || got.ClaimVersion != 1 {
		t.Fatalf("kept fact changed: %+v", got)
	}
}

func TestApplyServiceReclassifyPreflightRejectsStalePlanWithoutWriting(t *testing.T) {
	cases := []struct {
		name      string
		mutate    func(*testing.T, *store.Store, string)
		wantError string
	}{
		{
			name: "claim version moved",
			mutate: func(t *testing.T, st *store.Store, id string) {
				t.Helper()
				if _, err := st.UpdateFact(id, func(f *model.Fact) { f.Summary = "已被改动" }); err != nil {
					t.Fatal(err)
				}
			},
			wantError: "claim_version",
		},
		{
			name: "kind no longer service",
			mutate: func(t *testing.T, st *store.Store, id string) {
				t.Helper()
				if _, err := st.UpdateFact(id, func(f *model.Fact) { f.Kind = "note" }); err != nil {
					t.Fatal(err)
				}
			},
			wantError: "不是 service",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path, seeded := seedServiceReclassifyStore(t,
				model.Fact{
					IntentID: "in_1", Kind: "service", Title: "10.0.0.1:80 HTTP",
					AppliesTo: &model.FactScope{Kind: model.ScopeEndpoint, Value: "/a"},
				},
				model.Fact{
					IntentID: "in_1", Kind: "service", Title: "10.0.0.2:80 HTTP",
					AppliesTo: &model.FactScope{Kind: model.ScopeEndpoint, Value: "/b"},
				},
			)
			first, second := seeded[0], seeded[1]
			plan := openServiceReclassifyPlan(t, path)

			st, err := store.OpenSQLite(path)
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()
			tc.mutate(t, st, first.ID)

			applied, skipped, err := ApplyServiceReclassify(st, plan, false, nil)
			if err == nil || !strings.Contains(err.Error(), tc.wantError) || !strings.Contains(err.Error(), "重新规划") {
				t.Fatalf("Apply err = %v, want %q + 重新规划", err, tc.wantError)
			}
			if len(applied) != 0 || len(skipped) != 0 {
				t.Fatalf("failed preflight returned applied=%v skipped=%+v", applied, skipped)
			}
			secondAfter, _ := st.FactByID(second.ID)
			if secondAfter.Kind != "service" || secondAfter.ClaimVersion != 1 {
				t.Fatalf("preflight failure wrote another fact: %+v", secondAfter)
			}
			if firstAfter, _ := st.FactByID(first.ID); firstAfter.ClaimVersion != 2 {
				t.Fatalf("fixture mutation not visible: %+v", firstAfter)
			}
		})
	}
}

func TestApplyServiceReclassifyRejectsHostDecisionWithInvalidTitleWithoutWriting(t *testing.T) {
	path, seeded := seedServiceReclassifyStore(t,
		model.Fact{
			IntentID: "in_1", Kind: "service", Title: "根路径统一拒绝",
		},
		model.Fact{
			IntentID: "in_1", Kind: "service", Title: "10.0.0.1:80 HTTP",
			AppliesTo: &model.FactScope{Kind: model.ScopeEndpoint, Value: "/a"},
		},
	)
	badHost, other := seeded[0], seeded[1]
	plan := openServiceReclassifyPlan(t, path)

	st, err := store.OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	applied, skipped, err := ApplyServiceReclassify(st, plan, false, map[string]string{badHost.ID: "host"})
	if err == nil || !strings.Contains(err.Error(), "host") || !strings.Contains(err.Error(), "合法 host") {
		t.Fatalf("Apply err = %v, want host shape rejection", err)
	}
	if len(applied) != 0 || len(skipped) != 0 {
		t.Fatalf("rejected host decision returned applied=%v skipped=%+v", applied, skipped)
	}
	if got, _ := st.FactByID(badHost.ID); got.Kind != "service" || got.ClaimVersion != 1 {
		t.Fatalf("rejected host target was written: %+v", got)
	}
	if got, _ := st.FactByID(other.ID); got.Kind != "service" || got.ClaimVersion != 1 {
		t.Fatalf("other planned fact was written: %+v", got)
	}
}

func TestApplyServiceReclassifyAuditRollsBackWithFactsAndRepeatsCleanly(t *testing.T) {
	path, seeded := seedServiceReclassifyStore(t,
		model.Fact{
			IntentID: "in_1", Kind: "service", Title: "10.0.0.1:80 HTTP",
			AppliesTo: &model.FactScope{Kind: model.ScopeEndpoint, Value: "/a"},
		},
		model.Fact{
			IntentID: "in_1", Kind: "service", Title: "10.0.0.2:80 HTTP",
			AppliesTo: &model.FactScope{Kind: model.ScopeEndpoint, Value: "/b"},
		},
	)
	plan := openServiceReclassifyPlan(t, path)
	at := time.Date(2026, 12, 31, 22, 0, 0, 0, time.UTC)
	options := ServiceReclassifyAuditOptions{Backup: "ledger-before.sqlite", At: at, AuditID: "migration_fixture"}

	closed, err := store.OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := closed.Close(); err != nil {
		t.Fatal(err)
	}
	applied, skipped, audit, err := ApplyServiceReclassifyAudited(closed, plan, false, nil, options)
	if err == nil {
		t.Fatal("closed store reported success")
	}
	if len(applied) != 0 || len(skipped) != 0 || audit.ID != "" {
		t.Fatalf("failed commit reported applied=%v skipped=%+v audit=%+v", applied, skipped, audit)
	}

	st, err := store.OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, before := range seeded {
		got, ok := st.FactByID(before.ID)
		if !ok || got.Kind != "service" || got.ClaimVersion != before.ClaimVersion {
			t.Fatalf("failed commit changed fact %s: %+v", before.ID, got)
		}
		if history := st.History("fact", before.ID); len(history) != 1 {
			t.Fatalf("failed commit added history to %s: %+v", before.ID, history)
		}
	}
	if audits := st.MigrationAudits(); len(audits) != 0 {
		t.Fatalf("failed commit saved an audit: %+v", audits)
	}

	applied, skipped, audit, err = ApplyServiceReclassifyAudited(st, plan, false, nil, options)
	if err != nil {
		t.Fatalf("audited apply: %v", err)
	}
	if len(applied) != 2 || len(skipped) != 0 {
		t.Fatalf("applied=%v skipped=%+v", applied, skipped)
	}
	if audit.ID != "migration_fixture" || !audit.At.Equal(at) || audit.Backup != options.Backup ||
		!reflect.DeepEqual(audit.Applied, applied) {
		t.Fatalf("returned audit = %+v", audit)
	}
	audits := st.MigrationAudits()
	if len(audits) != 1 || audits[0].ID != audit.ID || audits[0].Kind != ServiceReclassifyAuditKind {
		t.Fatalf("stored audit = %+v", audits)
	}
	var stored ServiceReclassifyAudit
	if err := json.Unmarshal(audits[0].Payload, &stored); err != nil {
		t.Fatalf("decode stored audit: %v", err)
	}
	if !reflect.DeepEqual(stored, audit) {
		t.Fatalf("stored audit differs from returned audit:\n got  %+v\n want %+v", stored, audit)
	}
	for _, id := range applied {
		got, _ := st.FactByID(id)
		if got.Kind != "note" || got.ClaimVersion != 2 {
			t.Fatalf("fact %s after commit = %+v", id, got)
		}
	}
	// Running the migration again after re-planning must be a no-op and must
	// not append another audit record.
	plan2 := PlanServiceReclassify(st.Snapshot())
	applied2, _, audit2, err := ApplyServiceReclassifyAudited(st, plan2, false, nil, options)
	if err != nil {
		t.Fatal(err)
	}
	if len(applied2) != 0 || len(audit2.Applied) != 0 || audit2.ID == "" {
		t.Fatalf("repeated apply was not a no-op: applied=%v audit=%+v", applied2, audit2)
	}
	if len(st.MigrationAudits()) != 1 {
		t.Fatalf("repeated apply appended an audit: %+v", st.MigrationAudits())
	}
}
