package main

import (
	"net/http"
	"testing"
	"time"
)

// The B (stigmergy) flag is a project manifest switch with a default-off value.
// It must round-trip through the project settings endpoint and stay readable
// while the project is attached (the API and routing read it live).
func TestProjectSwarmFlagDefaultsOffAndPersists(t *testing.T) {
	f := newInstanceReviewsHub(t, false)
	p, k := f.attached(t, "Acme", "acme.example")
	if p.SwarmMode() || k.srv.SwarmEnabled() {
		t.Fatal("a new project must not have the B application layer enabled")
	}
	code, out := putProject(t, f.h, p.ID, `{"swarm":true}`)
	if code != http.StatusOK || out["swarm"] != true {
		t.Fatalf("enable = %d %v", code, out)
	}
	if !p.SwarmMode() || !k.srv.SwarmEnabled() {
		t.Fatal("the running project did not pick up the swarm flag")
	}
	if man := readManifest(t, p); !man.Swarm {
		t.Fatal("the manifest did not persist the swarm flag")
	}
	code, out = putProject(t, f.h, p.ID, `{"swarm":false}`)
	if code != http.StatusOK || out["swarm"] != false {
		t.Fatalf("disable = %d %v", code, out)
	}
	if p.SwarmMode() || k.srv.SwarmEnabled() {
		t.Fatal("the running project kept the swarm flag after disabling it")
	}
}

// B owns admission, so enabling it must close the project review gate in the
// same request, refuse an explicit open, and keep the operator's stored switch
// for when B is turned off. The manifest must not be rewritten behind their
// back: the invariant is effective, not a second stored value.
func TestSwarmFixesProjectReviewClosed(t *testing.T) {
	f := newInstanceReviewsHub(t, false) // instance default: reviews open
	p, k := f.attached(t, "Acme", "acme.example")
	if k.srv.ReviewsDisabled() || k.srv.ReviewsPaused() {
		t.Fatal("fixture: the project should attach with reviews open")
	}

	code, out := putProject(t, f.h, p.ID, `{"swarm":true}`)
	if code != http.StatusOK || out["swarm"] != true {
		t.Fatalf("enable swarm = %d %v", code, out)
	}
	if out["reviews_disabled"] != true {
		t.Fatalf("enable swarm reports reviews_disabled=%v; want the effective gate closed", out["reviews_disabled"])
	}
	if out["reviews_disabled_override"] != nil {
		t.Fatalf("enable swarm wrote a stored review override: %v", out["reviews_disabled_override"])
	}
	if !k.srv.ReviewsDisabled() || !k.srv.ReviewsPaused() {
		t.Fatalf("running project = disabled %v paused %v; want the review phase suspended",
			k.srv.ReviewsDisabled(), k.srv.ReviewsPaused())
	}
	if man := readManifest(t, p); !man.Swarm || man.ReviewsDisabled != nil {
		t.Fatalf("manifest = swarm %v reviews_disabled %v; want swarm on and the switch untouched",
			man.Swarm, man.ReviewsDisabled)
	}

	// An explicit open is refused rather than stored and then contradicted.
	code, out = putProject(t, f.h, p.ID, `{"reviews_disabled":false}`)
	if code != http.StatusConflict || out["code"] != "swarm_review_closed" {
		t.Fatalf("open review under B = %d %v", code, out)
	}
	if k.srv.StoredReviewsDisabled() {
		t.Fatal("the refused open wrote the stored switch")
	}
	if man := readManifest(t, p); man.ReviewsDisabled != nil {
		t.Fatal("the refused open reached the manifest")
	}

	// Closing is still a legal (already-satisfied) store.
	code, out = putProject(t, f.h, p.ID, `{"reviews_disabled":true}`)
	if code != http.StatusOK || out["reviews_disabled_override"] != true {
		t.Fatalf("close review under B = %d %v", code, out)
	}

	// B off restores the stored switch, which is closed here.
	code, out = putProject(t, f.h, p.ID, `{"swarm":false}`)
	if code != http.StatusOK || out["reviews_disabled"] != true {
		t.Fatalf("leave B with a closed switch = %d %v", code, out)
	}
	if !k.srv.ReviewsDisabled() {
		t.Fatal("leaving B reopened a review the operator had stored closed")
	}
	// The A switch still opens it.
	code, out = putProject(t, f.h, p.ID, `{"reviews_disabled":false}`)
	if code != http.StatusOK || out["reviews_disabled"] != false {
		t.Fatalf("open review after B = %d %v", code, out)
	}
	if k.srv.ReviewsDisabled() || k.srv.ReviewsPaused() {
		t.Fatalf("after opening: disabled %v paused %v; want both open", k.srv.ReviewsDisabled(), k.srv.ReviewsPaused())
	}
}

// When B was the only reason reviews were suspended, leaving B restores the
// operator's open switch instead of leaving the phase paused.
func TestSwarmLeavingRestoresOpenReview(t *testing.T) {
	f := newInstanceReviewsHub(t, false)
	p, k := f.attached(t, "Acme", "acme.example")
	if k.srv.ReviewsDisabled() {
		t.Fatal("fixture: reviews should be open")
	}
	if code, out := putProject(t, f.h, p.ID, `{"swarm":true}`); code != http.StatusOK {
		t.Fatalf("enable swarm = %d %v", code, out)
	}
	if !k.srv.ReviewsPaused() {
		t.Fatal("enabling B did not suspend the review phase")
	}
	code, out := putProject(t, f.h, p.ID, `{"swarm":false}`)
	if code != http.StatusOK || out["reviews_disabled"] != false {
		t.Fatalf("leave B = %d %v", code, out)
	}
	if k.srv.ReviewsDisabled() || k.srv.ReviewsPaused() {
		t.Fatalf("after leaving B: disabled %v paused %v; want the open switch restored",
			k.srv.ReviewsDisabled(), k.srv.ReviewsPaused())
	}
}

// An operator pause that predates B must survive leaving B: B only undoes the
// suspension it added.
func TestSwarmLeavingKeepsOperatorReviewPause(t *testing.T) {
	f := newInstanceReviewsHub(t, false)
	p, k := f.attached(t, "Acme", "acme.example")
	// The operator's temporary pause is the same flag the verifier pause
	// endpoint sets; the endpoint's own contract is covered elsewhere.
	k.srv.SetReviewsPaused(true)
	if code, out := putProject(t, f.h, p.ID, `{"swarm":true}`); code != http.StatusOK {
		t.Fatalf("enable swarm = %d %v", code, out)
	}
	if code, out := putProject(t, f.h, p.ID, `{"swarm":false}`); code != http.StatusOK {
		t.Fatalf("leave B = %d %v", code, out)
	}
	if !k.srv.ReviewsPaused() {
		t.Fatal("leaving B cleared the operator's own review pause")
	}
}

// The swarm flag and the review switch can arrive in one save. The flag must be
// applied first: turning B off and opening review together is legal, while
// turning B on and opening review together is refused and leaves both alone.
func TestSwarmFlagAndReviewSwitchInOneSave(t *testing.T) {
	f := newInstanceReviewsHub(t, false)
	p, k := f.attached(t, "Acme", "acme.example")

	if code, out := putProject(t, f.h, p.ID, `{"swarm":true}`); code != http.StatusOK {
		t.Fatalf("enable swarm = %d %v", code, out)
	}
	if !k.srv.ReviewsDisabled() {
		t.Fatal("fixture: B should have closed review")
	}

	code, out := putProject(t, f.h, p.ID, `{"swarm":false,"reviews_disabled":false}`)
	if code != http.StatusOK || out["swarm"] != false || out["reviews_disabled"] != false {
		t.Fatalf("leave B and open review in one save = %d %v", code, out)
	}
	if k.srv.ReviewsDisabled() || k.srv.ReviewsPaused() {
		t.Fatalf("combined leave-B/open = disabled %v paused %v", k.srv.ReviewsDisabled(), k.srv.ReviewsPaused())
	}

	// The reverse combination is contradictory and is refused as a whole.
	code, out = putProject(t, f.h, p.ID, `{"swarm":true,"reviews_disabled":false}`)
	if code != http.StatusConflict || out["code"] != "swarm_review_closed" {
		t.Fatalf("enable B and open review in one save = %d %v", code, out)
	}
	if p.SwarmMode() || k.srv.ReviewsDisabled() {
		t.Fatalf("refused save applied part of the request: swarm %v disabled %v", p.SwarmMode(), k.srv.ReviewsDisabled())
	}
}

// --resident-idle is an instance capability: it must reach every attached
// project, otherwise the flag would parse and never change dispatch behavior.
func TestHubPassesResidentIdleToTheProject(t *testing.T) {
	f := newInstanceReviewsHub(t, false)
	f.h.cfg.ResidentIdle = 42 * time.Minute
	_, k := f.attached(t, "Acme", "acme.example")
	if k.srv.ResidentIdle != 42*time.Minute {
		t.Fatalf("resident idle = %s, want 42m", k.srv.ResidentIdle)
	}
}
