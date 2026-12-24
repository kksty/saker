package api

import (
	"net/http"
	"strings"
	"time"
)

func (s *Server) authorizeCommanderDeadline(w http.ResponseWriter, r *http.Request) (string, bool) {
	if !harnessSession(r) {
		return "", true
	}
	if !commanderClaim(r) {
		writeErr(w, http.StatusForbidden, "截止时间由指挥官轮次或操作员设置")
		return "", false
	}
	run, live := s.liveCommanderRun()
	if !live {
		writeErr(w, http.StatusConflict, "没有进行中的指挥官轮次：截止时间只能由发起请求的那一轮设置")
		return "", false
	}
	return run.ID, true
}

func writeCommanderDeadline(w http.ResponseWriter, s *Server) {
	deadline, ok := s.Store.CommanderDeadline()
	if !ok {
		writeJSON(w, http.StatusOK, map[string]any{"deadline": nil})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deadline": deadline})
}

func (s *Server) getCommanderDeadline(w http.ResponseWriter, r *http.Request) {
	writeCommanderDeadline(w, s)
}

func (s *Server) setCommanderDeadline(w http.ResponseWriter, r *http.Request) {
	runID, ok := s.authorizeCommanderDeadline(w, r)
	if !ok {
		return
	}
	var req struct {
		DueAt string `json:"due_at"`
		Note  string `json:"note"`
	}
	if !decodeOptionalJSON(w, http.MaxBytesReader(w, r.Body, 4096), &req) {
		return
	}
	due, err := time.Parse(time.RFC3339, strings.TrimSpace(req.DueAt))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "due_at 必须是带时区的 RFC3339 时间，例如 2026-11-30T18:45:00+08:00")
		return
	}
	if err := s.Store.SetCommanderDeadline(due, req.Note, runID); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	text := "截止 " + due.Format(time.RFC3339)
	if note := strings.TrimSpace(req.Note); note != "" {
		text += "：" + note
	}
	s.recordActionFor(runID, "commander_deadline", "", text)
	s.rescheduleDecider()
	writeCommanderDeadline(w, s)
}

func (s *Server) clearCommanderDeadline(w http.ResponseWriter, r *http.Request) {
	runID, ok := s.authorizeCommanderDeadline(w, r)
	if !ok {
		return
	}
	if err := s.Store.ClearCommanderDeadline(); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.recordActionFor(runID, "commander_deadline_clear", "", "清除指挥官截止时间")
	s.rescheduleDecider()
	writeCommanderDeadline(w, s)
}

func (s *Server) rescheduleDecider() {
	if s.Decider != nil {
		s.Decider.Reschedule()
	}
}
