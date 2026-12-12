package settings

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The instance concurrency defaults accept empty (inherit), 0 (uncapped) and a
// positive integer. A negative number is refused, not stored: the cap
// comparison reads <= 0 as "uncapped", so keeping -1 would silently lift the
// limit the operator tried to set.
func TestRuntimeConcurrencyLimitsValidate(t *testing.T) {
	st, err := LoadAt(filepath.Join(t.TempDir(), "settings.json"), "")
	if err != nil {
		t.Fatal(err)
	}
	zero, two := 0, 2
	for _, rt := range []Runtime{
		{AuxiliaryConcurrency: 1},                                   // both inherit
		{AuxiliaryConcurrency: 1, MaxRuns: &zero, MaxWorkers: &two}, // 0 means uncapped
		{AuxiliaryConcurrency: 1, MaxRuns: &two, MaxWorkers: &zero}, // mixed
	} {
		if err := st.SetRuntime(rt); err != nil {
			t.Fatalf("SetRuntime(%+v) = %v", rt, err)
		}
	}

	negative := -1
	for _, tc := range []struct {
		name string
		rt   Runtime
		key  string
	}{
		{"max_runs", Runtime{AuxiliaryConcurrency: 1, MaxRuns: &negative}, "max_runs"},
		{"max_workers", Runtime{AuxiliaryConcurrency: 1, MaxWorkers: &negative}, "max_workers"},
	} {
		if err := st.SetRuntime(tc.rt); err == nil || !strings.Contains(err.Error(), tc.key) {
			t.Fatalf("%s negative = %v, want a rejection naming the field", tc.name, err)
		}
	}

	// The last accepted save is what reloads; the refused ones never reached disk.
	if got := st.RuntimeSettings(); got.MaxRuns == nil || *got.MaxRuns != 2 || got.MaxWorkers == nil || *got.MaxWorkers != 0 {
		t.Fatalf("stored runtime = %+v", got)
	}
}

// A hand-edited file is not a save, so it bypasses Validate. A negative number
// there must read as "inherit" instead of reaching the cap comparison as -1.
func TestRuntimeSettingsTreatsNegativeHandEditAsInherit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(path, []byte(`{"model":{},"runtime":{"auxiliary_concurrency":1,"max_runs":-3,"max_workers":-3}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := LoadAt(path, "")
	if err != nil {
		t.Fatal(err)
	}
	got := st.RuntimeSettings()
	if got.MaxRuns != nil || got.MaxWorkers != nil {
		t.Fatalf("negative hand edit survived as %+v", got)
	}
}
