package api

import (
	"errors"
	"log"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kksty/saker/internal/aop"
	"github.com/kksty/saker/internal/aopexec"
	"github.com/kksty/saker/internal/brake"
	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
)

const maxAutoResumes = 3

var autoResumeDelays = []time.Duration{10 * time.Second, 30 * time.Second, 90 * time.Second}

var autoResumeBrake = brake.New(brake.Options{
	Cooldown: 30 * time.Second,
	Window:   10 * time.Minute,
	Max:      12,
})

func (s *Server) recoveryKey(runID string) string {
	provider, modelName := "", ""
	if s.ModelSettings != nil {
		provider, modelName, _ = s.ModelSettings()
	}
	node := ""
	if run, ok := s.Store.GetRun(runID); ok {
		node = run.Node
	}
	return "gateway=" + provider + "/" + modelName + ";node=" + node
}

var transportFailurePatterns = []string{
	"connection reset",
	"connection refused",
	"forcibly closed",
	"broken pipe",
	"dial tcp",
	"no such host",
	"tls handshake",
	"http2: ",
	"unmarshal stream chunk",
	"stream error",
	"transport is closing",
}

func transportFailure(res executor.Result) bool {
	text := strings.ToLower(res.Output + "\n" + res.StopReason)
	if strings.TrimSpace(text) == "" {
		return false
	}
	for _, needle := range transportFailurePatterns {
		if strings.Contains(text, needle) {
			return true
		}
	}
	return false
}

func (s *Server) transportDeath(runID string, res executor.Result) bool {
	switch res.FailureClass {
	case aop.FailureTransport, aop.FailureUnknown:
		return true
	case aop.FailureIntentional:
		return false
	}
	if run, ok := s.Store.GetRun(runID); ok {
		switch run.FailureClass {
		case aop.FailureTransport, aop.FailureUnknown:
			return true
		case aop.FailureIntentional:
			return false
		}
	}
	return transportFailure(res)
}

var autoResumeState = struct {
	sync.Mutex
	used map[string]int
}{used: map[string]int{}}

func autoResumeUsed(intentID string) int {
	autoResumeState.Lock()
	defer autoResumeState.Unlock()
	return autoResumeState.used[intentID]
}

func autoResumeMark(intentID string) int {
	autoResumeState.Lock()
	defer autoResumeState.Unlock()
	autoResumeState.used[intentID]++
	return autoResumeState.used[intentID]
}

func autoResumeRefund(intentID string) {
	autoResumeState.Lock()
	defer autoResumeState.Unlock()
	if autoResumeState.used[intentID] > 0 {
		autoResumeState.used[intentID]--
	}
}

func resetAutoResumeBudget(intentID string) {
	autoResumeState.Lock()
	defer autoResumeState.Unlock()
	delete(autoResumeState.used, intentID)
}

func (s *Server) autoResumeAfterFailure(runID, intentID, status string, res executor.Result) {
	if status != model.RunFailed {
		return
	}
	if s.paused.Load() || s.closing.Load() || s.deleting.Load() {
		return
	}
	if !s.transportDeath(runID, res) {
		return
	}
	in, ok := s.Store.GetIntent(intentID)
	if !ok || in.Status != model.StatusPending || in.StoppedBy != "" || in.StoppedReason == "" || s.intentReserved(intentID) {
		return
	}
	if in.RunID != "" && in.RunID != runID {
		if live, ok := s.Store.GetRun(in.RunID); ok && live.Status == model.RunRunning {
			return
		}
	}
	if used := autoResumeUsed(intentID); used >= maxAutoResumes {
		s.noteAutoResume(runID, intentID, used+1, "超过自动续跑上限，留给指挥官决定")
		return
	}
	key := s.recoveryKey(runID)
	slot, reason := autoResumeBrake.Reserve(key)
	if slot == nil {
		s.noteAutoResume(runID, intentID, autoResumeUsed(intentID)+1,
			"共享依赖闸：本窗口内同一网关/节点的自动恢复次数已用尽（"+string(reason)+"），留给指挥官决定")
		log.Printf("run %s：传输失败，但共享依赖闸 %s 在本窗口内已满，不自动续跑 %s", runID, key, intentID)
		return
	}
	attempt := autoResumeUsed(intentID) + 1
	delay := autoResumeDelays[len(autoResumeDelays)-1]
	if attempt-1 < len(autoResumeDelays) {
		delay = autoResumeDelays[attempt-1]
	}
	if wait := time.Until(slot.At()); wait > delay {
		delay = wait
	}
	s.noteAutoResume(runID, intentID, attempt, "")
	log.Printf("run %s：传输失败，%s 后自动续跑 %s（第 %d 次，上限 %d；依赖 %s）", runID, delay, intentID, attempt, maxAutoResumes, key)
	time.AfterFunc(delay, func() { s.autoResumeFire(runID, intentID, slot) })
}

func (s *Server) autoResumeFire(runID, intentID string, slot *brake.Slot) {
	started := false
	defer func() {
		if !started {
			slot.Release()
		}
	}()
	if s.paused.Load() || s.closing.Load() || s.deleting.Load() {
		return
	}
	cur, ok := s.Store.GetIntent(intentID)
	if !ok || cur.Status != model.StatusPending || cur.StoppedBy != "" || cur.StoppedReason == "" || s.intentReserved(intentID) {
		return
	}
	attempt := autoResumeMark(intentID)
	if attempt > maxAutoResumes {
		autoResumeRefund(intentID)
		s.noteAutoResume(runID, intentID, attempt, "超过自动续跑上限，留给指挥官决定")
		return
	}
	resume := aopexec.CanResume(filepath.Join(s.CaseRoot, intentID))
	note := "自动续跑（第 " + strconv.Itoa(attempt) + " 次）：上一轮是传输失败（连接中断/宿主关闭），不是判断结论"
	_, _, err := s.retryIntentRunAs(intentID, note, resume, "")
	if err != nil {
		var re *retryError
		if errors.As(err, &re) {
			switch re.code {
			case "retry_conflict":
				autoResumeRefund(intentID)
				return
			case "resume_unavailable":
				_, _, ferr := s.retryIntentRunAs(intentID, note+"；原会话不可续，改新会话继续", false, "")
				if ferr != nil {
					autoResumeRefund(intentID)
					log.Printf("自动续跑 %s 失败：%v / 新会话：%v", intentID, err, ferr)
					s.noteAutoResume(runID, intentID, attempt, "启动失败："+ferr.Error())
				} else {
					started = true
				}
				return
			}
		}
		autoResumeRefund(intentID)
		log.Printf("自动续跑 %s 失败：%v", intentID, err)
		s.noteAutoResume(runID, intentID, attempt, "启动失败："+err.Error())
		return
	}
	started = true
}

func (s *Server) noteAutoResume(runID, intentID string, attempt int, skip string) {
	line := map[string]any{
		"kind": "run_autoresume", "at": time.Now(), "run_id": runID, "intent_id": intentID,
		"attempt": attempt, "max": maxAutoResumes,
	}
	if skip != "" {
		line["skipped"] = skip
	}
	if err := s.appendJournalOnDisk(runID, line); err != nil {
		log.Printf("run %s: 记录自动续跑失败：%v", runID, err)
	}
	if skip == "" && attempt > 0 {
		if _, err := s.Store.UpdateRun(runID, func(r *model.Run) { r.AutoResumeAttempt = attempt }); err != nil {
			log.Printf("run %s: 记录自动续跑次数失败：%v", runID, err)
		}
	}
}
