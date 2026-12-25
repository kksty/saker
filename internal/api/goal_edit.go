package api

import (
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/model"
)

func (s *Server) authorizeGoalDefinition(w http.ResponseWriter, r *http.Request, messageID string) (string, string, bool) {
	if !harnessSession(r) {
		return "", "", true
	}
	c := s.caller(r)
	run, live := s.Store.GetRun(c.runID)
	msg, exists := s.nativeMessageByID(strings.TrimSpace(messageID))
	if !c.agent || c.participant != collab.CommanderID || !live || run.Purpose != "commander" || run.Status != model.RunRunning || !exists || msg.From != collab.OperatorID || msg.To != collab.CommanderID || strings.TrimSpace(msg.Text) == "" {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "目标变更必须由操作员执行，或由当前指挥官引用操作员发给指挥官的明确指令 operator_message_id", "code": "goal_operator_only"})
		return "", "", false
	}
	return strings.TrimSpace(messageID), c.runID, true
}

func (s *Server) authorizeGoalWithdrawal(w http.ResponseWriter, r *http.Request, g model.Goal) bool {
	if !harnessSession(r) {
		return true
	}
	if strings.TrimSpace(g.MetByRun) == "" {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "这一版目标由操作员手工盖章：撤销必须由操作员执行",
			"code":  "goal_operator_only",
		})
		return false
	}
	c := s.caller(r)
	run, live := s.Store.GetRun(c.runID)
	if !c.agent || c.participant != collab.CommanderID || !live || run.Purpose != "commander" || run.Status != model.RunRunning {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"error": "撤销盖章只能由活着的指挥官轮次执行",
			"code":  "goal_operator_only",
		})
		return false
	}
	return true
}

func (s *Server) goalRevisions(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	known := false
	for _, g := range s.Store.Goals() {
		if g.ID == id {
			known = true
			break
		}
	}
	if !known {
		writeErr(w, http.StatusNotFound, "goal not found")
		return
	}
	rows := []goalRevisionRow{}
	for _, c := range s.Store.History("goal", id) {
		var g model.Goal
		if err := json.Unmarshal(c.Value, &g); err != nil {
			continue
		}
		author := g.UpdatedBy
		if g.Met {
			author = g.MetByRun
			if author == "" {
				author = "operator"
			}
		}
		rows = append(rows, goalRevisionRow{
			Revision:         c.Version,
			Statement:        g.Statement,
			UpdatedAt:        c.At,
			UpdatedBy:        author,
			CoverageManifest: g.CoverageManifest,
			CoverageReceipt:  g.Coverage,
		})
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].Revision > rows[j].Revision })
	writeJSON(w, http.StatusOK, map[string]any{"revisions": rows})
}

type goalRevisionRow struct {
	Revision         uint64                  `json:"revision"`
	Statement        string                  `json:"statement"`
	UpdatedAt        time.Time               `json:"updated_at"`
	UpdatedBy        string                  `json:"updated_by,omitempty"`
	CoverageManifest *model.CoverageManifest `json:"coverage_manifest,omitempty"`
	CoverageReceipt  *model.CoverageReceipt  `json:"coverage_receipt,omitempty"`
}

func (s *Server) closeGoal(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"code": "goal_invalid", "error": "目标 id 不能为空"})
		return
	}
	var req struct {
		Reason            string `json:"reason"`
		OperatorMessageID string `json:"operator_message_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, 400, "invalid json")
		return
	}
	ref, run, ok := s.authorizeGoalDefinition(w, r, req.OperatorMessageID)
	if !ok {
		return
	}
	g, err := s.Store.CloseGoal(id, req.Reason, ref, run)
	if err != nil {
		writeErr(w, 409, err.Error())
		return
	}
	s.recordAction("goal_close", g.ID, g.ClosedReason)
	s.wakeAfterOperatorWrite(r, "goal")
	writeJSON(w, 200, g)
}
