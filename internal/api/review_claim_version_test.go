package api

import (
	"testing"

	"github.com/kksty/saker/internal/model"
)

func TestOperatorReviewBindsTheVersionThePageShowed(t *testing.T) {
	s, p := newBindingServer(t)
	reviewed := func(title string) model.Fact {
		f, err := p.Store.AddFact(model.Fact{Kind: "vuln", Title: title, Summary: "断言 v1"})
		if err != nil {
			t.Fatal(err)
		}
		moved, err := p.Store.UpdateFact(f.ID, func(x *model.Fact) { x.Summary = "断言 v2" })
		if err != nil {
			t.Fatal(err)
		}
		if moved.ClaimVersion != 2 {
			t.Fatalf("fixture: claim version = %d, want 2", moved.ClaimVersion)
		}
		return moved
	}

	stale := reviewed("页面停在 v1")
	rec := call(t, s, "POST", "/api/facts/"+stale.ID+"/review", map[string]any{
		"verdict": "reject", "notes": "复现不了", "claim_version": 1,
	})
	if rec.Code != 409 {
		t.Fatalf("stale version = %d %s, want 409", rec.Code, rec.Body.String())
	}
	if got, _ := p.Store.FactByID(stale.ID); got.Withdrawn() || got.ClaimVersion != 2 {
		t.Fatalf("a refused verdict moved the fact to %+v", got)
	}
	if revs := p.Store.Reviews(stale.ID); len(revs) != 0 {
		t.Fatalf("a refused verdict was recorded: %+v", revs)
	}

	current := reviewed("页面与账本一致")
	rec = call(t, s, "POST", "/api/facts/"+current.ID+"/review", map[string]any{
		"verdict": "reject", "notes": "复现不了", "claim_version": 2,
	})
	if rec.Code != 200 {
		t.Fatalf("current version = %d %s", rec.Code, rec.Body.String())
	}

	old := reviewed("老控制台不带版本")
	rec = call(t, s, "POST", "/api/facts/"+old.ID+"/review", map[string]any{
		"verdict": "reject", "notes": "复现不了",
	})
	if rec.Code != 200 {
		t.Fatalf("no version = %d %s", rec.Code, rec.Body.String())
	}
	revs := p.Store.Reviews(old.ID)
	if len(revs) != 1 || revs[0].ClaimVersion != 2 || revs[0].ClaimHash != old.ClaimHash {
		t.Fatalf("fallback verdict = %+v, want it bound to v2/%s", revs, old.ClaimHash)
	}
}
