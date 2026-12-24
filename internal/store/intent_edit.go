package store

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/kksty/saker/internal/model"
)

var (
	ErrIntentEditNotFound = errors.New("意图不存在")
	ErrIntentNotEditable  = errors.New("意图已有运行记录，计划正文不能再改")
	ErrIntentEditConflict = errors.New("意图计划正文版本已变化")
	ErrIntentEditInvalid  = errors.New("意图计划正文无效")
)

type IntentPlanEdit struct {
	Title       *string
	Description *string
	Eval        *string
	EvalRounds  *string
}

func (s *Store) EditIntentPlan(id string, expected uint64, by string, edit IntentPlanEdit) (model.Intent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	in, ok := s.intentLocked(id)
	if !ok {
		return model.Intent{}, ErrIntentEditNotFound
	}
	if in.Status != model.StatusPending || in.RunID != "" || in.Attempts != 0 {
		reason := "当前状态 " + in.Status + "；只允许尚未派发的 pending 意图"
		if in.Status == model.StatusPending {
			reason = "已有运行记录；只允许尚未派发的意图"
		}
		return detachIntent(*in), fmt.Errorf("%w：%s", ErrIntentNotEditable, reason)
	}
	if in.EditVersion != expected {
		return detachIntent(*in), fmt.Errorf("%w：当前 v%d（请求 v%d）", ErrIntentEditConflict, in.EditVersion, expected)
	}
	if edit.Title != nil {
		title := strings.TrimSpace(*edit.Title)
		if title == "" {
			return detachIntent(*in), fmt.Errorf("%w：标题不能为空", ErrIntentEditInvalid)
		}
		in.Title = title
	}
	if edit.Description != nil {
		in.Description = strings.TrimSpace(*edit.Description)
	}
	if edit.Eval != nil {
		in.Eval = strings.TrimSpace(*edit.Eval)
	}
	if edit.EvalRounds != nil {
		in.EvalRounds = strings.TrimSpace(*edit.EvalRounds)
	}
	in.EditVersion++
	in.EditedBy = by
	in.UpdatedAt = time.Now()
	if err := s.flush("intent"); err != nil {
		return model.Intent{}, err
	}
	return detachIntent(*in), nil
}
