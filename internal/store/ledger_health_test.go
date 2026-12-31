package store

import (
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
)

func TestLedgerHealthCountsHostDescriptionNotAddressAgainstTitleLimit(t *testing.T) {
	s := batch7NewStore(t)
	address := strings.Repeat("a", 40) + ".example.com:8080"
	s.mu.Lock()
	s.db.Facts = []model.Fact{
		{ID: "f-short", Kind: "host", Title: address},
		{ID: "f-long", Kind: "host", Title: address + " " + strings.Repeat("字", model.FactTitleRunes+1)},
	}
	s.mu.Unlock()
	if got := s.LedgerHealth().LongTitles; got != 1 {
		t.Fatalf("LongTitles = %d, want only the long description counted", got)
	}
}
