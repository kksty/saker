package retrieval

import (
	"reflect"
	"testing"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func TestPremiseImpactIndexSkipsWithoutPremisesAndMemoizesTargets(t *testing.T) {
	plain := store.DB{Facts: []model.Fact{{ID: "f_a"}, {ID: "f_b"}}}
	empty := newPremiseImpactIndex(plain)
	if empty.adj != nil || empty.facts != nil {
		t.Fatalf("index allocated premise structures without any premises")
	}
	first := empty.impactOf("f_a")
	if first.Target != "f_a" || first.Direct == nil || first.Indirect == nil || first.Note == "" {
		t.Fatalf("empty index impact = %+v", first)
	}
	if again := empty.impactOf("f_a"); !reflect.DeepEqual(first, again) {
		t.Fatalf("empty index result is not stable: %+v vs %+v", first, again)
	}
	if len(empty.results) != 1 {
		t.Fatalf("empty index cached %d targets, want 1", len(empty.results))
	}

	db := store.DB{Facts: []model.Fact{
		{ID: "f_a"},
		{ID: "f_d", Premises: []model.Premise{{FactID: "f_a", ClaimVersion: 1}}},
		{ID: "f_f", Premises: []model.Premise{{FactID: "f_d", ClaimVersion: 1}}},
	}}
	idx := newPremiseImpactIndex(db)
	if idx.adj == nil {
		t.Fatal("index did not build adjacency for a database with premises")
	}
	impact := idx.impactOf("f_a")
	if len(impact.Direct) != 1 || impact.Direct[0].FactID != "f_d" || len(impact.Indirect) != 1 || impact.Indirect[0].FactID != "f_f" {
		t.Fatalf("impact = %+v, want direct f_d and indirect f_f", impact)
	}
	if again := idx.impactOf("f_a"); !reflect.DeepEqual(impact, again) {
		t.Fatalf("memoized impact differs: %+v vs %+v", impact, again)
	}
	if len(idx.results) != 1 {
		t.Fatalf("index cached %d targets, want 1 (repeated target must reuse result)", len(idx.results))
	}
	other := idx.impactOf("f_b")
	if other.Target != "f_b" || len(other.Direct) != 0 || len(other.Indirect) != 0 {
		t.Fatalf("unrelated target impact = %+v", other)
	}
	if len(idx.results) != 2 {
		t.Fatalf("index cached %d targets after second target, want 2", len(idx.results))
	}
}

func BenchmarkPremiseImpactIndexCachedRepeated(b *testing.B) {
	db := store.DB{Facts: []model.Fact{
		{ID: "f_a"},
		{ID: "f_b", Premises: []model.Premise{{FactID: "f_a", ClaimVersion: 1}}},
		{ID: "f_c", Premises: []model.Premise{{FactID: "f_b", ClaimVersion: 1}}},
	}}
	idx := newPremiseImpactIndex(db)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = idx.impactOf("f_a")
	}
}

func BenchmarkPremiseImpactNoPremises(b *testing.B) {
	db := store.DB{Facts: []model.Fact{{ID: "f_a"}, {ID: "f_b"}, {ID: "f_c"}}}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = PremiseImpactOf(db, "f_a")
	}
}
