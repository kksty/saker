package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/model"
)

func TestDirectiveHeadingAndFocusFollowTheCallingActor(t *testing.T) {
	for _, tc := range []struct {
		name        string
		actor       string
		heading     string
		focused     bool
		criteriaTab string
	}{
		{
			name:        "operator",
			actor:       collab.OperatorID,
			heading:     "## 操作员最新指令",
			focused:     true,
			criteriaTab: "本轮操作员最新指令",
		},
		{
			name:        "commander",
			actor:       collab.CommanderID,
			heading:     "## 指挥官续跑说明（不是操作员指令）",
			criteriaTab: "本轮指挥官续跑说明（不是操作员指令）",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, p := newBindingServer(t)
			if err := p.SetNodeBinding([]string{"local"}, "local"); err != nil {
				t.Fatal(err)
			}
			s.LocalNode = "local"
			s.Timeout = 0
			ex := &capturedExec{}
			s.Exec = ex
			in, err := p.Store.CreateIntent(model.Intent{
				Title:       "核对管理员入口",
				Description: "只读验证入口并说明来源",
				Eval:        "给出可复核的成功响应",
			})
			if err != nil {
				t.Fatal(err)
			}
			runID, err := s.startRunWithLead(in.ID, "seed", "先核对当前状况", tc.actor, tc.actor, "", false, true)
			if err != nil {
				t.Fatal(err)
			}
			waitRun(t, p, runID)

			ex.mu.Lock()
			req := ex.req
			ex.mu.Unlock()
			if !strings.Contains(req.Prompt, tc.heading) {
				t.Fatalf("prompt does not carry the %s heading %q:\n%s", tc.name, tc.heading, req.Prompt)
			}
			other := "## 操作员最新指令"
			if tc.actor == collab.OperatorID {
				other = "## 指挥官续跑说明（不是操作员指令）"
			}
			if strings.Contains(req.Prompt, other) {
				t.Fatalf("prompt labels the directive with both actors:\n%s", req.Prompt)
			}
			if focused := strings.Contains(req.Prompt, "本轮由操作员的直接指令主导"); focused != tc.focused {
				t.Fatalf("focused brief = %v, want %v for %s", focused, tc.focused, tc.name)
			}
			for _, want := range []string{in.Eval, in.Description, "先核对当前状况", tc.criteriaTab} {
				if !strings.Contains(req.Eval, want) {
					t.Fatalf("evaluator criteria missing %q:\n%s", want, req.Eval)
				}
			}
			run, ok := p.Store.GetRun(runID)
			if !ok || run.DispatchedBy != tc.actor {
				t.Fatalf("run.dispatched_by = %q, want %q", run.DispatchedBy, tc.actor)
			}
		})
	}
}

func TestExecutorDispatchShowsExecutorAsTheSourceNotTheIntentCreator(t *testing.T) {
	f := newAgentFixture(t)
	s, p, source := f.srv, f.p, f.srcID
	ex := &capturedExec{}
	s.Exec = ex
	if err := p.SetNodeBinding([]string{"local"}, "local"); err != nil {
		t.Fatal(err)
	}
	s.LocalNode = "local"
	in, err := p.Store.CreateIntent(model.Intent{
		Title:       "等待同伴接手的入口验证",
		CreatedBy:   collab.CommanderID,
		Description: "由执行者领取后验证",
		Eval:        "拿到可复核响应",
	})
	if err != nil {
		t.Fatal(err)
	}
	rec := participantCall(t, s, source, http.MethodPost, "/api/intents/"+in.ID+"/run", nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("dispatch: %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		RunID string `json:"run_id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	waitRun(t, p, out.RunID)
	run, ok := p.Store.GetRun(out.RunID)
	want := source.ParticipantID
	if !ok || run.DispatchedBy != want {
		t.Fatalf("run.dispatched_by = %q, want %q", run.DispatchedBy, want)
	}
	ex.mu.Lock()
	prompt := ex.req.Prompt
	ex.mu.Unlock()
	if !strings.Contains(prompt, "【任务来源：同项目执行者 "+want+" 派发】") {
		t.Fatalf("executor-dispatched prompt still points at the creator:\n%s", prompt)
	}
	if strings.Contains(prompt, "【任务来源：指挥官") {
		t.Fatalf("executor-dispatched prompt claims the commander dispatched it:\n%s", prompt)
	}
}
