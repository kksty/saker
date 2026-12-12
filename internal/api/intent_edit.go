package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/kksty/saker/internal/store"
)

// editIntentRequest is a patch, not a replacement: only the fields present are
// written. Version is the edit_version the caller read; it is required so a
// stale editor cannot silently overwrite a newer text (the same CAS rule the
// context editor uses).
type editIntentRequest struct {
	Version     *uint64 `json:"version"`
	Title       *string `json:"title"`
	Description *string `json:"description"`
	SideEffects *string `json:"side_effects"`
	Invariants  *string `json:"invariants"`
	Eval        *string `json:"eval"`
	EvalRounds  *string `json:"eval_rounds"`
}

// editIntent changes a direction's plan text before it is dispatched. It is
// intentionally not a general intent editor: hard premises, references, status
// and run history stay out. A direction that already has a run keeps the text
// that run was dispatched with, recoverable from its archived brief; live
// changes go through say/steer instead.
func (s *Server) editIntent(w http.ResponseWriter, r *http.Request) {
	var req editIntentRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "意图编辑请求不是有效 JSON")
		return
	}
	if req.Version == nil {
		writeErr(w, http.StatusBadRequest, "缺少 version：请先 GET 意图，带上读到的 edit_version（可改 title / description / side_effects / invariants / eval / eval_rounds）")
		return
	}
	if req.Title == nil && req.Description == nil && req.SideEffects == nil && req.Invariants == nil &&
		req.Eval == nil && req.EvalRounds == nil {
		writeErr(w, http.StatusBadRequest, "没有可修改的字段（title / description / side_effects / invariants / eval / eval_rounds）")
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
	if req.SideEffects != nil {
		declared, ok := checkDeclaration(*req.SideEffects)
		if !ok {
			writeErr(w, http.StatusBadRequest, fmt.Sprintf("side_effects 超过 %d 个字符：只写这一步会改动的外部状态，一两行说完", maxDeclarationRunes))
			return
		}
		req.SideEffects = &declared
	}
	if req.Invariants != nil {
		declared, ok := checkDeclaration(*req.Invariants)
		if !ok {
			writeErr(w, http.StatusBadRequest, fmt.Sprintf("invariants 超过 %d 个字符：只写这一步依赖不变的前提，一两行说完", maxDeclarationRunes))
			return
		}
		req.Invariants = &declared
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

	// senderOf resolves a participant identity first, so an executor editing a
	// peer's plan text is recorded as itself; the console stays operator and the
	// commander's project-face write stays the commander.
	in, err := s.Store.EditIntentPlan(r.PathValue("id"), *req.Version, senderOf(r), store.IntentPlanEdit{
		Title:       req.Title,
		Description: req.Description,
		SideEffects: req.SideEffects,
		Invariants:  req.Invariants,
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

	fields := make([]string, 0, 6)
	if req.Title != nil {
		fields = append(fields, "标题")
	}
	if req.Description != nil {
		fields = append(fields, "说明")
	}
	if req.SideEffects != nil {
		fields = append(fields, "会改")
	}
	if req.Invariants != nil {
		fields = append(fields, "依赖不变")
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
