package store

import (
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
)

func TestEvidenceVerifiableNeedsASHA256Digest(t *testing.T) {
	hex64 := strings.Repeat("a1", 32)
	cases := []struct {
		name   string
		digest string
		want   bool
	}{
		{"lower-case hex", hex64, true},
		{"surrounding whitespace", "  " + hex64 + "\n", true},
		{"upper-case hex", strings.ToUpper(hex64), true},

		{"empty (legacy row)", "", false},
		{"whitespace only", "   \t", false},
		{"not a digest at all", "preserved-elsewhere", false},
		{"one byte short", hex64[:63], false},
		{"one byte long", hex64 + "0", false},
		{"non-hex character", "g" + hex64[1:], false},
		{"internal space", hex64[:32] + " " + hex64[32:], false},
	}
	for _, c := range cases {
		if got := EvidenceVerifiable(model.Evidence{ID: "e_1", Digest: c.digest}); got != c.want {
			t.Errorf("%s: EvidenceVerifiable(%q) = %v, want %v", c.name, c.digest, got, c.want)
		}
	}
}
