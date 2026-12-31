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

func TestPlanHostTitleRepairsSeparatesUnambiguousRepairsFromReview(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	add := func(f model.Fact) model.Fact {
		t.Helper()
		f.Kind = "host"
		added, err := st.AddFact(f)
		if err != nil {
			t.Fatal(err)
		}
		return added
	}
	valid := add(model.Fact{Title: "10.0.0.5 (Ubuntu)"})
	unambiguous := add(model.Fact{Title: "10.0.0.5(Ubuntu)"})
	withPort := add(model.Fact{Title: "10.0.0.6:443(TLS)"})
	byRef := add(model.Fact{Title: "旧标题", EntityRef: "host:10.0.0.7"})
	multiple := add(model.Fact{Title: "10.0.0.8,10.0.0.9"})
	domainMultiple := add(model.Fact{Title: "a.example.com,b.example.com"})
	versionDesc := add(model.Fact{Title: "10.0.0.14(Ubuntu 22.04)"})
	conflict := add(model.Fact{Title: "10.0.0.10(Ubuntu)", EntityRef: "host:10.0.0.11"})
	missing := add(model.Fact{Title: "旧目标依据"})
	urlTitle := add(model.Fact{Title: "https://example.com:443 描述"})
	wildcard := add(model.Fact{Title: "*.example.com", EntityRef: "host:example.com"})
	badScope := add(model.Fact{Title: "10.0.0.12(Ubuntu)", AppliesTo: &model.FactScope{Kind: model.ScopeEndpoint, Value: "/x"}})
	withdrawn := add(model.Fact{Title: "10.0.0.13(Ubuntu)"})
	if _, err := st.WithdrawFact(withdrawn.ID, "operator", "", "fixture"); err != nil {
		t.Fatal(err)
	}

	plan := PlanHostTitleRepairs(st.Snapshot())
	items := map[string]HostTitleRepairItem{}
	for _, item := range plan.Items {
		items[item.FactID] = item
	}
	check := func(fact model.Fact, action, proposed string) {
		t.Helper()
		item, ok := items[fact.ID]
		if !ok {
			t.Fatalf("plan has no item for %s (%s)", fact.ID, fact.Title)
		}
		if item.Action != action || item.ProposedTitle != proposed {
			t.Fatalf("item %q = action %q proposed %q reason %q; want %q / %q", fact.Title, item.Action, item.ProposedTitle, item.Reason, action, proposed)
		}
	}
	check(valid, HostTitleRepairActionKeep, "")
	check(unambiguous, HostTitleRepairActionRepair, "10.0.0.5 (Ubuntu)")
	check(withPort, HostTitleRepairActionRepair, "10.0.0.6:443 (TLS)")
	check(byRef, HostTitleRepairActionRepair, "10.0.0.7")
	check(multiple, HostTitleRepairActionReview, "")
	check(domainMultiple, HostTitleRepairActionReview, "")
	check(versionDesc, HostTitleRepairActionRepair, "10.0.0.14 (Ubuntu 22.04)")
	check(conflict, HostTitleRepairActionReview, "")
	check(missing, HostTitleRepairActionReview, "")
	check(urlTitle, HostTitleRepairActionReview, "")
	check(wildcard, HostTitleRepairActionReview, "")
	check(badScope, HostTitleRepairActionReview, "")
	check(withdrawn, HostTitleRepairActionWithdrawn, "")
	if plan.Counts.Total != 13 || plan.Counts.Keep != 1 || plan.Counts.Repair != 4 || plan.Counts.Review != 7 || plan.Counts.Withdrawn != 1 {
		t.Fatalf("plan counts = %+v", plan.Counts)
	}
	for _, id := range []string{multiple.ID, domainMultiple.ID, conflict.ID, missing.ID, urlTitle.ID, wildcard.ID, badScope.ID} {
		if len(items[id].Candidates) == 0 && len(items[id].Reason) == 0 {
			t.Fatalf("review item %s has neither candidates nor a reason", id)
		}
	}
	if !strings.Contains(items[multiple.ID].Reason, "多个 host 候选") || !strings.Contains(items[conflict.ID].Reason, "不一致") {
		t.Fatalf("review reasons are missing: %+v / %+v", items[multiple.ID].Reason, items[conflict.ID].Reason)
	}
}

func TestApplyHostTitleRepairsKeepsClaimVersionPreservesOriginalAndAudits(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger.sqlite")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	auto, err := st.AddFact(model.Fact{Kind: "host", Title: "10.0.0.5(Ubuntu)"})
	if err != nil {
		t.Fatal(err)
	}
	review, err := st.AddFact(model.Fact{Kind: "host", Title: "10.0.0.8,10.0.0.9"})
	if err != nil {
		t.Fatal(err)
	}
	plan := PlanHostTitleRepairs(st.Snapshot())
	at := time.Date(2026, 12, 31, 23, 0, 0, 0, time.UTC)
	applied, skipped, audit, err := ApplyHostTitleRepairs(st, plan, nil, HostTitleRepairAuditOptions{
		Backup: "ledger-before.sqlite", At: at, AuditID: "host_fixture",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(applied) != 1 || applied[0].FactID != auto.ID ||
		applied[0].OriginalTitle != "10.0.0.5(Ubuntu)" || applied[0].RepairedTitle != "10.0.0.5 (Ubuntu)" {
		t.Fatalf("applied = %+v", applied)
	}
	if len(skipped) != 1 || skipped[0].FactID != review.ID {
		t.Fatalf("skipped = %+v, want review item %s", skipped, review.ID)
	}
	got, _ := st.FactByID(auto.ID)
	if got.Title != "10.0.0.5 (Ubuntu)" || got.ClaimVersion != auto.ClaimVersion || got.ClaimHash != auto.ClaimHash {
		t.Fatalf("format repair changed the assertion: %+v (before v%d hash %s)", got, auto.ClaimVersion, auto.ClaimHash)
	}
	if gotEvidence, _ := st.FactByID(review.ID); gotEvidence.Title != review.Title {
		t.Fatalf("review item was changed without a decision: %+v", gotEvidence)
	}
	history := st.History("fact", auto.ID)
	if len(history) < 2 {
		t.Fatalf("title repair lost its history: %+v", history)
	}
	var first model.Fact
	if err := json.Unmarshal(history[0].Value, &first); err != nil || first.Title != "10.0.0.5(Ubuntu)" {
		t.Fatalf("history did not preserve the original title: %+v err=%v", first, err)
	}
	if audit.ID != "host_fixture" || len(audit.Applied) != 1 {
		t.Fatalf("returned host audit = %+v", audit)
	}
	audits := st.MigrationAudits()
	if len(audits) != 1 || audits[0].ID != "host_fixture" || audits[0].Kind != HostTitleRepairAuditKind {
		t.Fatalf("stored audit = %+v", audits)
	}
	var stored HostTitleRepairAudit
	if err := json.Unmarshal(audits[0].Payload, &stored); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(stored, audit) {
		t.Fatalf("stored host audit differs from returned audit:\n got %+v\n want %+v", stored, audit)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if got, _ := reopened.FactByID(auto.ID); got.Title != "10.0.0.5 (Ubuntu)" || got.ClaimVersion != auto.ClaimVersion {
		t.Fatalf("repaired title was not durable or claim version moved: %+v", got)
	}
	if audits := reopened.MigrationAudits(); len(audits) != 1 || audits[0].Kind != HostTitleRepairAuditKind {
		t.Fatalf("host audit was not committed with the title: %+v", audits)
	}
}

func TestPlanHostTitleRepairsDoesNotTurnPathCIDRQueryOrAnotherIPv6IntoAHost(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	add := func(f model.Fact) model.Fact {
		t.Helper()
		f.Kind = "host"
		added, err := st.AddFact(f)
		if err != nil {
			t.Fatal(err)
		}
		return added
	}
	pathTitle := add(model.Fact{Title: "10.0.0.5/admin 管理后台"})
	cidrTitle := add(model.Fact{Title: "10.0.0.0/24"})
	queryTitle := add(model.Fact{Title: "10.0.0.5?tab=1"})
	otherIPv6 := add(model.Fact{Title: "旧 ::1", EntityRef: "host:10.0.0.7"})
	keyValue := add(model.Fact{Title: "server=10.0.0.5"})
	control := add(model.Fact{Title: "10.0.0.5(Ubuntu)"})

	plan := PlanHostTitleRepairs(st.Snapshot())
	items := map[string]HostTitleRepairItem{}
	for _, item := range plan.Items {
		items[item.FactID] = item
	}
	for _, fact := range []model.Fact{pathTitle, cidrTitle, queryTitle, otherIPv6, keyValue} {
		item := items[fact.ID]
		if item.Action != HostTitleRepairActionReview || item.ProposedTitle != "" {
			t.Fatalf("%q = action %q proposed %q, want review without a proposed host: %+v", fact.Title, item.Action, item.ProposedTitle, item)
		}
	}
	if got := items[otherIPv6.ID]; len(got.Candidates) == 0 || !strings.Contains(strings.Join(got.Candidates, ","), "::1") {
		t.Fatalf("bare IPv6 candidate was not identified: %+v", got)
	}
	if item := items[control.ID]; item.Action != HostTitleRepairActionRepair || item.ProposedTitle != "10.0.0.5 (Ubuntu)" {
		t.Fatalf("unambiguous control = %+v", item)
	}
	if plan.Counts.Review != 5 || plan.Counts.Repair != 1 {
		t.Fatalf("plan counts = %+v", plan.Counts)
	}
}

func TestApplyHostTitleRepairsRejectsStalePlanAfterTitleOnlyEdit(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	fact, err := st.AddFact(model.Fact{Kind: "host", Title: "10.0.0.5(Ubuntu)"})
	if err != nil {
		t.Fatal(err)
	}
	plan := PlanHostTitleRepairs(st.Snapshot())
	edited, err := st.UpdateFact(fact.ID, func(f *model.Fact) { f.Title = "10.0.0.5 (人工改过)" })
	if err != nil {
		t.Fatal(err)
	}
	if edited.ClaimVersion != fact.ClaimVersion {
		t.Fatalf("fixture title edit moved claim version v%d to v%d", fact.ClaimVersion, edited.ClaimVersion)
	}
	applied, _, _, err := ApplyHostTitleRepairs(st, plan, nil, HostTitleRepairAuditOptions{AuditID: "stale_host_fixture"})
	if err == nil || !strings.Contains(err.Error(), "标题已从") || !strings.Contains(err.Error(), "请重新规划") {
		t.Fatalf("stale plan apply = %v, want title mismatch and replan request", err)
	}
	if len(applied) != 0 {
		t.Fatalf("stale plan reported applied facts: %+v", applied)
	}
	got, _ := st.FactByID(fact.ID)
	if got.Title != "10.0.0.5 (人工改过)" {
		t.Fatalf("stale plan overwrote a newer title: %+v", got)
	}
	if audits := st.MigrationAudits(); len(audits) != 0 {
		t.Fatalf("rejected stale plan wrote an audit: %+v", audits)
	}
}

func TestHostTitleRepairDecisionAppliesReviewAndRejectsInvalidTitle(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	review, err := st.AddFact(model.Fact{Kind: "host", Title: "10.0.0.8,10.0.0.9"})
	if err != nil {
		t.Fatal(err)
	}
	plan := PlanHostTitleRepairs(st.Snapshot())
	if item := plan.Items[0]; item.Action != HostTitleRepairActionReview {
		t.Fatalf("fixture item = %+v", item)
	}
	if _, _, _, err := ApplyHostTitleRepairs(st, plan, map[string]string{review.ID: "http://example.com"}, HostTitleRepairAuditOptions{}); err == nil {
		t.Fatal("invalid decided title was accepted")
	}
	if got, _ := st.FactByID(review.ID); got.Title != review.Title || len(st.MigrationAudits()) != 0 {
		t.Fatalf("rejected decision changed the fact or wrote an audit: %+v %+v", got, st.MigrationAudits())
	}
	applied, skipped, audit, err := ApplyHostTitleRepairs(st, plan, map[string]string{review.ID: "10.0.0.9 (人工确认)"}, HostTitleRepairAuditOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(applied) != 1 || len(skipped) != 0 || audit.ID == "" {
		t.Fatalf("decided review application = applied %+v skipped %+v audit %+v", applied, skipped, audit)
	}
	if got, _ := st.FactByID(review.ID); got.Title != "10.0.0.9 (人工确认)" {
		t.Fatalf("decided title not applied: %+v", got)
	}
}
