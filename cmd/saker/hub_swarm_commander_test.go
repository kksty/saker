package main

import "testing"

// B has no commander in the daily loop. The project-level switch must decide
// that at attach time, not only the instance --no-decider flag: an operator who
// turns on 痕迹协作 would otherwise still pay for (and be steered by) a
// commander the architecture says is gone.
func TestSwarmProjectAttachesWithoutCommander(t *testing.T) {
	h, mgr := createOptionsHub(t, hubConfig{})
	p, err := mgr.Create("swarm", "acme.example")
	if err != nil {
		t.Fatal(err)
	}
	if err := p.SetSwarm(true); err != nil {
		t.Fatal(err)
	}
	h.attach(p)
	k := h.kits[p.ID]
	if k == nil {
		t.Fatal("attach did not register a kit")
	}
	if k.dec != nil || k.srv.Decider != nil {
		t.Fatal("a B project attached a commander")
	}
}

// The switch is applied to a running project, not only at restart: enabling B
// stops the commander, leaving B builds a fresh one, and the instance flag
// still wins in the direction of "no commander at all".
func TestSwarmSwitchStopsAndRebuildsTheCommander(t *testing.T) {
	h, mgr := createOptionsHub(t, hubConfig{})
	p, err := mgr.Create("swarm", "acme.example")
	if err != nil {
		t.Fatal(err)
	}
	h.attach(p)
	k := h.kits[p.ID]
	if k.dec == nil || k.srv.Decider == nil {
		t.Fatal("an A project should attach a commander")
	}

	h.applySwarm(k, true)
	if k.dec != nil || k.srv.Decider != nil {
		t.Fatal("the commander kept running after B was enabled")
	}
	h.applySwarm(k, false)
	if k.dec == nil || k.srv.Decider == nil {
		t.Fatal("leaving B did not rebuild the commander")
	}
}
