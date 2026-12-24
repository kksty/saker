package api

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

func (s *Server) setGoalCoverage(w http.ResponseWriter, r *http.Request) {
	var req struct {
		model.GoalCoverage
		CoverageManifest  json.RawMessage `json:"coverage_manifest"`
		OperatorMessageID string          `json:"operator_message_id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	if _, _, ok := s.authorizeGoalDefinition(w, r, req.OperatorMessageID); !ok {
		return
	}
	if len(req.CoverageManifest) > 0 {
		writeErr(w, http.StatusBadRequest, "coverage_manifest 不在这里写：清单随目标定义保存，用 POST /api/goals/{id}/update 提交")
		return
	}
	scope, err := store.NormalizeGoalCoverage(&req.GoalCoverage)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	g, err := s.Store.SetGoalCoverageScopeBy(r.PathValue("id"), scope, documentAuthor(r))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.recordAction("goal_coverage", g.ID, coverageActionText(g.CoverageScope))
	writeJSON(w, http.StatusOK, g)
}

func coverageActionText(scope *model.GoalCoverage) string {
	if scope == nil {
		return "清除覆盖范围"
	}
	return "覆盖范围：主机 " + strconv.Itoa(len(scope.Hosts)) +
		"，前缀 " + strconv.Itoa(len(scope.PathPrefixes)) +
		"，条件 " + strconv.Itoa(len(scope.Conditions)) +
		"，豁免 " + strconv.Itoa(len(scope.Waivers))
}
