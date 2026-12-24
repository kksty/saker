package model

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRunTierIsPresentOnlyWhenKnown(t *testing.T) {
	old, err := json.Marshal(Run{ID: "r_old", IntentID: "in_1"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(old), `"tier"`) {
		t.Fatalf("a run with no tier serialized one: %s", old)
	}

	fresh, err := json.Marshal(Run{ID: "r_new", IntentID: "in_1", ResolvedProfile: "cheap", Tier: "worker"})
	if err != nil {
		t.Fatal(err)
	}
	var back Run
	if err := json.Unmarshal(fresh, &back); err != nil {
		t.Fatal(err)
	}
	if back.Tier != "worker" || back.ResolvedProfile != "cheap" {
		t.Fatalf("tier did not survive the ledger round trip: %+v", back)
	}
}
