package store

import (
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
)

func TestNormalizeCoverageManifestAcceptsServiceMember(t *testing.T) {
	got, err := NormalizeCoverageManifest(&model.CoverageManifest{
		Mode: "all", Source: "operator",
		Members: []model.CoverageMember{{Key: " 10.0.0.5|service|443 "}},
	})
	if err != nil {
		t.Fatalf("service member rejected: %v", err)
	}
	if len(got.Members) != 1 || got.Members[0].Key != "10.0.0.5|service|443" {
		t.Fatalf("service member = %+v", got.Members)
	}
	for _, key := range []string{"10.0.0.5|service|", "10.0.0.5|service|443\nnext"} {
		_, err := NormalizeCoverageManifest(&model.CoverageManifest{
			Mode: "all", Source: "operator", Members: []model.CoverageMember{{Key: key}},
		})
		if err == nil {
			t.Fatalf("invalid service member %q accepted", key)
		}
		if !strings.Contains(err.Error(), "service") {
			t.Fatalf("service member error %q does not name the scope", err)
		}
	}
}
