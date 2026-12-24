package api

import (
	"net/http"
	"strings"
	"time"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/model"
)

type workerCaller struct {
	participant string
	intentID    string
	operator    bool
}

type workerView struct {
	IntentID        string     `json:"intent_id"`
	ParticipantID   string     `json:"participant_id"`
	Title           string     `json:"title"`
	Status          string     `json:"status"`
	CreatedBy       string     `json:"created_by_participant_id,omitempty"`
	Node            string     `json:"node,omitempty"`
	Profile         string     `json:"profile,omitempty"`
	ResolvedProfile string     `json:"resolved_profile,omitempty"`
	RunID           string     `json:"run_id,omitempty"`
	RunStatus       string     `json:"run_status,omitempty"`
	Model           string     `json:"model,omitempty"`
	Running         bool       `json:"running"`
	StoppedBy       string     `json:"stopped_by,omitempty"`
	StoppedReason   string     `json:"stopped_reason,omitempty"`
	ParkReason      string     `json:"park_reason,omitempty"`
	ParkedAt        *time.Time `json:"parked_at,omitempty"`
	LastEventKind   string     `json:"last_event_kind,omitempty"`
	LastEventText   string     `json:"last_event_text,omitempty"`
	LastEventAt     *time.Time `json:"last_event_at,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
	CanKill         bool       `json:"can_kill"`
}

func (s *Server) agentWorkers(w http.ResponseWriter, r *http.Request) {
	id, ok := identityOf(r)
	if !ok {
		writeErr(w, http.StatusUnauthorized, "缺少协作身份")
		return
	}
	s.workersRoster(w, workerCaller{
		participant: id.ParticipantID, intentID: id.IntentID,
	})
}

func (s *Server) workersRoster(w http.ResponseWriter, caller workerCaller) {
	latest := s.latestRuns()
	intents := s.Store.ListIntents()
	out := make([]workerView, 0, len(intents))
	for _, in := range intents {
		out = append(out, s.workerViewOf(in, latest[in.ID], caller))
	}
	writeJSON(w, http.StatusOK, map[string]any{"workers": out, "count": len(out)})
}

func (s *Server) workerViewOf(in model.Intent, run model.Run, caller workerCaller) workerView {
	runID := in.RunID
	if runID == "" && run.ID != "" {
		runID = run.ID
	}
	resolved := run.ResolvedProfile
	profile := in.Profile
	if profile == "" {
		profile = resolved
	}
	v := workerView{
		IntentID: in.ID, ParticipantID: collab.ParticipantID(in.ID),
		Title: in.Title, Status: in.Status,
		CreatedBy: in.CreatedBy,
		Node:      in.Node, Profile: profile, ResolvedProfile: resolved,
		RunID:         runID,
		CreatedAt:     in.CreatedAt,
		StoppedBy:     in.StoppedBy,
		StoppedReason: in.StoppedReason,
		ParkReason:    in.ParkReason, ParkedAt: in.ParkedAt,
		CanKill: s.canKillWorker(caller, in),
	}
	if run.ID != "" {
		v.RunStatus = run.Status
		v.Model = run.Model
		v.LastEventKind = run.LastEventKind
		v.LastEventText = run.LastEventText
		v.LastEventAt = run.LastEventAt
		v.Running = in.Status == model.StatusRunning && run.Status == model.RunRunning
	}
	return v
}

func (s *Server) canKillWorker(caller workerCaller, target model.Intent) bool {
	if model.Settled(target.Status) {
		return false
	}
	return caller.operator
}

func (s *Server) stoppedWorkerText(target model.Intent) string {
	who := target.StoppedBy
	switch who {
	case model.StopActorOperator:
		who = "操作员"
	case model.StopActorCommander:
		who = "指挥官"
	case model.StopActorWatchdog:
		who = "看门狗"
	case "":
		who = "未记录"
	}
	reason := strings.TrimSpace(target.StoppedReason)
	if reason != "" {
		reason = "：" + reason
	}
	return "worker 由「" + who + "」停止" + reason + "；要重启请让停止者或操作员处理"
}

func (s *Server) killWorker(w http.ResponseWriter, r *http.Request, caller workerCaller) {
	raw := strings.TrimSpace(r.PathValue("id"))
	if intentID, ok := collab.IntentIDFromParticipant(raw); ok {
		raw = intentID
	}
	target, found := s.Store.GetIntent(raw)
	if !found {
		writeErr(w, http.StatusNotFound, "没有这个 worker："+raw)
		return
	}
	if model.Settled(target.Status) {
		writeErr(w, http.StatusConflict, "worker 已结束（"+target.Status+"）：不用再 kill")
		return
	}
	cur, applied, err := s.Store.UpdateIntentWhen(target.ID,
		func(i model.Intent) bool {
			return !model.Settled(i.Status)
		},
		func(i *model.Intent) {
			i.StoppedBy = model.StopActorOperator
			i.StoppedReason = "worker kill：" + caller.participant
			i.Wait = nil
		})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !applied {
		if now, ok := s.Store.GetIntent(target.ID); ok {
			if model.Settled(now.Status) {
				writeErr(w, http.StatusConflict, "worker 已结束（"+now.Status+"）：不用再 kill")
				return
			}
			target = now
		}
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": s.stoppedWorkerText(target),
			"code":  "worker_stopped",
		})
		return
	}
	runID := cur.RunID
	canceled := false
	if runID != "" {
		if run, ok := s.Store.GetRun(runID); ok && run.Status == model.RunRunning {
			if err := s.CancelRunWithCause(runID, model.CancelCauseWorkerKill,
				"worker kill："+caller.participant); err != nil {
				s.settleKilledRun(runID, target.ID)
			} else {
				canceled = true
			}
		}
	}
	if !canceled {
		if _, err := s.Store.UpdateIntent(target.ID, func(i *model.Intent) {
			if !model.Settled(i.Status) {
				i.Status = model.StatusParked
				i.ParkReason = i.StoppedReason
				now := time.Now()
				i.ParkedAt = &now
				i.Wait = nil
				i.ClaimedBy = ""
			}
		}); err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
	}
	cur, _ = s.Store.GetIntent(target.ID)
	latest := s.latestRuns()
	writeJSON(w, http.StatusOK, map[string]any{
		"killed": true, "intent_id": target.ID, "run_id": runID,
		"cancel_cause": model.CancelCauseWorkerKill, "canceled": canceled,
		"worker": s.workerViewOf(cur, latest[cur.ID], caller),
	})
}

func (s *Server) settleKilledRun(runID, intentID string) {
	now := time.Now()
	_, _ = s.Store.UpdateRun(runID, func(r *model.Run) {
		if r.Status != model.RunRunning {
			return
		}
		r.Status = model.RunCanceled
		r.CancelCause = model.CancelCauseWorkerKill
		r.ExitReason = "worker kill"
		r.EndedAt = &now
	})
	if _, err := s.Store.UpdateIntent(intentID, func(i *model.Intent) {
		if !model.Settled(i.Status) {
			i.Status = model.StatusParked
			if i.StoppedBy == "" {
				i.StoppedBy = model.StopActorOperator
			}
			if i.StoppedReason == "" {
				i.StoppedReason = "worker kill"
			}
			i.ParkReason = i.StoppedReason
			i.ParkedAt = &now
			i.Wait = nil
			i.ClaimedBy = ""
		}
	}); err != nil {
		return
	}
}
