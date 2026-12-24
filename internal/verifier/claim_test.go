package verifier

import (
	"context"
	"errors"
	"testing"

	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func TestReviewCannotBindToAnAssertionChangedMidReview(t *testing.T) {
	st, fact, root := setup(t)
	reviewed := *fact
	if _, err := st.UpdateFact(reviewed.ID, func(f *model.Fact) { f.Summary = "普通用户可读全部订单" }); err != nil {
		t.Fatal(err)
	}
	v := New(st, &stubExec{body: `{"verdict":"pass","notes":"复现了"}`}, root)
	_, err := v.Store.ReviewFact(model.Review{
		FactID: reviewed.ID, Verdict: "pass", ClaimVersion: reviewed.ClaimVersion, ClaimHash: reviewed.ClaimHash,
	})
	if !errors.Is(err, store.ErrReviewConflict) {
		t.Fatalf("stale verdict error = %v, want ErrReviewConflict", err)
	}
	if got, _ := st.FactByID(reviewed.ID); got.Withdrawn() || got.ClaimVersion != 2 {
		t.Fatalf("stale verdict changed the fact: %+v", got)
	}
	if reviews := st.Reviews(reviewed.ID); len(reviews) != 0 {
		t.Fatalf("stale verdict was recorded: %+v", reviews)
	}
}

func TestReviewPassRecordsTheCurrentClaimVersion(t *testing.T) {
	st, fact, root := setup(t)
	v := New(st, &stubExec{body: `{"verdict":"pass","notes":"复现了"}`}, root)
	review, err := v.Run(context.Background(), fact.ID)
	if err != nil {
		t.Fatal(err)
	}
	if review.ClaimVersion != fact.ClaimVersion || review.ClaimHash != fact.ClaimHash {
		t.Fatalf("review bound to v%d %q, want v%d %q", review.ClaimVersion, review.ClaimHash, fact.ClaimVersion, fact.ClaimHash)
	}
	reviews := st.Reviews(fact.ID)
	if len(reviews) != 1 || reviews[0].ClaimVersion != 1 {
		t.Fatalf("reviews = %+v", reviews)
	}
	if _, err := st.UpdateFact(fact.ID, func(f *model.Fact) { f.Title = "改个名字" }); err != nil {
		t.Fatal(err)
	}
	if reviews := st.Reviews(fact.ID); len(reviews) != 1 || reviews[0].ClaimVersion != 1 {
		t.Fatalf("rename moved the review binding: %+v", reviews)
	}
	got, _ := st.FactByID(fact.ID)
	if got.Withdrawn() || got.ClaimVersion != 1 {
		t.Fatalf("a review rewrote the fact: %+v", got)
	}
}

var _ = executor.Result{}
