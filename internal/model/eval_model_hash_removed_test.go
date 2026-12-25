package model

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestLegacyRunWithoutEvalModelHashStillDecodes(t *testing.T) {
	var run Run
	raw := `{"id":"r_legacy","intent_id":"in_1","node":"local","eval_model_hash":42,"eval_rounds":2,"eval_max_rounds":3,"status":"done"}`
	if err := json.Unmarshal([]byte(raw), &run); err != nil {
		t.Fatalf("old run record with retired eval_model_hash must stay readable: %v", err)
	}
	if run.ID != "r_legacy" || run.EvalRounds != 2 || run.EvalMaxRounds != 3 {
		t.Fatalf("legacy run decoded = %+v", run)
	}
	encoded, err := json.Marshal(run)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "eval_model_hash") {
		t.Fatalf("rewritten run still carries the retired evaluator model hash: %s", encoded)
	}
}
