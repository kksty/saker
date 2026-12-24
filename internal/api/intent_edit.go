package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/kksty/saker/internal/store"
)

type editIntentRequest struct {
	Version     *uint64 `json:"version"`
	Title       *string `json:"title"`
	Description *string `json:"description"`
	Eval        *string `json:"eval"`
	EvalRounds  *string `json:"eval_rounds"`
}

func (s *Server) editIntent(w http.ResponseWriter, r *http.Request) {
	var req editIntentRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "意图编辑请求不是有效 JSON")
		return
	}
	if req.Version == nil {
		writeErr(w, http.StatusBadRequest, "缺少 version：请先 GET 意图，带上读到的 edit_version")
		return
	}
	if req.Title == nil && req.Description == nil && req.Eval == nil && req.EvalRounds == nil {
		writeErr(w, http.StatusBadRequest, "没有可修改的字段（title / description / eval / eval_rounds）")
		return
	}
	if req.Title != nil {
		title := strings.TrimSpace(*req.Title)
		if title == "" {
			writeErr(w, http.StatusBadRequest, "标题不能为空")
			return
		}
		req.Title = &title
	}
	if req.Description != nil {
		description := strings.TrimSpace(*req.Description)
		req.Description = &description
	}
	if req.Eval != nil {
		eval := strings.TrimSpace(*req.Eval)
		req.Eval = &eval
	}
	if req.EvalRounds != nil {
		rounds, ok := checkEvalRounds(*req.EvalRounds)
		if !ok {
			writeErr(w, http.StatusBadRequest, fmt.Sprintf("eval_rounds 超过 %d 个字符：它是给评估器的节奏口径，不是第二份说明", maxEvalRoundsRunes))
			return
		}
		req.EvalRounds = &rounds
	}

	in, err := s.Store.EditIntentPlan(r.PathValue("id"), *req.Version, actorOf(r), store.IntentPlanEdit{
		Title:       req.Title,
		Description: req.Description,
		Eval:        req.Eval,
		EvalRounds:  req.EvalRounds,
	})
	if err != nil {
		switch {
		case errors.Is(err, store.ErrIntentEditNotFound):
			writeErr(w, http.StatusNotFound, "intent not found")
		case errors.Is(err, store.ErrIntentEditInvalid):
			writeErr(w, http.StatusBadRequest, err.Error())
		case errors.Is(err, store.ErrIntentNotEditable):
			writeJSON(w, http.StatusConflict, map[string]any{
				"error": err.Error(), "code": "intent_not_editable", "intent": in,
			})
		case errors.Is(err, store.ErrIntentEditConflict):
			writeJSON(w, http.StatusConflict, map[string]any{
				"error": err.Error(), "code": "intent_edit_conflict", "intent": in,
			})
		default:
			writeErr(w, http.StatusInternalServerError, err.Error())
		}
		return
	}

	fields := make([]string, 0, 4)
	if req.Title != nil {
		fields = append(fields, "标题")
	}
	if req.Description != nil {
		fields = append(fields, "说明")
	}
	if req.Eval != nil {
		fields = append(fields, "验收标准")
	}
	if req.EvalRounds != nil {
		fields = append(fields, "评估节奏")
	}
	s.recordAction("intent_edit", in.ID, fmt.Sprintf("改%s（v%d）", strings.Join(fields, "、"), in.EditVersion))
	writeJSON(w, http.StatusOK, in)
}
