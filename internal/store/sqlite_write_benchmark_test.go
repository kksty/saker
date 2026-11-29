package store

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
)

func BenchmarkSQLiteFactMetadataUpdate(b *testing.B) {
	path := filepath.Join(b.TempDir(), "ledger.sqlite")
	s, err := OpenSQLitePooled(path)
	if err != nil {
		b.Fatal(err)
	}
	defer s.Close()
	// Measure bytes appended by the transactions before any checkpoint can
	// recycle the WAL. Runtime checkpoint behavior remains unchanged.
	if _, err := s.sqlite.db.Exec("PRAGMA wal_autocheckpoint=0"); err != nil {
		b.Fatal(err)
	}
	var body strings.Builder
	for i := 0; i < 1000; i++ {
		fmt.Fprintf(&body, "observation %04d with several searchable words\n", i)
	}
	f, err := s.AddFact(model.Fact{Title: "indexed observation", Doc: body.String()})
	if err != nil {
		b.Fatal(err)
	}

	before, err := os.Stat(path + "-wal")
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := s.UpdateFact(f.ID, func(f *model.Fact) {
			f.Severity = []string{"low", "medium"}[i%2]
		}); err != nil {
			b.Fatal(err)
		}
	}
	b.StopTimer()
	after, err := os.Stat(path + "-wal")
	if err != nil {
		b.Fatal(err)
	}
	b.ReportMetric(float64(after.Size()-before.Size())/float64(b.N), "wal_B/op")
}
