package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/kksty/saker/internal/evidence"
	"github.com/kksty/saker/internal/ledger"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func (s *Server) goalEvidenceProblem(factIDs []string) string {
	for _, id := range factIDs {
		f, ok := s.Store.FactByID(id)
		if !ok {
			return fmt.Sprintf("引用事实 %s 不存在", id)
		}
		if f.Unusable() {
			return fmt.Sprintf("引用事实 %s 已撤回，不能支持目标达成", id)
		}
		if !model.ReviewableKind(f.Kind) {
			return fmt.Sprintf("引用事实 %s 是线索（%s），不能支持目标达成", id, f.Kind)
		}
		if len(f.EvidenceIDs) == 0 {
			return fmt.Sprintf("引用事实 %s 没有证据，不能支持目标达成", id)
		}
		for _, eid := range f.EvidenceIDs {
			e, exists := s.Store.EvidenceByID(eid)
			if !exists || !store.EvidenceVerifiable(e) {
				return fmt.Sprintf("引用事实 %s 的原件 %s 不在账本里或没有保全摘要", id, eid)
			}
			if err := evidence.Verify(s.CaseRoot, e); err != nil {
				return fmt.Sprintf("引用事实 %s 的原件 %s 校验失败：%v", id, eid, err)
			}
		}
	}
	return ""
}

func (s *Server) completeGoal(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		From []string `json:"from"`
		Note string   `json:"note"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, 400, "invalid json: "+err.Error())
		return
	}
	if problem := s.goalEvidenceProblem(req.From); problem != "" {
		writeErr(w, 400, "目标依据未通过证据校验，请先核验："+problem)
		return
	}
	byRun := ""
	if who, ok := identityOf(r); ok {
		byRun = who.RunID
	}
	goalID := strings.TrimSpace(id)
	if goalID == "" {
		for _, goal := range s.Store.Goals() {
			if !goal.Met && !goal.Closed {
				goalID = goal.ID
				break
			}
		}
	}
	receipt := s.coverageReceipt(goalID, req.From)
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
