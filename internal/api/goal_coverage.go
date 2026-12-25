package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

type goalCoverageResponse struct {
	model.Goal
	Revision uint64 `json:"revision"`
	Changed  bool   `json:"changed"`
}

func (s *Server) setGoalCoverage(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"code": "goal_invalid", "error": "目标 id 不能为空"})
		return
	}
	var req struct {
		CoverageScope     json.RawMessage `json:"coverage_scope"`
		CoverageManifest  json.RawMessage `json:"coverage_manifest"`
		Revision          *uint64         `json:"revision"`
		OperatorMessageID string          `json:"operator_message_id"`
		Hosts             json.RawMessage `json:"hosts"`
		PathPrefixes      json.RawMessage `json:"path_prefixes"`
		Conditions        json.RawMessage `json:"conditions"`
		Waivers           json.RawMessage `json:"waivers"`
	}
	if !decodeOptionalJSON(w, http.MaxBytesReader(w, r.Body, 64<<10), &req) {
		return
	}
	if len(req.Hosts) > 0 || len(req.PathPrefixes) > 0 || len(req.Conditions) > 0 || len(req.Waivers) > 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"code":  "coverage_scope_shape",
			"error": "coverage 范围字段已收进 coverage_scope 对象：请提交 coverage_scope（省略沿用、null 清除、对象替换）",
		})
		return
	}
	ref, run, ok := s.authorizeGoalDefinition(w, r, req.OperatorMessageID)
	if !ok {
		return
	}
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
	if req.Revision == nil {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":   "目标编辑必须带修订号：刷新当前版再改",
			"code":    "document_conflict",
			"current": map[string]any{"revision": s.Store.GoalRevision(id)},
		})
		return
	}
	scope, scopeSet, err := decodeGoalCoverage(req.CoverageScope)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if scopeSet {
		scope, err = store.NormalizeGoalCoverage(scope)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	manifest, manifestSet, err := decodeGoalManifest(req.CoverageManifest)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if manifestSet {
		manifest, err = store.NormalizeCoverageManifest(manifest)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	g, revision, err := s.Store.SaveGoalCoverage(*req.Revision, id, scope, scopeSet, manifest, manifestSet, ref, run, documentAuthor(r))
	if err != nil {
		if errors.Is(err, store.ErrDocumentConflict) {
			writeJSON(w, http.StatusConflict, map[string]any{
				"error":   "目标已被改过：刷新当前版再改",
				"code":    "document_conflict",
				"current": map[string]any{"revision": s.Store.GoalRevision(id)},
			})
			return
		}
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	changed := revision != *req.Revision
	if changed {
		s.recordAction("goal_coverage", g.ID, coverageActionText(g.CoverageScope, g.CoverageManifest, scopeSet, manifestSet))
		s.wakeAfterOperatorWrite(r, "goal")
	}
	writeJSON(w, http.StatusOK, goalCoverageResponse{Goal: g, Revision: revision, Changed: changed})
}

func decodeGoalCoverage(raw json.RawMessage) (*model.GoalCoverage, bool, error) {
	if len(raw) == 0 {
		return nil, false, nil
	}
	if strings.TrimSpace(string(raw)) == "null" {
		return nil, true, nil
	}
	var scope model.GoalCoverage
	if err := json.Unmarshal(raw, &scope); err != nil {
		return nil, false, fmt.Errorf("coverage_scope 解析失败：%v", err)
	}
	return &scope, true, nil
}

func decodeGoalManifest(raw json.RawMessage) (*model.CoverageManifest, bool, error) {
	if len(raw) == 0 {
		return nil, false, nil
	}
	if strings.TrimSpace(string(raw)) == "null" {
		return nil, true, nil
	}
	var manifest model.CoverageManifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return nil, false, fmt.Errorf("coverage_manifest 解析失败：%v", err)
	}
	return &manifest, true, nil
}

func coverageActionText(scope *model.GoalCoverage, manifest *model.CoverageManifest, scopeSet, manifestSet bool) string {
	parts := make([]string, 0, 2)
	if scopeSet {
		if scope == nil {
			parts = append(parts, "清除覆盖范围")
		} else {
			parts = append(parts, "覆盖范围：主机 "+strconv.Itoa(len(scope.Hosts))+
				"，前缀 "+strconv.Itoa(len(scope.PathPrefixes))+
				"，条件 "+strconv.Itoa(len(scope.Conditions))+
				"，豁免 "+strconv.Itoa(len(scope.Waivers)))
		}
	}
	if manifestSet {
		if manifest == nil {
			parts = append(parts, "清除验收清单")
		} else {
			parts = append(parts, "验收清单："+manifest.Mode+"，成员 "+strconv.Itoa(len(manifest.Members))+" 项")
		}
	}
	if len(parts) == 0 {
		return "验收范围未变"
	}
	return strings.Join(parts, "；")
}
