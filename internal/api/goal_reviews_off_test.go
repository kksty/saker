package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
)

func reviewsOffGoalFixture(t *testing.T, _ bool, withdrawn bool) (*Server, *http.ServeMux, *model.Goal) {
	t.Helper()
	s, _, st := newCommanderServer(t)
	s.Project = nil
	mux := http.NewServeMux()
	s.Register(mux)

	ev := addEvidenceFile(t, st, s.CaseRoot, "in_1/p.txt", "p.txt", "text/plain", []byte("proof"))
	f, err := st.AddFact(model.Fact{Kind: "vuln", Title: "未复核结论", EvidenceIDs: []string{ev.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if withdrawn {
		if _, err := st.WithdrawFact(f.ID, "operator", "", "撤回"); err != nil {
			t.Fatal(err)
		}
	}
	g, err := st.AddGoal(model.Goal{Statement: "未复核模式"})
	if err != nil {
		t.Fatal(err)
	}
	return s, mux, &g
}

func TestCommanderCompletesGoalWithUnreviewedFacts(t *testing.T) {
	s, mux, g := reviewsOffGoalFixture(t, true, false)
	run, err := s.Store.AddRun(model.Run{Purpose: "commander", Node: "local"})
	if err != nil {
		t.Fatal(err)
	}
	body := `{"from":["` + goalFactID(t, s) + `"],"note":"证据覆盖目标，复核关闭"}`
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, commanderStampRequest(http.MethodPost, "/api/goals/"+g.ID+"/complete", body, run.ID))
	if rec.Code != http.StatusOK {
		t.Fatalf("commander complete with reviews off = %d %s", rec.Code, rec.Body.String())
	}
	stamped := goalByIDFromStore(t, s, g.ID)
	if !stamped.Met || stamped.MetByRun != run.ID {
		t.Fatalf("stamp provenance = %+v", stamped)
	}
}

func TestWithdrawnFactStillBlocksCompletion(t *testing.T) {
	s, mux, g := reviewsOffGoalFixture(t, true, true)
	run, err := s.Store.AddRun(model.Run{Purpose: "commander", Node: "local"})
	if err != nil {
		t.Fatal(err)
	}
	body := `{"from":["` + goalFactID(t, s) + `"],"note":"撤回后仍想盖章"}`
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, commanderStampRequest(http.MethodPost, "/api/goals/"+g.ID+"/complete", body, run.ID))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("withdrawn fact complete = %d %s", rec.Code, rec.Body.String())
	}
	if goalByIDFromStore(t, s, g.ID).Met {
		t.Fatal("withdrawn fact closed the goal")
	}
}

func TestOperatorManualMetWorksWithUnreviewedFacts(t *testing.T) {
	s, mux, g := reviewsOffGoalFixture(t, true, false)
	body := `{"evidence_id":"` + goalEvidenceID(t, s, g.ID) + `","note":"操作员核对原始响应后确认"}`
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/goals/"+g.ID+"/met", strings.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("operator met with reviews off = %d %s", rec.Code, rec.Body.String())
	}
	stamped := goalByIDFromStore(t, s, g.ID)
	if !stamped.Met || stamped.MetByRun != "" {
		t.Fatalf("operator stamp provenance = %+v", stamped)
	}
}

func TestCompletionStillRefusesUnsupportableFacts(t *testing.T) {
	s, p := newBindingServer(t)
	st := p.Store
	ev := addEvidenceFile(t, st, s.CaseRoot, "in_1/p.txt", "p.txt", "text/plain", []byte("proof"))
	run, err := st.AddRun(model.Run{Purpose: "commander", Node: "local"})
	if err != nil {
		t.Fatal(err)
	}

	withdrawn, err := st.AddFact(model.Fact{Kind: "vuln", Title: "被撤回的结论", EvidenceIDs: []string{ev.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.WithdrawFact(withdrawn.ID, "operator", "", "撤回"); err != nil {
		t.Fatal(err)
	}
	note, err := st.AddFact(model.Fact{Kind: "note", Title: "一段线索", EvidenceIDs: []string{ev.ID}})
	if err != nil {
		t.Fatal(err)
	}
	bare, err := st.AddFact(model.Fact{Kind: "vuln", Title: "没有证据的结论"})
	if err != nil {
		t.Fatal(err)
	}
	tampered, err := st.AddFact(model.Fact{Kind: "vuln", Title: "原件被改过的结论", EvidenceIDs: []string{ev.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.CaseRoot, "in_1", "p.txt"), []byte("rewritten"), 0o644); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		from []string
	}{
		{"withdrawn fact", []string{withdrawn.ID}},
		{"note fact", []string{note.ID}},
		{"fact without evidence", []string{bare.ID}},
		{"fact with a broken original", []string{tampered.ID}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			g, err := st.AddGoal(model.Goal{Statement: "目标：" + tc.name})
			if err != nil {
				t.Fatal(err)
			}
			body, _ := json.Marshal(map[string]any{"from": tc.from, "note": "证据覆盖目标"})
			rec := httptest.NewRecorder()
			mux2 := http.NewServeMux()
			s.Register(mux2)
			mux2.ServeHTTP(rec, commanderStampRequest(http.MethodPost, "/api/goals/"+g.ID+"/complete", string(body), run.ID))
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("%s complete = %d %s, want 400", tc.name, rec.Code, rec.Body.String())
			}
			if goalByIDFromStore(t, s, g.ID).Met {
				t.Fatalf("%s closed the goal", tc.name)
			}
		})
	}
}

func TestGoalCompletionChecksSourceAndArtifactEquallyAndKeepsNotesIneligible(t *testing.T) {
	s, p := newBindingServer(t)
	st := p.Store
	mux := http.NewServeMux()
	s.Register(mux)
	ev := addEvidenceFile(t, st, s.CaseRoot, "in_1/sample.go", "sample.go", "text/plain", []byte("package sample\nconst Limit = 3\n"))
	run, err := st.AddRun(model.Run{Purpose: "commander", Node: "local"})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		kind                        string
		want                        int
		missing, withdrawn, altered bool
	}{
		{"source", 200, false, false, false}, {"artifact", 200, false, false, false}, {"note", 400, false, false, false},
		{"source", 400, true, false, false}, {"source", 400, false, true, false}, {"source", 400, false, false, true},
	} {
		f := model.Fact{Kind: tc.kind, Title: "Limit 常量为 3"}
		if !tc.missing {
			f.EvidenceIDs = []string{ev.ID}
		}
		f, err := st.AddFact(f)
		if err != nil {
			t.Fatal(err)
		}
		if tc.withdrawn {
			if _, err := st.WithdrawFact(f.ID, "operator", "", "撤回"); err != nil {
				t.Fatal(err)
			}
		}
		if tc.altered {
			if err := os.WriteFile(filepath.Join(s.CaseRoot, "in_1", "sample.go"), []byte("changed"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		g, err := st.AddGoal(model.Goal{Statement: "确认源码中的 Limit 常量"})
		if err != nil {
			t.Fatal(err)
		}
		body, _ := json.Marshal(map[string]any{"from": []string{f.ID}, "note": "原件声明了常量值"})
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, commanderStampRequest(http.MethodPost, "/api/goals/"+g.ID+"/complete", string(body), run.ID))
		if rec.Code != tc.want {
			t.Fatalf("%+v: %d %s", tc, rec.Code, rec.Body.String())
		}
	}
}
