package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/project"
)

func TestInvalidProjectSettingsDoNotApplyEarlierFields(t *testing.T) {
	for _, body := range []string{
		`{"scope":"changed","max_runs":-1}`,
		`{"scope":"changed","max_runs":2,"round_timeout":"bad-duration"}`,
		`{"scope":"changed","max_runs":2,"worker_profile":"missing"}`,
	} {
		t.Run(body, func(t *testing.T) {
			h, _ := singleModelHub(t)
			mgr, err := project.Open(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			p, err := mgr.Create("settings", "original")
			if err != nil {
				t.Fatal(err)
			}
			h.mgr = mgr
			w := httptest.NewRecorder()
			h.updateProject(w, httptest.NewRequest(http.MethodPut, "/api/projects/"+p.ID, strings.NewReader(body)), p.ID)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("status = %d: %s", w.Code, w.Body.String())
			}
			// Reopen from disk too: a rejected request must leave no partial save.
			reopened, err := project.Open(mgr.Root)
			if err != nil {
				t.Fatal(err)
			}
			got := reopened.Get(p.ID)
			if got.ScopeText() != "original" || got.RoundTimeoutRaw() != "" {
				t.Fatalf("rejected settings changed scope or timeout")
			}
			if _, ok := got.MaxRunsOverride(); ok {
				t.Fatal("rejected settings changed concurrency")
			}
		})
	}
}

// The project info response carries no premise_policy key: the field is gone
// from the API surface, not merely defaulted.
func TestProjectInfoHasNoPremisePolicyKey(t *testing.T) {
	h, _ := singleModelHub(t)
	mgr, err := project.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p, err := mgr.Create("surface", "acme.example")
	if err != nil {
		t.Fatal(err)
	}
	h.mgr = mgr
	var body map[string]any
	if err := json.Unmarshal(mustJSON(t, h.info(mgr.Get(p.ID))), &body); err != nil {
		t.Fatal(err)
	}
	if _, ok := body["premise_policy"]; ok {
		t.Fatalf("project info still carries premise_policy: %v", body)
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// putProjectSettings sends one settings save (the form's single PUT) and decodes
// the JSON answer.
func putProjectSettings(t *testing.T, h *hub, id, body string) (int, map[string]any) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.updateProject(rec, httptest.NewRequest(http.MethodPut, "/api/projects/"+id, strings.NewReader(body)), id)
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("response is not JSON: %v (%s)", err, rec.Body.String())
	}
	return rec.Code, out
}

// The regression this whole change exists for: the console submits max_runs and
// round_timeout in one save. The old handler called SetMaxRuns then
// SetRoundTimeout, so when the second write failed the first value was already
// on disk while the response reported an error — a half-save the page could not
// know about. One atomic commit means:
//   - exactly ONE manifest write for both fields, and
//   - a failure injected on that write leaves both values untouched.
//
// The seam fails a hypothetical second commit: a two-write implementation would
// hit it on round_timeout and leave max_runs applied, while the single commit
// never reaches it. (A filesystem blocker such as project.json.tmp cannot
// express this — it fails the first write too; the next test covers that.)
func TestUpdateProjectSavesBothSettingsInOneManifestWrite(t *testing.T) {
	h, mgr := createOptionsHub(t, hubConfig{MaxRuns: 3, RoundTimeout: 15 * time.Minute, NoDecider: true})
	p, err := mgr.Create("settings", "acme.example")
	if err != nil {
		t.Fatal(err)
	}
	commits := 0
	restore := project.SetManifestCommitForTests(func(_ *project.Project, commit func() error) error {
		commits++
		if commits == 2 {
			return errors.New("disk full on a second write (injected)")
		}
		return commit()
	})
	defer restore()

	code, out := putProjectSettings(t, h, p.ID, `{"max_runs":2,"round_timeout":"10m"}`)
	if code != http.StatusOK {
		t.Fatalf("save = %d %v; want 200 (a two-write handler half-saves here)", code, out)
	}
	if commits != 1 {
		t.Fatalf("manifest committed %d times, want 1: both settings belong to one manifest write", commits)
	}
	if out["max_runs"] != float64(2) || out["max_runs_effective"] != float64(2) || out["round_timeout"] != "10m" {
		t.Fatalf("response = %v; want saved max_runs 2 and round_timeout 10m", out)
	}
	live := mgr.Get(p.ID)
	if v, ok := live.MaxRunsOverride(); !ok || v != 2 {
		t.Fatalf("live max_runs = %d, %v; want 2, true", v, ok)
	}
	if raw := live.RoundTimeoutRaw(); raw != "10m" {
		t.Fatalf("live round_timeout = %q; want 10m", raw)
	}

	// Reopen from disk: both values must still be there.
	reopened, err := project.Open(mgr.Root)
	if err != nil {
		t.Fatal(err)
	}
	again := reopened.Get(p.ID)
	if again == nil {
		t.Fatal("project missing after reopen")
	}
	t.Cleanup(func() { _ = again.Store.Close() })
	if v, ok := again.MaxRunsOverride(); !ok || v != 2 {
		t.Fatalf("reopened max_runs = %d, %v; want 2, true", v, ok)
	}
	if raw := again.RoundTimeoutRaw(); raw != "10m" {
		t.Fatalf("reopened round_timeout = %q; want 10m", raw)
	}
}

// A failed commit of the merged settings write must answer 500 with the storage
// reason (not 404 as the old generic setter errors did), and both the live
// values and the reopened manifest must keep the previous values. Blocking
// project.json.tmp is the deterministic disk failure used by
// internal/project's manifest_failure_test: it works on Windows and Unix.
//
// This test also fails the old two-write code, but on the status mapping (its
// first setter already fails and answers 404), not on the half-save itself: with
// the tmp path blocked, every write fails, so the old handler never reached the
// second setter. The half-save is pinned by
// TestUpdateProjectSavesBothSettingsInOneManifestWrite above.
func TestUpdateProjectSettingsWriteFailureIs500AndChangesNothing(t *testing.T) {
	h, mgr := createOptionsHub(t, hubConfig{MaxRuns: 3, RoundTimeout: 15 * time.Minute, NoDecider: true})
	p, err := mgr.Create("settings", "acme.example")
	if err != nil {
		t.Fatal(err)
	}
	// Seed both stored values through the same endpoint, so the failing save has
	// two existing values to preserve.
	if code, out := putProjectSettings(t, h, p.ID, `{"max_runs":2,"round_timeout":"10m"}`); code != http.StatusOK {
		t.Fatalf("seed save = %d %v", code, out)
	}
	path := filepath.Join(p.Dir, project.ManifestFile)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path+".tmp", 0o755); err != nil {
		t.Fatal(err)
	}

	code, out := putProjectSettings(t, h, p.ID, `{"max_runs":5,"round_timeout":"30m"}`)
	if code != http.StatusInternalServerError {
		t.Fatalf("save with blocked manifest write = %d %v; want 500 (not 404: the project exists)", code, out)
	}
	if out["code"] != "project_settings_write_failed" {
		t.Fatalf("error code = %v; want project_settings_write_failed", out["code"])
	}
	if msg, _ := out["error"].(string); !strings.Contains(msg, "未保存") {
		t.Fatalf("error %q does not say the settings were not saved", msg)
	}

	// Memory: both values keep the previous save.
	live := mgr.Get(p.ID)
	if v, ok := live.MaxRunsOverride(); !ok || v != 2 {
		t.Fatalf("live max_runs after failed save = %d, %v; want 2, true", v, ok)
	}
	if raw := live.RoundTimeoutRaw(); raw != "10m" {
		t.Fatalf("live round_timeout after failed save = %q; want 10m", raw)
	}
	// Disk: byte-for-byte unchanged.
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatalf("failed save rewrote project.json:\n before=%s\n after =%s", before, after)
	}
	// Reopen: both values keep the previous save.
	reopened, err := project.Open(mgr.Root)
	if err != nil {
		t.Fatal(err)
	}
	again := reopened.Get(p.ID)
	if again == nil {
		t.Fatal("project missing after reopen")
	}
	t.Cleanup(func() { _ = again.Store.Close() })
	if v, ok := again.MaxRunsOverride(); !ok || v != 2 {
		t.Fatalf("reopened max_runs = %d, %v; want 2, true", v, ok)
	}
	if raw := again.RoundTimeoutRaw(); raw != "10m" {
		t.Fatalf("reopened round_timeout = %q; want 10m", raw)
	}
}

// A save naming a project that does not exist is a 404, not a 500 and not a
// panic — and it must not create anything on disk.
func TestUpdateProjectMissingProjectIs404(t *testing.T) {
	h, _ := createOptionsHub(t, hubConfig{NoDecider: true})
	code, out := putProjectSettings(t, h, "p-missing", `{"max_runs":2,"round_timeout":"10m"}`)
	if code != http.StatusNotFound {
		t.Fatalf("missing project save = %d %v; want 404", code, out)
	}
	if msg, _ := out["error"].(string); !strings.Contains(msg, "项目不存在") {
		t.Fatalf("missing project error = %q; want 项目不存在", msg)
	}
}

// One save, both fields, each optional: omitted keeps the stored value,
// max_runs null clears to "inherit", max_runs 0 means uncapped, round_timeout
// "" clears to "inherit", "0" means unlimited. Malformed input stays a 400 and
// writes nothing (TestInvalidProjectSettingsDoNotApplyEarlierFields covers the
// mixed valid+invalid request).
func TestUpdateProjectSettingsOmittedClearZeroAndNull(t *testing.T) {
	h, mgr := createOptionsHub(t, hubConfig{MaxRuns: 3, RoundTimeout: 15 * time.Minute, NoDecider: true})
	p, err := mgr.Create("settings", "acme.example")
	if err != nil {
		t.Fatal(err)
	}

	// Both fields in one save.
	code, out := putProjectSettings(t, h, p.ID, `{"max_runs":2,"round_timeout":"10m"}`)
	if code != http.StatusOK {
		t.Fatalf("both = %d %v", code, out)
	}
	if out["max_runs"] != float64(2) || out["max_runs_effective"] != float64(2) || out["round_timeout"] != "10m" {
		t.Fatalf("both response = %v", out)
	}

	// max_runs omitted: only round_timeout changes ("0" = unlimited).
	code, out = putProjectSettings(t, h, p.ID, `{"round_timeout":"0"}`)
	if code != http.StatusOK {
		t.Fatalf("timeout-only = %d %v", code, out)
	}
	if out["max_runs"] != float64(2) || out["round_timeout"] != "0" {
		t.Fatalf("timeout-only response = %v; want max_runs kept at 2 and round_timeout 0", out)
	}
	if got := h.commanderRoundTimeout(mgr.Get(p.ID)); got != 0 {
		t.Fatalf("round_timeout \"0\" effective = %s; want unlimited", got)
	}

	// round_timeout omitted: max_runs 0 means uncapped and is stored as a value,
	// not treated as "inherit"; round_timeout stays "0".
	code, out = putProjectSettings(t, h, p.ID, `{"max_runs":0}`)
	if code != http.StatusOK {
		t.Fatalf("max_runs-only = %d %v", code, out)
	}
	if out["max_runs"] != float64(0) || out["max_runs_effective"] != float64(0) {
		t.Fatalf("max_runs 0 response = %v; want 0 and effective 0 (uncapped)", out)
	}
	if out["round_timeout"] != "0" {
		t.Fatalf("omitted round_timeout = %v; want unchanged \"0\"", out["round_timeout"])
	}

	// max_runs null clears to inherit (instance 3); round_timeout stays "0".
	code, out = putProjectSettings(t, h, p.ID, `{"max_runs":null}`)
	if code != http.StatusOK {
		t.Fatalf("clear max_runs = %d %v", code, out)
	}
	if out["max_runs"] != nil || out["max_runs_effective"] != float64(3) {
		t.Fatalf("cleared max_runs response = %v; want null / instance 3", out)
	}
	if out["round_timeout"] != "0" {
		t.Fatalf("omitted round_timeout after clearing max_runs = %v; want unchanged \"0\"", out["round_timeout"])
	}

	// round_timeout "" clears to inherit; max_runs stays cleared.
	code, out = putProjectSettings(t, h, p.ID, `{"round_timeout":""}`)
	if code != http.StatusOK {
		t.Fatalf("clear round_timeout = %d %v", code, out)
	}
	if out["round_timeout"] != nil {
		t.Fatalf("cleared round_timeout response = %v; want omitted", out["round_timeout"])
	}
	if out["max_runs"] != nil || out["max_runs_effective"] != float64(3) {
		t.Fatalf("max_runs after clearing round_timeout = %v; want still inherited", out)
	}
	if got := h.commanderRoundTimeout(mgr.Get(p.ID)); got != 15*time.Minute {
		t.Fatalf("after clear the effective round timeout = %s; want the instance 15m", got)
	}

	// The final state survives a reopen. Reopening also proves the omitted
	// round_timeout in the earlier save did not write a stale copy.
	reopened, err := project.Open(mgr.Root)
	if err != nil {
		t.Fatal(err)
	}
	again := reopened.Get(p.ID)
	if again == nil {
		t.Fatal("project missing after reopen")
	}
	t.Cleanup(func() { _ = again.Store.Close() })
	if _, ok := again.MaxRunsOverride(); ok {
		t.Fatal("cleared max_runs survived the reopen")
	}
	if raw := again.RoundTimeoutRaw(); raw != "" {
		t.Fatalf("cleared round_timeout survived the reopen: %q", raw)
	}
}
