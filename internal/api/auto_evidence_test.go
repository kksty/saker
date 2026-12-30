package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/project"
	"github.com/kksty/saker/internal/store"
)

type autoEvidenceAPIFixture struct {
	s       *Server
	st      *store.Store
	project *project.Project
	in      model.Intent
	run     model.Run
	work    string
}

func newAutoEvidenceAPIFixture(t *testing.T, instance int, override *int) *autoEvidenceAPIFixture {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "ledger.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	s := New(st, nil, dir, filepath.Join(dir, "cases"))
	s.Ingest.MaxEvidence = instance
	s.Project = &project.Project{Manifest: project.Manifest{AutoEvidenceLimit: override}}
	in, err := st.CreateIntent(model.Intent{Title: "自动证据上限"})
	if err != nil {
		t.Fatal(err)
	}
	work := filepath.Join(s.CaseRoot, in.ID)
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	run, err := st.AddRun(model.Run{IntentID: in.ID, Node: "local"})
	if err != nil {
		t.Fatal(err)
	}
	return &autoEvidenceAPIFixture{s: s, st: st, project: s.Project, in: in, run: run, work: work}
}

func (f *autoEvidenceAPIFixture) write(t *testing.T, name, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(filepath.Join(f.work, name)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(f.work, name), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (f *autoEvidenceAPIFixture) settle(t *testing.T, run model.Run, work string) model.IngestOutcome {
	t.Helper()
	return f.s.settleRun(run.ID, run.IntentID, f.s.CaseRoot, work, run.StartedAt.Add(-time.Second))
}

func TestSettleRunUsesProjectAutoEvidenceLimitAndSummary(t *testing.T) {
	for _, tc := range []struct {
		name        string
		instance    int
		override    *int
		wantLimit   int
		wantSource  string
		wantAuto    int
		wantOmitted int
	}{
		{name: "omitted override inherits instance", instance: 3, override: nil, wantLimit: 3, wantSource: model.EvidenceLimitSourceInstance, wantAuto: 3},
		{name: "zero override disables auto registration", instance: 3, override: autoEvidenceIntPtr(0), wantLimit: 0, wantSource: model.EvidenceLimitSourceProject, wantAuto: 0},
		{name: "positive override caps per run", instance: 1, override: autoEvidenceIntPtr(2), wantLimit: 2, wantSource: model.EvidenceLimitSourceProject, wantAuto: 2, wantOmitted: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newAutoEvidenceAPIFixture(t, tc.instance, tc.override)
			for _, name := range []string{"a.txt", "b.txt", "c.txt"} {
				f.write(t, name, name+"-body-UNIQUE")
			}
			out := f.settle(t, f.run, f.work)
			if out.AutoEvidence == nil {
				t.Fatal("settle outcome has no auto evidence summary")
			}
			if out.AutoEvidence.EffectiveLimit != tc.wantLimit || out.AutoEvidence.LimitSource != tc.wantSource {
				t.Fatalf("summary limit/source = %d/%q, want %d/%q", out.AutoEvidence.EffectiveLimit, out.AutoEvidence.LimitSource, tc.wantLimit, tc.wantSource)
			}
			if out.PersistedEvidence != tc.wantAuto || len(f.st.Evidence()) != tc.wantAuto {
				t.Fatalf("persisted evidence = %d / %d, want %d", out.PersistedEvidence, len(f.st.Evidence()), tc.wantAuto)
			}

			rec := serveMux(t, f.s, httptest.NewRequest(http.MethodGet, "/api/runs/"+f.run.ID, nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("GET run = %d %s", rec.Code, rec.Body.String())
			}
			var runBody struct {
				Run struct {
					Ingest *model.IngestOutcome `json:"ingest"`
				} `json:"run"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &runBody); err != nil {
				t.Fatal(err)
			}
			if runBody.Run.Ingest == nil || runBody.Run.Ingest.AutoEvidence == nil {
				t.Fatalf("GET run does not carry the auto evidence summary: %s", rec.Body.String())
			}
			saved := runBody.Run.Ingest.AutoEvidence
			if saved.EffectiveLimit != tc.wantLimit || saved.LimitSource != tc.wantSource || saved.Counts != out.AutoEvidence.Counts {
				t.Fatalf("run summary = %+v, want limit %d/%s and counts %+v", saved, tc.wantLimit, tc.wantSource, out.AutoEvidence.Counts)
			}

			rec = serveMux(t, f.s, httptest.NewRequest(http.MethodGet, "/api/runs/"+f.run.ID+"/auto-evidence", nil))
			if tc.wantLimit == 0 {
				if rec.Code != http.StatusNotFound {
					t.Fatalf("limit 0 auto-evidence = %d %s, want 404", rec.Code, rec.Body.String())
				}
				if !strings.Contains(rec.Body.String(), "没有自动证据清单") {
					t.Fatalf("limit 0 404 does not explain the missing manifest: %s", rec.Body.String())
				}
				return
			}
			if rec.Code != http.StatusOK {
				t.Fatalf("GET auto-evidence = %d %s", rec.Code, rec.Body.String())
			}
			var view autoEvidenceResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
				t.Fatal(err)
			}
			if view.RunID != f.run.ID || view.IntentID != f.in.ID || view.Manifest != "runs/"+f.run.ID+".auto-evidence.jsonl" {
				t.Fatalf("auto-evidence view identity = %+v", view)
			}
			if view.Header.Kind != "header" || view.Header.Run != f.run.ID || view.Header.EffectiveLimit != tc.wantLimit || view.Header.LimitSource != tc.wantSource {
				t.Fatalf("header = %+v", view.Header)
			}
			if len(view.Entries) != 3 || view.Total != 3 || view.Counts.Total != 3 {
				t.Fatalf("entries=%d total=%d counts=%+v, want all three files listed", len(view.Entries), view.Total, view.Counts)
			}
			if view.Counts.AutoRegistered != tc.wantAuto || view.Counts.OmittedLimit != tc.wantOmitted {
				t.Fatalf("counts = %+v, want auto %d / omitted %d", view.Counts, tc.wantAuto, tc.wantOmitted)
			}
			if view.Summary == nil || view.Summary.EffectiveLimit != tc.wantLimit || view.Summary.Counts != view.Counts {
				t.Fatalf("view summary = %+v, want limit %d and the header counts", view.Summary, tc.wantLimit)
			}
		})
	}
}

func TestSettleRunRetryReusesRecordedLimitInsteadOfChangedProjectOverride(t *testing.T) {
	f := newAutoEvidenceAPIFixture(t, 5, autoEvidenceIntPtr(2))
	for _, name := range []string{"a.txt", "b.txt", "c.txt"} {
		f.write(t, name, name+"-body-UNIQUE")
	}
	first := f.settle(t, f.run, f.work)
	if first.AutoEvidence == nil || first.AutoEvidence.EffectiveLimit != 2 || first.AutoEvidence.LimitSource != model.EvidenceLimitSourceProject {
		t.Fatalf("first settle summary = %+v", first.AutoEvidence)
	}
	four := 4
	f.project.AutoEvidenceLimit = &four
	f.write(t, "d.txt", "d.txt-body-UNIQUE")

	second := f.settle(t, f.run, f.work)
	if second.AutoEvidence == nil || second.AutoEvidence.EffectiveLimit != 2 || second.AutoEvidence.LimitSource != model.EvidenceLimitSourceProject {
		t.Fatalf("retry summary = %+v, want recorded 2/project", second.AutoEvidence)
	}
	if second.PersistedEvidence != 0 || len(f.st.Evidence()) != 2 {
		t.Fatalf("retry persisted %d / evidence=%d, want 0 / 2", second.PersistedEvidence, len(f.st.Evidence()))
	}
	rec := serveMux(t, f.s, httptest.NewRequest(http.MethodGet, "/api/runs/"+f.run.ID+"/auto-evidence", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET auto-evidence = %d %s", rec.Code, rec.Body.String())
	}
	var view autoEvidenceResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		t.Fatal(err)
	}
	if view.Header.EffectiveLimit != 2 || view.Header.LimitSource != model.EvidenceLimitSourceProject {
		t.Fatalf("retry header = %+v, want recorded 2/project", view.Header)
	}
	if view.Counts.AutoRegistered != 2 || view.Counts.OmittedLimit != 2 {
		t.Fatalf("retry counts = %+v, want 2 auto_registered + 2 omitted_limit", view.Counts)
	}
}

func TestRunAutoEvidenceAuthorizationAndMissingCases(t *testing.T) {
	f := newAutoEvidenceAPIFixture(t, 5, autoEvidenceIntPtr(2))
	f.write(t, "a.txt", "a-body-UNIQUE")
	ownOut := f.settle(t, f.run, f.work)
	if ownOut.AutoEvidence == nil || ownOut.AutoEvidence.Manifest == "" {
		t.Fatalf("own run has no manifest: %+v", ownOut.AutoEvidence)
	}

	otherIn, err := f.st.CreateIntent(model.Intent{Title: "另一个意图"})
	if err != nil {
		t.Fatal(err)
	}
	otherWork := filepath.Join(f.s.CaseRoot, otherIn.ID)
	if err := os.MkdirAll(otherWork, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(otherWork, "b.txt"), []byte("b-body-UNIQUE"), 0o644); err != nil {
		t.Fatal(err)
	}
	otherRun, err := f.st.AddRun(model.Run{IntentID: otherIn.ID, Node: "local"})
	if err != nil {
		t.Fatal(err)
	}
	if out := f.settle(t, otherRun, otherWork); out.AutoEvidence == nil || out.AutoEvidence.Manifest == "" {
		t.Fatalf("other run has no manifest: %+v", out.AutoEvidence)
	}

	supportRun, err := f.st.AddRun(model.Run{IntentID: "in_support", Purpose: "verifier", Node: "local"})
	if err != nil {
		t.Fatal(err)
	}
	supportWork := filepath.Join(f.s.CaseRoot, "support-case")
	if err := os.MkdirAll(supportWork, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(supportWork, "v.txt"), []byte("v-body-UNIQUE"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out := f.s.settleRun(supportRun.ID, supportRun.IntentID, f.s.CaseRoot, supportWork, supportRun.StartedAt.Add(-time.Second)); out.AutoEvidence == nil || out.AutoEvidence.Manifest == "" {
		t.Fatalf("support run has no manifest: %+v", out.AutoEvidence)
	}

	path := func(runID string) string { return "/api/runs/" + runID + "/auto-evidence" }
	operator := func(runID string) *httptest.ResponseRecorder {
		return serveMux(t, f.s, httptest.NewRequest(http.MethodGet, path(runID), nil))
	}
	agent := func(intentID, runID string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path(runID), nil)
		req = req.WithContext(WithIdentity(req.Context(), collab.Identity{
			ProjectID: "p1", IntentID: intentID, ParticipantID: collab.ParticipantID(intentID),
		}))
		rec := httptest.NewRecorder()
		f.s.AgentHandler().ServeHTTP(rec, req)
		return rec
	}
	reviewer := func(runID string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path(runID), nil)
		req = req.WithContext(WithReviewerSurface(req.Context()))
		rec := httptest.NewRecorder()
		f.s.AgentHandler().ServeHTTP(rec, req)
		return rec
	}

	if rec := operator(f.run.ID); rec.Code != http.StatusOK {
		t.Fatalf("operator own run = %d %s", rec.Code, rec.Body.String())
	}
	if rec := operator(otherRun.ID); rec.Code != http.StatusOK {
		t.Fatalf("operator other run = %d %s", rec.Code, rec.Body.String())
	}
	if rec := operator(supportRun.ID); rec.Code != http.StatusOK {
		t.Fatalf("operator support run = %d %s", rec.Code, rec.Body.String())
	}
	if rec := agent(f.in.ID, f.run.ID); rec.Code != http.StatusOK {
		t.Fatalf("agent own intent = %d %s", rec.Code, rec.Body.String())
	}
	if rec := agent(f.in.ID, otherRun.ID); rec.Code != http.StatusForbidden {
		t.Fatalf("agent other intent = %d %s, want 403", rec.Code, rec.Body.String())
	}
	if rec := agent(f.in.ID, supportRun.ID); rec.Code != http.StatusNotFound {
		t.Fatalf("agent support run = %d %s, want 404", rec.Code, rec.Body.String())
	}
	if rec := reviewer(f.run.ID); rec.Code != http.StatusOK {
		t.Fatalf("reviewer normal run = %d %s", rec.Code, rec.Body.String())
	}
	if rec := reviewer(supportRun.ID); rec.Code != http.StatusNotFound {
		t.Fatalf("reviewer support run = %d %s, want 404", rec.Code, rec.Body.String())
	}
	if rec := operator("r_missing"); rec.Code != http.StatusNotFound {
		t.Fatalf("missing run = %d %s, want 404", rec.Code, rec.Body.String())
	}
	if rec := operator("bad.id"); rec.Code != http.StatusNotFound {
		t.Fatalf("non-plain run id = %d %s, want 404", rec.Code, rec.Body.String())
	}
	if rec := serveMux(t, f.s, httptest.NewRequest(http.MethodPost, path(f.run.ID), nil)); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST auto-evidence = %d %s, want 405 (the route is read-only)", rec.Code, rec.Body.String())
	}

	if err := os.Remove(filepath.Join(f.s.DataDir, "runs", f.run.ID+".auto-evidence.jsonl")); err != nil {
		t.Fatal(err)
	}
	rec := operator(f.run.ID)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("deleted manifest = %d %s, want 404", rec.Code, rec.Body.String())
	}
	var missing struct {
		Error   string                     `json:"error"`
		Summary *model.AutoEvidenceOutcome `json:"summary"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &missing); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(missing.Error, "没有自动证据清单") || missing.Summary == nil || missing.Summary.EffectiveLimit != 2 {
		t.Fatalf("missing manifest payload = %+v", missing)
	}
}

func TestRunAutoEvidenceMissingManifestNamesWriteFailure(t *testing.T) {
	f := newAutoEvidenceAPIFixture(t, 1, nil)
	f.write(t, "a.txt", "a-body-UNIQUE")
	if err := os.WriteFile(filepath.Join(f.s.DataDir, "runs"), []byte("block the runs directory"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := f.settle(t, f.run, f.work)
	if out.AutoEvidence == nil || out.AutoEvidence.ManifestError == "" {
		t.Fatalf("settle did not record the manifest write failure: %+v", out.AutoEvidence)
	}
	rec := serveMux(t, f.s, httptest.NewRequest(http.MethodGet, "/api/runs/"+f.run.ID+"/auto-evidence", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("missing manifest = %d %s, want 404", rec.Code, rec.Body.String())
	}
	var payload struct {
		Error   string                     `json:"error"`
		Summary *model.AutoEvidenceOutcome `json:"summary"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(payload.Error, "写入失败") || payload.Summary == nil || payload.Summary.ManifestError == "" {
		t.Fatalf("404 payload does not carry the manifest write failure: %s", rec.Body.String())
	}
}

func TestRunAutoEvidenceReviewerSurfaceNeedsNoIdentity(t *testing.T) {
	f := newAutoEvidenceAPIFixture(t, 1, nil)
	f.write(t, "a.txt", "a-body-UNIQUE")
	if out := f.settle(t, f.run, f.work); out.AutoEvidence == nil || out.AutoEvidence.Manifest == "" {
		t.Fatalf("settle = %+v", out.AutoEvidence)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/runs/"+f.run.ID+"/auto-evidence", nil)
	req = req.WithContext(WithReviewerSurface(context.Background()))
	rec := httptest.NewRecorder()
	f.s.AgentHandler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("reviewer read = %d %s, want 200", rec.Code, rec.Body.String())
	}
}

func autoEvidenceIntPtr(v int) *int { return &v }
