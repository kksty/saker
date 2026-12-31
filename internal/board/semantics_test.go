package board

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func TestBoardOriginUnknownIsNotHeuristic(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	declared, err := st.AddFact(model.Fact{
		Kind: "vuln", Title: "声明来源", Origin: model.OriginDeclared, CreatedAt: base,
	})
	if err != nil {
		t.Fatal(err)
	}
	heuristic, err := st.AddFact(model.Fact{
		Kind: "vuln", Title: "历史启发式", Origin: model.OriginHeuristic, CreatedAt: base.Add(time.Minute),
	})
	if err != nil {
		t.Fatal(err)
	}
	unknown, err := st.AddFact(model.Fact{
		Kind: "vuln", Title: "来源未记录", CreatedAt: base.Add(2 * time.Minute),
	})
	if err != nil {
		t.Fatal(err)
	}
	if unknown.Origin != "" {
		t.Fatalf("stored origin = %q, want unrecorded empty", unknown.Origin)
	}

	v := Build(st, 20)
	if v.Facts.ByOrigin[model.OriginUnknown] != 1 || v.Facts.ByOrigin[model.OriginHeuristic] != 1 ||
		v.Facts.ByOrigin[model.OriginDeclared] != 1 {
		t.Fatalf("by_origin = %v, want unknown/heuristic/declared each 1", v.Facts.ByOrigin)
	}
	if v.Facts.ByKind["vuln"] != v.Facts.Total || v.Facts.Total != 3 {
		t.Fatalf("by_kind = %v total = %d, want every active record counted once", v.Facts.ByKind, v.Facts.Total)
	}
	items := recentAll(v)
	if len(items) != 3 {
		t.Fatalf("recent findings = %+v, want 3", items)
	}
	want := []struct{ id, origin string }{
		{declared.ID, model.OriginDeclared},
		{heuristic.ID, model.OriginHeuristic},
		{unknown.ID, model.OriginUnknown},
	}
	for i, w := range want {
		if items[i].ID != w.id || items[i].Origin != w.origin {
			t.Fatalf("row %d = %s origin=%q, want %s origin=%q (declared > heuristic > unknown)",
				i, items[i].ID, items[i].Origin, w.id, w.origin)
		}
	}
}

func TestBoardAggregatesOnlyObservedActiveRows(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	obsService, err := st.AddFact(model.Fact{
		Kind: "service", Title: "10.0.0.5:8080", ClaimForm: model.ClaimFormObservation,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddFact(model.Fact{
		Kind: "service", Title: "10.0.0.5:9090", ClaimForm: model.ClaimFormHypothesis,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddFact(model.Fact{Kind: "service", Title: "10.0.0.5:9091"}); err != nil {
		t.Fatal(err)
	}
	gone, err := st.AddFact(model.Fact{
		Kind: "service", Title: "10.0.0.5:9092", ClaimForm: model.ClaimFormObservation,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.WithdrawFact(gone.ID, "operator", "", "fixture 撤回"); err != nil {
		t.Fatal(err)
	}
	obsHost, err := st.AddFact(model.Fact{
		Kind: "host", Title: "10.0.0.7", ClaimForm: model.ClaimFormObservation,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddFact(model.Fact{
		Kind: "host", Title: "10.0.0.8", ClaimForm: model.ClaimFormHypothesis,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddFact(model.Fact{Kind: "host", Title: "10.0.0.9"}); err != nil {
		t.Fatal(err)
	}

	v := Build(st, 20)
	if v.Facts.Total != 6 || v.Facts.Withdrawn != 1 {
		t.Fatalf("facts = %+v, want 6 active records and 1 withdrawn", v.Facts)
	}
	if v.Facts.ByKind["service"] != 3 || v.Facts.ByKind["host"] != 3 {
		t.Fatalf("by_kind = %v, want active service=3 host=3 (withdrawn excluded)", v.Facts.ByKind)
	}
	if len(v.Ports) != 1 || v.Ports[0].Port != "8080" || len(v.Ports[0].Hosts) != 1 ||
		v.Ports[0].Hosts[0] != "10.0.0.5" || len(v.Ports[0].Members) != 1 {
		t.Fatalf("ports = %+v, want only the observed 10.0.0.5:8080", v.Ports)
	}
	byHost := map[string]CoverageItem{}
	for _, c := range v.Coverage {
		byHost[c.Host] = c
	}
	if len(byHost) != 2 {
		t.Fatalf("coverage = %+v, want only observed hosts 10.0.0.5 and 10.0.0.7", v.Coverage)
	}
	if got := byHost["10.0.0.5"]; got.Services != 1 || got.Host != "10.0.0.5" {
		t.Fatalf("10.0.0.5 coverage = %+v, want one observed service", got)
	}
	if got := byHost["10.0.0.7"]; got.Services != 0 {
		t.Fatalf("10.0.0.7 coverage = %+v, want the observed host with no service", got)
	}
	if _, ok := byHost["10.0.0.8"]; ok {
		t.Fatalf("hypothesis host entered known-host coverage: %+v", v.Coverage)
	}
	if _, ok := byHost["10.0.0.9"]; ok {
		t.Fatalf("undeclared host entered known-host coverage: %+v", v.Coverage)
	}
	if obsService.Title != "10.0.0.5:8080" || obsHost.Title != "10.0.0.7" {
		t.Fatalf("fixture = %q / %q", obsService.Title, obsHost.Title)
	}
}

func TestBoardAggregatesOnlyRawServiceHostValues(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	add := func(f model.Fact) {
		t.Helper()
		f.ClaimForm = model.ClaimFormObservation
		if _, err := st.AddFact(f); err != nil {
			t.Fatal(err)
		}
	}
	add(model.Fact{Kind: "service", Title: "10.0.0.5:443 TLS 指纹"})
	add(model.Fact{Kind: "host", Title: "10.0.0.10 开放 22"})
	add(model.Fact{
		Kind: "service", Title: "10.0.0.6:443 根路径统一拒绝", EntityRef: "host:10.0.0.6",
		AppliesTo: &model.FactScope{Kind: model.ScopeEndpoint, Value: "/"},
	})
	add(model.Fact{
		Kind: "service", Title: "10.0.0.7:443 /.git/HEAD Balk 拦截",
		AppliesTo: &model.FactScope{Kind: model.ScopePrefix, Value: "/.git"},
	})
	add(model.Fact{Kind: "service", Title: "10.0.0.8:notaport 描述"})
	add(model.Fact{Kind: "service", Title: "10.0.0.8:70000 越界"})
	add(model.Fact{Kind: "service", Title: "http://10.0.0.11:8080/login"})

	v := Build(st, 20)
	if len(v.Ports) != 1 || v.Ports[0].Port != "443" || len(v.Ports[0].Hosts) != 1 ||
		v.Ports[0].Hosts[0] != "10.0.0.5" || len(v.Ports[0].Members) != 1 ||
		v.Ports[0].Members[0] != "10.0.0.5:443 TLS 指纹" {
		t.Fatalf("ports = %+v, want only 10.0.0.5:443 TLS 指纹 grouped under 443", v.Ports)
	}
	byHost := map[string]CoverageItem{}
	for _, c := range v.Coverage {
		byHost[c.Host] = c
	}
	if len(byHost) != 2 {
		t.Fatalf("known hosts = %+v, want 10.0.0.5 and 10.0.0.10 only", v.Coverage)
	}
	if got := byHost["10.0.0.5"]; got.Services != 1 {
		t.Fatalf("10.0.0.5 coverage = %+v, want one observed service", got)
	}
	if got := byHost["10.0.0.10"]; got.Services != 0 {
		t.Fatalf("10.0.0.10 coverage = %+v, want host value 10.0.0.10 with no service", got)
	}
	for _, bad := range []string{"10.0.0.6", "10.0.0.7", "10.0.0.8", "10.0.0.11",
		"10.0.0.6:443 根路径统一拒绝", "10.0.0.10 开放 22", "http://10.0.0.11:8080/login"} {
		if _, ok := byHost[bad]; ok {
			t.Fatalf("non-raw or legacy value %q entered known-host coverage: %+v", bad, v.Coverage)
		}
	}
}

func TestKnownHostTimesSeparateObservationFromEntry(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	enteredA := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	observedA := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	intentA, err := st.CreateIntent(model.Intent{Title: "先看 A"})
	if err != nil {
		t.Fatal(err)
	}
	intentB, err := st.CreateIntent(model.Intent{Title: "后看 B"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddFact(model.Fact{
		Kind: "service", Title: "10.0.0.5:8080", ClaimForm: model.ClaimFormObservation,
		IntentID: intentA.ID, CreatedAt: enteredA, ObservedAt: &observedA,
	}); err != nil {
		t.Fatal(err)
	}
	enteredB := enteredA.Add(time.Hour)
	if _, err := st.AddFact(model.Fact{
		Kind: "host", Title: "10.0.0.5", ClaimForm: model.ClaimFormObservation,
		IntentID: intentB.ID, CreatedAt: enteredB,
	}); err != nil {
		t.Fatal(err)
	}

	v := Build(st, 20)
	if len(v.Coverage) != 1 {
		t.Fatalf("coverage = %+v, want one host", v.Coverage)
	}
	got := v.Coverage[0]
	if got.LastObservedAt == nil || !got.LastObservedAt.Equal(observedA) {
		t.Fatalf("last_observed_at = %v, want the declared observation time %v (never the entry time)", got.LastObservedAt, observedA)
	}
	if got.LastEnteredAt == nil || !got.LastEnteredAt.Equal(enteredB) {
		t.Fatalf("last_entered_at = %v, want the newest entry time %v", got.LastEnteredAt, enteredB)
	}
	if got.ObservationUnknown != 1 {
		t.Fatalf("observation_unknown = %d, want 1 (the host row has no observation time)", got.ObservationUnknown)
	}
	if got.LastIntent != intentB.ID {
		t.Fatalf("last_intent = %q, want the intent of the most recently recorded fact %q", got.LastIntent, intentB.ID)
	}
	if got.Services != 1 {
		t.Fatalf("services = %d, want 1", got.Services)
	}
}

func TestGeneralizationCountsInAggregatesOnlyWhenEnumerated(t *testing.T) {
	build := func(t *testing.T, withSecondCondition bool) View {
		t.Helper()
		st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
		if err != nil {
			t.Fatal(err)
		}
		e1, err := st.AddEvidence(model.Evidence{
			URI: "in_1/e1", Name: "e1", Conditions: &model.EvidenceConditions{Auth: model.AuthAnonymous},
		})
		if err != nil {
			t.Fatal(err)
		}
		scope := &model.FactScope{Kind: model.ScopeService, Value: "443"}
		if _, err := st.AddFact(model.Fact{
			Kind: "service", Title: "10.0.0.9:443", EntityRef: "host:10.0.0.9", AppliesTo: scope,
			ClaimForm: model.ClaimFormGeneralization, Tags: []string{model.ResultDenied},
			EvidenceIDs: []string{e1.ID},
		}); err != nil {
			t.Fatal(err)
		}
		if withSecondCondition {
			e2, err := st.AddEvidence(model.Evidence{
				URI: "in_1/e2", Name: "e2", Conditions: &model.EvidenceConditions{Auth: model.AuthToken},
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := st.AddFact(model.Fact{
				Kind: "note", Title: "443 token 对照", EntityRef: "host:10.0.0.9", AppliesTo: scope,
				ClaimForm: model.ClaimFormObservation, Tags: []string{model.ResultDenied},
				EvidenceIDs: []string{e2.ID},
			}); err != nil {
				t.Fatal(err)
			}
		}
		return Build(st, 20)
	}

	one := build(t, false)
	if len(one.Ports) != 0 || len(one.Coverage) != 0 {
		t.Fatalf("one-condition generalization counted as an observation: ports=%+v coverage=%+v", one.Ports, one.Coverage)
	}
	if one.Facts.Total != 1 {
		t.Fatalf("facts.total = %d, want the active record still counted", one.Facts.Total)
	}

	two := build(t, true)
	if len(two.Ports) != 1 || two.Ports[0].Port != "443" || len(two.Ports[0].Hosts) != 1 ||
		two.Ports[0].Hosts[0] != "10.0.0.9" {
		t.Fatalf("enumerated generalization ports = %+v, want 10.0.0.9:443", two.Ports)
	}
	if len(two.Coverage) != 1 || two.Coverage[0].Host != "10.0.0.9" || two.Coverage[0].Services != 1 {
		t.Fatalf("enumerated generalization coverage = %+v, want 10.0.0.9 with one observed service", two.Coverage)
	}
}

func TestGeneralizationDoesNotRideAnExplicitObservationInTheSameCell(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	ev, err := st.AddEvidence(model.Evidence{
		URI: "in_1/e1", Name: "e1", Conditions: &model.EvidenceConditions{Auth: model.AuthAnonymous},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddFact(model.Fact{
		Kind: "service", Title: "10.0.0.6:8080", EntityRef: "host:10.0.0.6",
		ClaimForm: model.ClaimFormObservation, Tags: []string{model.ResultDenied}, EvidenceIDs: []string{ev.ID},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddFact(model.Fact{
		Kind: "service", Title: "10.0.0.6:9090", EntityRef: "host:10.0.0.6",
		ClaimForm: model.ClaimFormGeneralization, Tags: []string{model.ResultDenied}, EvidenceIDs: []string{ev.ID},
	}); err != nil {
		t.Fatal(err)
	}

	v := Build(st, 20)
	if len(v.Ports) != 1 || v.Ports[0].Port != "8080" {
		t.Fatalf("ports = %+v, want only the explicit observation on 8080", v.Ports)
	}
	if len(v.Coverage) != 1 || v.Coverage[0].Services != 1 {
		t.Fatalf("coverage = %+v, want 10.0.0.6 with one observed service", v.Coverage)
	}
}
