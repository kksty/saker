package api

// B (stigmergy) fixes the review gate closed. These cases pin the invariant at
// the server boundary: the stored switch is preserved but cannot open review
// while swarm is on, an unverified premise is admitted as a lead under the
// closed gate, and turning swarm off restores the operator's own switch.

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
)

type verifierStatusView struct {
	Enabled        bool   `json:"enabled"`
	Paused         bool   `json:"paused"`
	Disabled       bool   `json:"disabled"`
	StoredDisabled bool   `json:"stored_disabled"`
	Reason         string `json:"reason"`
}

func readVerifierStatus(t *testing.T, f *agentFixture) verifierStatusView {
	t.Helper()
	rec := call(t, f.srv, http.MethodGet, "/api/verifier", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("verifier status = %d %s", rec.Code, rec.Body.String())
	}
	var out verifierStatusView
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestSwarmClosesReviewAndRestoresTheStoredSwitch(t *testing.T) {
	f := newAgentFixture(t)
	// Start in A mode with the operator's switch open. SetReviewsDisabled is the
	// runtime half; the hub-level test covers the manifest round trip.
	f.srv.SetReviewsDisabled(false)
	if f.srv.ReviewsDisabled() {
		t.Fatal("fixture: review should start open")
	}
	if status := readVerifierStatus(t, f); status.Disabled || status.Reason != "" {
		t.Fatalf("A-mode status = %+v", status)
	}

	enableSwarm(t, f)
	if !f.srv.ReviewsDisabled() {
		t.Fatal("B mode did not close the effective review gate")
	}
	status := readVerifierStatus(t, f)
	if !status.Disabled || status.StoredDisabled || status.Reason != "swarm" {
		t.Fatalf("B-mode status = %+v; want disabled by swarm with the stored switch untouched", status)
	}

	// Opening review is refused, not persisted and then contradicted by the gate.
	rec := call(t, f.srv, http.MethodPost, "/api/verifier/enable", nil)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "swarm_review_closed") {
		t.Fatalf("enable under B = %d %s", rec.Code, rec.Body.String())
	}
	if f.srv.StoredReviewsDisabled() {
		t.Fatal("a refused enable wrote the stored switch")
	}
	rec = call(t, f.srv, http.MethodPost, "/api/verifier/resume", nil)
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "verify_disabled") {
		t.Fatalf("resume under B = %d %s", rec.Code, rec.Body.String())
	}

	// Closed review relaxes premise admission: an unverified reviewable fact is
	// accepted as a necessary premise, while its label stays unverified.
	source := swarmFact(t, f, model.Fact{Kind: "host", Title: "未核验入口"})
	rec = f.call(t, f.srcID, http.MethodPost, "/api/swarm/intents", map[string]any{
		"title": "沿未核验入口继续", "description": "d", "eval": "留下原始响应",
		"constraints":   "沿用项目约束",
		"sources":       []map[string]string{{"kind": "fact", "id": source.ID}},
		"from_fact_ids": []string{source.ID},
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("registration with an unverified premise under closed review = %d %s", rec.Code, rec.Body.String())
	}
	in := decodeSwarmIntent(t, rec.Body.Bytes())
	rec = f.call(t, f.srcID, http.MethodGet, "/api/swarm/intents/"+in.ID, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("detail = %d %s", rec.Code, rec.Body.String())
	}
	var detail struct {
		ReviewsDisabled bool `json:"reviews_disabled"`
		Sources         []struct {
			ID          string   `json:"id"`
			Roles       []string `json:"roles"`
			ReviewLabel string   `json:"review_label"`
		} `json:"sources"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if !detail.ReviewsDisabled {
		t.Fatal("detail does not report the forced-closed review gate")
	}
	premiseID := source.ID
	foundPremise := false
	for _, row := range detail.Sources {
		if row.ID != premiseID || !swarmContains(row.Roles, "premise") {
			continue
		}
		foundPremise = true
		if row.ReviewLabel != "未核验（复核关闭）" {
			t.Fatalf("premise row = %+v; want the honest unverified label", row)
		}
	}
	if !foundPremise {
		t.Fatalf("detail did not resolve the premise: %+v", detail.Sources)
	}

	// Turning B off restores the stored switch: it was never rewritten.
	if err := f.p.SetSwarm(false); err != nil {
		t.Fatal(err)
	}
	if f.srv.ReviewsDisabled() {
		t.Fatal("turning B off kept review closed")
	}
	if status := readVerifierStatus(t, f); status.Disabled || status.StoredDisabled || status.Reason != "" {
		t.Fatalf("restored A-mode status = %+v", status)
	}
	if rec := call(t, f.srv, http.MethodPost, "/api/verifier/enable", nil); rec.Code != http.StatusOK {
		t.Fatalf("enable after B off = %d %s", rec.Code, rec.Body.String())
	}
}
