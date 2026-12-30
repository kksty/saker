package api

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/kksty/saker/internal/ledger"
	"github.com/kksty/saker/internal/model"
)

func (s *Server) completeGoal(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"code": "goal_invalid", "error": "目标 id 不能为空"})
		return
	}
	var req struct {
		From     []string            `json:"from"`
		Note     string              `json:"note"`
		Expected *acceptanceExpected `json:"expected"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, 400, "invalid json: "+err.Error())
		return
	}
	review := s.assessAcceptanceFacts(req.From)
	if req.Expected != nil {
		current := s.currentAcceptanceSnapshot(id, req.From)
		changes := acceptanceChanges(*req.Expected, current, review, referencedEvidenceIDs(s.Store.Snapshot(), current.From))
		if len(changes) > 0 {
			writeJSON(w, http.StatusConflict, map[string]any{
				"code":    "acceptance_changed",
				"error":   "验收依据在读取后发生变化，未盖章；请重新读取验收草稿并按当前材料判断",
				"goal_id": id,
				"changes": changes,
			})
			return
		}
	}
	if review.Problem != nil {
		problem := *review.Problem
		problem.Message = "目标依据未通过证据校验，请先核验：" + problem.Message
		writeMaterialProblem(w, &problem, review)
		return
	}
	byRun := ""
	if who, ok := identityOf(r); ok {
		byRun = who.RunID
	}
	receipt := s.coverageReceipt(id, req.From)
	g, err := ledger.CompleteGoalByRun(s.Store, id, req.From, req.Note, byRun, receipt)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	s.recordAction("complete", g.ID, g.Note)
	writeJSON(w, 200, g)
}

func (s *Server) nominatePlaybook(w http.ResponseWriter, r *http.Request) {
	var req model.Playbook
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, 400, "invalid json: "+err.Error())
		return
	}
	pb, changed, err := ledger.NominatePlaybook(s.Store, req)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	s.recordAction("playbook", pb.ID, pb.Title)
	writeJSON(w, 200, map[string]any{"playbook": pb, "changed": changed})
}
