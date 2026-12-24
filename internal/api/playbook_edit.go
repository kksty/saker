package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/kksty/saker/internal/store"
)

type editPlaybookRequest struct {
	UpdatedAt   *time.Time `json:"updated_at"`
	When        *string    `json:"when"`
	Doc         *string    `json:"doc"`
	Tags        *[]string  `json:"tags"`
	Outcome     *string    `json:"outcome"`
	FromFactIDs *[]string  `json:"from_fact_ids"`
}

func (s *Server) editPlaybook(w http.ResponseWriter, r *http.Request) {
	var req editPlaybookRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "打法编辑请求不是有效 JSON")
		return
	}
	if req.UpdatedAt == nil {
		writeErr(w, http.StatusBadRequest, "缺少 updated_at：请先 GET 打法，带上读到的 updated_at")
		return
	}
	c := s.caller(r)
	out, err := s.Store.EditPlaybook(r.PathValue("id"), *req.UpdatedAt, senderOf(r), store.PlaybookEdit{
		When: req.When, Doc: req.Doc, Tags: req.Tags, Outcome: req.Outcome, FromFactIDs: req.FromFactIDs,
	})
	if err != nil {
		writePlaybookCurationError(w, r.PathValue("id"), err)
		return
	}
	fields := make([]string, 0, 4)
	if req.When != nil {
		fields = append(fields, "适用条件")
	}
	if req.Doc != nil {
		fields = append(fields, "正文")
	}
	if req.Tags != nil {
		fields = append(fields, "标签")
	}
	if req.Outcome != nil {
		fields = append(fields, "结果")
	}
	var text string
	switch {
	case len(fields) == 0 && req.FromFactIDs != nil:
		text = "按引用的来源事实重新确认"
	case req.FromFactIDs != nil:
		text = "改写正文（" + strings.Join(fields, "、") + "）并引用依据重新确认"
	default:
		text = "改写正文（" + strings.Join(fields, "、") + "）"
	}
	if c.agent {
		s.recordActionFor(c.runID, "playbook_edit", out.ID, text)
	} else {
		s.recordAction("playbook_edit", out.ID, text)
	}
	writeJSON(w, http.StatusOK, out)
}

func writePlaybookCurationError(w http.ResponseWriter, id string, err error) {
	switch {
	case errors.Is(err, os.ErrNotExist):
		writeErr(w, http.StatusNotFound, "打法不存在："+id)
	case errors.Is(err, store.ErrPlaybookChanged):
		writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "code": "playbook_changed"})
	case errors.Is(err, store.ErrPlaybookEditInvalid):
		writeErr(w, http.StatusBadRequest, err.Error())
	default:
		writeErr(w, http.StatusInternalServerError, fmt.Sprintf("保存打法失败：%v", err))
	}
}
