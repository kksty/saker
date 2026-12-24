package store

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/kksty/saker/internal/evidence"
	"github.com/kksty/saker/internal/model"
)

func TestEvidenceByIDReadsIndexedRowAndReturnsIsolatedConditions(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "ledger.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	e, err := s.AddEvidence(model.Evidence{
		IntentID: "in_1", URI: "in_1/raw/a.txt", Name: "a.txt",
		Conditions: &model.EvidenceConditions{
			Auth: model.AuthAnonymous,
			Request: &model.EvidenceRequest{
				Method: "GET", Path: "/a", Params: []string{"id"},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	got, ok := s.EvidenceByID(e.ID)
	if !ok || got.ID != e.ID || got.Conditions == nil || got.Conditions.Request == nil {
		t.Fatalf("indexed read = %+v, ok=%v", got, ok)
	}
	got.Conditions.Request.Params[0] = "mutated"
	got.Conditions.Auth = "token"
	again, ok := s.EvidenceByID(e.ID)
	if !ok {
		t.Fatal("row disappeared after a caller mutation")
	}
	if again.Conditions.Auth != model.AuthAnonymous || again.Conditions.Request.Params[0] != "id" {
		t.Fatalf("ledger row was mutated through the returned value: %+v", again.Conditions)
	}
	if _, ok := s.EvidenceByID("e_missing"); ok {
		t.Fatal("missing id resolved")
	}
}

func benchEvidenceStore(b *testing.B, n int, uri, digest string, size int64) *Store {
	b.Helper()
	s, err := Open(filepath.Join(b.TempDir(), "ledger.sqlite"))
	if err != nil {
		b.Fatal(err)
	}
	s.mu.Lock()
	s.db.Evidence = make([]model.Evidence, 0, n)
	for i := 0; i < n; i++ {
		s.db.Evidence = append(s.db.Evidence, model.Evidence{
			ID: fmt.Sprintf("e_%06d", i), IntentID: "in_1", URI: uri, Digest: digest,
			Name: "a.txt", Size: size,
		})
	}
	s.initRecords()
	s.mu.Unlock()
	return s
}

func BenchmarkEvidenceByIDFirst(b *testing.B) {
	s := benchEvidenceStore(b, 1000, "in_1/raw/a.txt", "", 1)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, ok := s.EvidenceByID("e_000000"); !ok {
			b.Fatal("first row missing")
		}
	}
}

func BenchmarkEvidenceByIDLast1000(b *testing.B) {
	s := benchEvidenceStore(b, 1000, "in_1/raw/a.txt", "", 1)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, ok := s.EvidenceByID("e_000999"); !ok {
			b.Fatal("last row missing")
		}
	}
}

func BenchmarkEvidenceByIDLast100000(b *testing.B) {
	s := benchEvidenceStore(b, 100000, "in_1/raw/a.txt", "", 1)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, ok := s.EvidenceByID("e_099999"); !ok {
			b.Fatal("last row missing")
		}
	}
}

func benchEvidenceWithOriginal(b *testing.B, n int) (*Store, string) {
	b.Helper()
	caseRoot := b.TempDir()
	src := filepath.Join(caseRoot, "source.bin")
	if err := os.WriteFile(src, []byte("synthetic original"), 0o600); err != nil {
		b.Fatal(err)
	}
	preserved, err := evidence.Preserve(caseRoot, src)
	if err != nil {
		b.Fatal(err)
	}
	s := benchEvidenceStore(b, n, preserved.URI, preserved.Digest, preserved.Size)
	return s, caseRoot
}

func BenchmarkEvidenceReadVerifyLast1000(b *testing.B) {
	s, caseRoot := benchEvidenceWithOriginal(b, 1000)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		row, ok := s.EvidenceByID("e_000999")
		if !ok {
			b.Fatal("last row missing")
		}
		if err := evidence.Verify(caseRoot, row); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkEvidenceReadVerifyLast100000(b *testing.B) {
	s, caseRoot := benchEvidenceWithOriginal(b, 100000)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		row, ok := s.EvidenceByID("e_099999")
		if !ok {
			b.Fatal("last row missing")
		}
		if err := evidence.Verify(caseRoot, row); err != nil {
			b.Fatal(err)
		}
	}
}
