package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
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

func (s *Server) goalByID(id string) model.Goal {
	for _, g := range s.Store.Goals() {
		if g.ID == id {
			return g
		}
	}
	return model.Goal{ID: id}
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

func (s *Server) updateGoal(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Statement         string          `json:"statement"`
		Start             string          `json:"start"`
		CoverageManifest  json.RawMessage `json:"coverage_manifest"`
		OperatorMessageID string          `json:"operator_message_id"`
		Revision          *uint64         `json:"revision"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, 400, "invalid json")
		return
	}
	ref, run, ok := s.authorizeGoalDefinition(w, r, req.OperatorMessageID)
	if !ok {
		return
	}
	id := r.PathValue("id")
	if req.Revision == nil {
		current := s.Store.GoalRevision(id)
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":   "目标编辑必须带修订号：刷新看当前版再改",
			"code":    "document_conflict",
			"current": map[string]any{"revision": current},
		})
		return
	}
	existing := s.goalByID(id)
	statement := strings.TrimSpace(req.Statement)
	if statement == "" {
		statement = existing.Statement
	}
	if statement != existing.Statement || strings.TrimSpace(req.Start) != existing.Start {
		writeJSON(w, http.StatusGone, map[string]any{
			"error": "目标说明与起点已合并到任务文档：请在 PUT /api/documents/task 修改；此接口只保留验收覆盖清单更新",
			"code":  "goal_definition_retired",
		})
		return
	}
	manifest, manifestSet, err := decodeCoverageManifest(req.CoverageManifest)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	doc, err := s.Store.SaveGoalDocumentWithManifest(*req.Revision, id, existing.Statement, existing.Start, ref, run, documentAuthor(r), manifest, manifestSet)
	if err != nil {
		if errors.Is(err, store.ErrDocumentConflict) {
			current := s.Store.GoalRevision(id)
			writeJSON(w, http.StatusConflict, map[string]any{
				"error":   "目标已被改过：刷新看当前版再改",
				"code":    "document_conflict",
				"current": map[string]any{"revision": current},
			})
			return
		}
		writeErr(w, 409, err.Error())
		return
	}
	if doc.Revision != *req.Revision {
		s.wakeAfterOperatorWrite(r, "goal")
	}
	s.recordAction("goal_update", id, existing.Statement)
	writeJSON(w, 200, s.goalByID(id))
}

func decodeCoverageManifest(raw json.RawMessage) (*model.CoverageManifest, bool, error) {
	if len(raw) == 0 {
		return nil, false, nil
	}
	if strings.TrimSpace(string(raw)) == "null" {
		return nil, true, nil
	}
	var m model.CoverageManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, false, fmt.Errorf("coverage_manifest 解析失败：%v", err)
	}
	clean, err := store.NormalizeCoverageManifest(&m)
	if err != nil {
		return nil, false, err
	}
	return clean, true, nil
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
	g, err := s.Store.CloseGoal(r.PathValue("id"), req.Reason, ref, run)
	if err != nil {
		writeErr(w, 409, err.Error())
		return
	}
	s.recordAction("goal_close", g.ID, g.ClosedReason)
	s.wakeAfterOperatorWrite(r, "goal")
	writeJSON(w, 200, g)
}
