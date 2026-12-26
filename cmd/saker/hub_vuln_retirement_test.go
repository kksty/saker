package main

import (
	"testing"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/vulnlib"
)

func TestRecordVulnMirrorsTitleAfterTitleOnlyCorrection(t *testing.T) {
	h, p, lib := setupLabeledProject(t)
	p.Store.OnFact(func(f model.Fact, uris []string) {
		h.recordVuln(p, f, uris)
	})
	f, err := p.Store.AddFact(model.Fact{
		Kind: "vuln", Title: "旧标题", Severity: model.SeverityHigh,
		SeverityBasis: "scanner: template #42",
	})
	if err != nil {
		t.Fatal(err)
	}
	corrected, err := p.Store.UpdateFact(f.ID, func(row *model.Fact) { row.Title = "新标题" })
	if err != nil {
		t.Fatal(err)
	}
	if corrected.ClaimVersion != f.ClaimVersion {
		t.Fatalf("title-only correction moved the claim: v%d -> v%d", f.ClaimVersion, corrected.ClaimVersion)
	}
	entry, ok := lib.Entry(p.ID, f.ID)
	if !ok {
		t.Fatal("vuln entry missing after title correction")
	}
	if entry.Title != "新标题" || entry.Withdrawn {
		t.Fatalf("mirror title = %q withdrawn=%v, want updated active entry", entry.Title, entry.Withdrawn)
	}
	if entry.SeverityBasis != "scanner: template #42" {
		t.Fatalf("mirror lost severity_basis: %q", entry.SeverityBasis)
	}
}

func TestRecordVulnRetiresEntryWhenKindChangesAwayFromVuln(t *testing.T) {
	t.Run("live kind change withdraws and can reactivate", func(t *testing.T) {
		h, p, lib := setupLabeledProject(t)
		p.Store.OnFact(func(f model.Fact, uris []string) {
			h.recordVuln(p, f, uris)
		})
		f, err := p.Store.AddFact(model.Fact{
			Kind: "vuln", Title: "原漏洞", Summary: "原摘要", Doc: "原复现",
			Severity: model.SeverityHigh, SeverityBasis: "scanner: template #42",
		})
		if err != nil {
			t.Fatal(err)
		}
		setAt := time.Now()
		if _, err := lib.SetLabels(vulnlib.LabelChange{IDs: []string{f.ID}, Label: vulnlib.LabelConfirmed, Project: p.ID}, setAt); err != nil {
			t.Fatal(err)
		}
		kindChanged, err := p.Store.UpdateFact(f.ID, func(row *model.Fact) {
			row.Kind = "note"
			row.Title = "改为线索"
			row.Summary = "重新归为线索"
		})
		if err != nil {
			t.Fatal(err)
		}
		retired, ok := lib.Entry(p.ID, f.ID)
		if !ok {
			t.Fatal("retired entry disappeared")
		}
		if !retired.Withdrawn || retired.Title != "改为线索" || retired.Summary != "重新归为线索" {
			t.Fatalf("retired entry = %+v", retired)
		}
		if retired.ClaimVersion != kindChanged.ClaimVersion || retired.ClaimHash != kindChanged.ClaimHash {
			t.Fatalf("retired binding = v%d/%s, want current fact v%d/%s",
				retired.ClaimVersion, retired.ClaimHash, kindChanged.ClaimVersion, kindChanged.ClaimHash)
		}
		if retired.Review != nil {
			t.Fatalf("non-vuln retirement kept a review: %+v", retired.Review)
		}
		if retired.Label != vulnlib.LabelConfirmed {
			t.Fatalf("retirement lost operator label: %q", retired.Label)
		}

		reactivated, err := p.Store.UpdateFact(f.ID, func(row *model.Fact) {
			row.Kind = "vuln"
			row.Title = "再次确认为漏洞"
		})
		if err != nil {
			t.Fatal(err)
		}
		active, ok := lib.Entry(p.ID, f.ID)
		if !ok || active.Withdrawn || active.Title != "再次确认为漏洞" ||
			active.ClaimVersion != reactivated.ClaimVersion || active.ClaimHash != reactivated.ClaimHash {
			t.Fatalf("reactivated entry = %+v ok=%v", active, ok)
		}
	})

	t.Run("backfill reconciles an entry whose fact is no longer a vuln", func(t *testing.T) {
		h, p, lib := setupLabeledProject(t)
		f, err := p.Store.AddFact(model.Fact{Kind: "vuln", Title: "旧漏洞", SeverityBasis: "scanner: template #42"})
		if err != nil {
			t.Fatal(err)
		}
		h.recordVuln(p, f, nil)
		if entry, ok := lib.Entry(p.ID, f.ID); !ok || entry.Withdrawn {
			t.Fatalf("seed entry = %+v ok=%v", entry, ok)
		}
		changed, err := p.Store.UpdateFact(f.ID, func(row *model.Fact) {
			row.Kind = "note"
			row.Title = "改为线索"
		})
		if err != nil {
			t.Fatal(err)
		}
		if entry, ok := lib.Entry(p.ID, f.ID); !ok || entry.Withdrawn {
			t.Fatalf("precondition: entry should still be stale before backfill: %+v ok=%v", entry, ok)
		}
		h.backfill(p)
		entry, ok := lib.Entry(p.ID, f.ID)
		if !ok || !entry.Withdrawn || entry.Title != "改为线索" || entry.ClaimVersion != changed.ClaimVersion {
			t.Fatalf("backfill entry = %+v ok=%v", entry, ok)
		}

		other, err := p.Store.AddFact(model.Fact{Kind: "cred", Title: "凭据"})
		if err != nil {
			t.Fatal(err)
		}
		h.recordVuln(p, other, nil)
		if _, ok := lib.Entry(p.ID, other.ID); ok {
			t.Fatal("non-vuln fact created a new vulnerability entry")
		}
	})
}
