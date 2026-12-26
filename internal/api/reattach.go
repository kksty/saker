package api

import (
	"context"
	"fmt"
	"log"
	"path/filepath"
	"strings"
	"time"

	"google.golang.org/protobuf/encoding/protojson"

	"github.com/kksty/saker/internal/aop"
	pb "github.com/kksty/saker/internal/aop/pb"
	"github.com/kksty/saker/internal/aopexec"
	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
)

const (
	reattachProbeTimeout    = 10 * time.Second
	reattachPageSize        = 500
	reattachMaxPages        = 40
	reattachProbeErrorLimit = 5
	reattachCancelTimeout   = 3 * time.Second
	reattachChildrenTimeout = 10 * time.Second
)

var reattachPollInterval = 2 * time.Second

func (s *Server) reattachTrackedRunsLocked() {
	if s.Store == nil || s.Lifecycle == nil || s.ReplayTrackedSession == nil {
		return
	}
	var running []model.Run
	for _, run := range s.Store.Runs() {
		if run.Status == model.RunRunning && run.Purpose == "" && run.IntentID != "" {
			running = append(running, run)
		}
	}
	for _, run := range running {
		cur, ok := s.Store.GetRun(run.ID)
		if !ok || cur.Status != model.RunRunning {
			continue
		}
		if s.Lifecycle.RunActive(cur.ID) {
			continue
		}
		if !s.reattachableIntent(cur) {
			continue
		}
		workDir := filepath.Join(s.CaseRoot, cur.IntentID)
		loc, ok := s.trackedSessionFor(cur, workDir)
		if !ok || strings.TrimSpace(loc.Session) == "" {
			continue
		}
		if loc.Node == "" {
			loc.Node = cur.Node
		}
		res, finalized, cursor, err := s.probeTrackedRun(context.Background(), loc)
		if err != nil {
			log.Printf("run %s：重启接续读不到受跟踪的宿主会话（保持运行，交给对账）：%v", cur.ID, err)
			continue
		}
		if res.Events == 0 && strings.TrimSpace(loc.Cursor) != "" && strings.TrimSpace(loc.Turn) != "" {
			full := loc
			full.Cursor = ""
			res, finalized, cursor, err = s.probeTrackedRun(context.Background(), full)
			if err != nil {
				log.Printf("run %s：重启接续从头重读宿主时间线失败（保持运行，交给对账）：%v", cur.ID, err)
				continue
			}
			if !finalized {
				continue
			}
		}
		if !finalized {
			if strings.TrimSpace(loc.Turn) != "" && res.Events > 0 {
				s.adoptTrackedRun(cur, loc)
			}
			continue
		}
		s.settleReattachedRun(cur, loc, cursor, res)
	}
}

func (s *Server) reattachableIntent(run model.Run) bool {
	in, ok := s.Store.GetIntent(run.IntentID)
	return ok && in.Status == model.StatusRunning && in.RunID == run.ID &&
		in.HandoffOperation == "" && in.StoppedBy == "" && in.StoppedReason == ""
}

func (s *Server) trackedSessionFor(run model.Run, workDir string) (aopexec.SessionInfo, bool) {
	var loc aopexec.SessionInfo
	if found, ok := aopexec.ReadSessionForRun(workDir, run.ID); ok {
		loc = found
	} else {
		if _, _, hasBinding := aopexec.ReadSessionBinding(workDir); hasBinding {
			return aopexec.SessionInfo{}, false
		}
		prev, ok := s.latestSessionRun(workDir)
		if !ok || prev.SessionID == "" || prev.ID != run.ID {
			return aopexec.SessionInfo{}, false
		}
		loc = sessionInfoFromRun(prev)
	}
	if s.locatorFromEarlierRun(run, loc) {
		return aopexec.SessionInfo{}, false
	}
	return loc, true
}

func (s *Server) locatorFromEarlierRun(run model.Run, loc aopexec.SessionInfo) bool {
	turn := strings.TrimSpace(loc.Turn)
	if turn == "" {
		return false
	}
	for _, other := range s.Store.Runs() {
		if other.ID == run.ID || other.IntentID != run.IntentID {
			continue
		}
		if strings.TrimSpace(other.SessionTurn) == turn {
			return true
		}
	}
	return false
}

func (s *Server) adoptTrackedRun(run model.Run, loc aopexec.SessionInfo) {
	ctx, cancel := context.WithCancel(context.Background())
	release := s.Lifecycle.AdoptRun(run.ID, cancel)
	start := loc
	log.Printf("run %s：重启接续：宿主会话仍在跑，接管观察直到终态", run.ID)
	go func() {
		defer release()
		defer cancel()
		s.observeAdoptedRun(ctx, run, start)
	}()
}

func (s *Server) observeAdoptedRun(ctx context.Context, run model.Run, loc aopexec.SessionInfo) {
	var (
		res        executor.Result
		lastCursor = loc.Cursor
		failures   int
		deadline   time.Time
	)
	if s.Timeout > 0 {
		deadline = run.StartedAt.Add(s.Timeout)
	}
	for {
		if ctx.Err() != nil {
			s.settleAdoptedStopped(run, loc, lastCursor, res)
			return
		}
		if !deadline.IsZero() && time.Now().After(deadline) {
			reason := fmt.Sprintf("超时 %s：接续观察在本轮时限内没等到宿主终态，取消本轮（已观察事件保留）", s.Timeout)
			s.stampAdoptedTimeout(run, reason)
			s.Lifecycle.SetCancelCause(run.ID, model.CancelCauseWatchdog)
			log.Printf("run %s：接续观察超过本轮时限 %s，取消", run.ID, s.Timeout)
			s.cancelTrackedTurn(run, loc, "saker: 接续观察超过本轮时限")
			s.finishReattachedRun(run, loc, lastCursor, res, model.RunCanceled, reason)
			return
		}
		timer := time.NewTimer(reattachPollInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			s.settleAdoptedStopped(run, loc, lastCursor, res)
			return
		case <-timer.C:
		}
		next, finalized, cursor, err := s.probeTrackedRun(ctx, loc)
		if ctx.Err() != nil {
			continue
		}
		if err != nil {
			failures++
			if failures >= reattachProbeErrorLimit {
				reason := fmt.Sprintf("接续观察：宿主时间线连续 %d 次读取失败，取消本轮；最后一次错误：%v", failures, err)
				log.Printf("run %s：%s", run.ID, reason)
				s.Lifecycle.SetCancelCause(run.ID, model.CancelCauseRestart)
				s.cancelTrackedTurn(run, loc, "saker: 接续观察读不到宿主时间线")
				s.finishReattachedRun(run, loc, lastCursor, res, model.RunCanceled, reason)
				return
			}
			log.Printf("run %s：接续观察读取宿主时间线失败（第 %d 次）：%v", run.ID, failures, err)
			continue
		}
		failures = 0
		if next.Events > 0 {
			res = next
		}
		if cursor != "" && cursor != lastCursor {
			lastCursor = cursor
			s.Store.TouchRunEvent(run.ID, time.Now())
		}
		if finalized {
			s.settleReattachedRun(run, loc, lastCursor, res)
			return
		}
	}
}

func (s *Server) probeTrackedRun(ctx context.Context, loc aopexec.SessionInfo) (executor.Result, bool, string, error) {
	probeCtx, cancel := context.WithTimeout(ctx, reattachProbeTimeout)
	defer cancel()
	return s.ReplayTrackedSession(probeCtx, loc)
}

func (s *Server) settleAdoptedStopped(run model.Run, loc aopexec.SessionInfo, cursor string, res executor.Result) {
	cause := strings.TrimSpace(s.Lifecycle.CancelCause(run.ID))
	reason := strings.TrimSpace(s.Lifecycle.CancelReason(run.ID))
	if reason == "" {
		reason = "控制面停止：取消接续观察"
	}
	if cause == "" {
		cause = model.CancelCauseOperator
	}
	s.Lifecycle.SetCancelCause(run.ID, cause)
	log.Printf("run %s：接续观察被取消（%s）：%s", run.ID, cause, reason)
	s.stopTrackedHost(run, loc, cause)
	s.finishReattachedRun(run, loc, cursor, res, model.RunCanceled, reason)
}

func (s *Server) stopTrackedHost(run model.Run, loc aopexec.SessionInfo, cause string) {
	if strings.TrimSpace(loc.Session) == "" {
		return
	}
	endsChildren := executor.StopEndsChildren("", cause)
	if strings.TrimSpace(loc.Turn) == "" && !endsChildren {
		return
	}
	s.withTrackedHost(run, loc.Node, reattachChildrenTimeout, func(ctx context.Context, conn *aop.Conn, client *aop.Client) {
		if turn := strings.TrimSpace(loc.Turn); turn != "" {
			if err := conn.CancelTurn(ctx, loc.Session, turn, "saker: 接续观察被停止（"+cause+"）"); err != nil {
				log.Printf("run %s：接续观察放弃时取消宿主回合失败（回合可能仍在跑）：%v", run.ID, err)
			} else {
				log.Printf("run %s：接续观察放弃，已请求宿主取消本轮 %s", run.ID, loc.Turn)
			}
		}
		if !endsChildren {
			return
		}
		ids, err := aopexec.OpenChildren(ctx, client, loc.Session)
		if err != nil {
			log.Printf("run %s：接续观察停止时没能核对子会话（它们可能仍在跑）：%v", run.ID, err)
			return
		}
		for _, id := range ids {
			if err := conn.CloseSession(ctx, id, "saker: 运行已停止（"+cause+"）"); err != nil {
				log.Printf("run %s：接续观察停止时结束子会话 %s 失败（它可能仍在跑）：%v", run.ID, id, err)
			}
		}
	})
}

func (s *Server) cancelTrackedTurn(run model.Run, loc aopexec.SessionInfo, reason string) {
	if strings.TrimSpace(loc.Session) == "" || strings.TrimSpace(loc.Turn) == "" {
		return
	}
	s.withTrackedHost(run, loc.Node, reattachCancelTimeout, func(ctx context.Context, conn *aop.Conn, _ *aop.Client) {
		if err := conn.CancelTurn(ctx, loc.Session, loc.Turn, reason); err != nil {
			log.Printf("run %s：接续观察放弃时取消宿主回合失败（回合可能仍在跑）：%v", run.ID, err)
			return
		}
		log.Printf("run %s：接续观察放弃，已请求宿主取消本轮 %s", run.ID, loc.Turn)
	})
}

func (s *Server) withTrackedHost(run model.Run, node string, d time.Duration, use func(ctx context.Context, conn *aop.Conn, client *aop.Client)) {
	base, token, _, ok := s.hostForNode(node)
	if !ok {
		log.Printf("run %s：接续观察请求宿主时无法拨号：本机没有可拨号的宿主", run.ID)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	client := aop.New(base, token)
	conn, err := client.Dial(ctx)
	if err != nil {
		log.Printf("run %s：接续观察请求宿主时拨号失败（宿主上的回合或子会话可能仍在跑）：%v", run.ID, err)
		return
	}
	defer conn.Close()
	use(ctx, conn, client)
}

func (s *Server) stampAdoptedTimeout(run model.Run, reason string) {
	if _, err := s.Store.UpdateIntent(run.IntentID, func(i *model.Intent) {
		i.StoppedBy = model.StopActorWatchdog
		i.StoppedReason = reason
	}); err != nil {
		log.Printf("run %s：接续观察超时后停止字段未写入：%v；意图可能被反复重派", run.ID, err)
	}
}

func (s *Server) settleReattachedRun(run model.Run, loc aopexec.SessionInfo, cursor string, res executor.Result) {
	if s.Lifecycle.WasCanceled(run.ID) {
		s.settleAdoptedStopped(run, loc, cursor, res)
		return
	}
	status, reason := reattachedOutcome(res)
	log.Printf("run %s：重启接续：宿主时间线显示本轮已结束（%s），按真实终态结算，未重发回合", run.ID, status)
	s.finishReattachedRun(run, loc, cursor, res, status, reason)
}

func (s *Server) finishReattachedRun(run model.Run, loc aopexec.SessionInfo, cursor string, res executor.Result, status, reason string) {
	if cur, ok := s.Store.GetRun(run.ID); !ok || cur.Status != model.RunRunning {
		return
	}
	workDir := filepath.Join(s.CaseRoot, run.IntentID)
	s.persistReattachedSession(run.ID, loc, cursor)
	settled := s.Ingest.Settle(run.ID, run.IntentID, s.CaseRoot, workDir, run.StartedAt)
	s.routeAndDeliver()
	reason = s.redactSecrets(reason)
	if status == model.RunCanceled {
		if strings.TrimSpace(s.Lifecycle.CancelCause(run.ID)) == "" {
			s.Lifecycle.SetCancelCause(run.ID, model.CancelCauseRestart)
		}
		s.noteRunCancelCause(run.ID)
	}
	s.finish(run.ID, run.IntentID, status, reason, res, settled.Declared)
}

func reattachedOutcome(res executor.Result) (status, reason string) {
	switch {
	case res.StopReason == "canceled":
		return model.RunCanceled, "进程重启接续：宿主时间线显示本轮已取消（stop_reason=canceled），没有重发回合"
	case res.IsError || res.StopReason == "error":
		reason = strings.TrimSpace(res.Output)
		if reason == "" {
			reason = "harness 报告这一轮失败（stop_reason=" + res.StopReason + "）"
		}
		return model.RunFailed, reason
	default:
		return model.RunDone, ""
	}
}

func (s *Server) persistReattachedSession(runID string, loc aopexec.SessionInfo, cursor string) {
	if strings.TrimSpace(cursor) == "" {
		cursor = loc.Cursor
	}
	_, err := s.Store.UpdateRun(runID, func(r *model.Run) {
		if loc.Session != "" {
			r.SessionID = loc.Session
		}
		if loc.URL != "" {
			r.SessionURL = loc.URL
		}
		if loc.Agent != "" {
			r.SessionAgent = loc.Agent
		}
		if loc.Turn != "" {
			r.SessionTurn = loc.Turn
		}
		if cursor != "" {
			r.SessionCursor = cursor
		}
	})
	if err != nil {
		log.Printf("run %s：重启接续写回会话定位失败：%v", runID, err)
	}
}

func (s *Server) probeTrackedSession(ctx context.Context, loc aopexec.SessionInfo) (executor.Result, bool, string, error) {
	if strings.TrimSpace(loc.Session) == "" {
		return executor.Result{}, false, "", fmt.Errorf("没有可探测的宿主会话")
	}
	base, token, _, ok := s.hostForNode(loc.Node)
	if !ok {
		return executor.Result{}, false, "", errNoHostLink
	}
	client := aop.New(base, token)
	events, cursor, complete, err := readTrackedEvents(ctx, client, loc.Session, loc.Cursor)
	if err != nil {
		return executor.Result{}, false, "", err
	}
	res, finalized, _ := aopexec.Replay(events, loc.Turn)
	if strings.TrimSpace(loc.Turn) == "" && !complete {
		finalized = false
	}
	return res, finalized, cursor, nil
}

func readTrackedEvents(ctx context.Context, client *aop.Client, sessionID, afterCursor string) (events []*pb.Event, lastCursor string, complete bool, err error) {
	cursor := strings.TrimSpace(afterCursor)
	lastCursor = cursor
	for page := 0; page < reattachMaxPages; page++ {
		result, readErr := client.Events(ctx, sessionID, cursor, reattachPageSize)
		if readErr != nil {
			return nil, "", false, fmt.Errorf("读取宿主会话时间线失败：%w", readErr)
		}
		for _, item := range result.Events {
			if len(item.Event) == 0 {
				continue
			}
			ev := new(pb.Event)
			if decodeErr := (protojson.UnmarshalOptions{DiscardUnknown: true}).Unmarshal(item.Event, ev); decodeErr != nil {
				return nil, "", false, fmt.Errorf("宿主时间线事件无法解码：%w", decodeErr)
			}
			events = append(events, ev)
			if item.Cursor != "" {
				lastCursor = item.Cursor
			}
		}
		if result.NextCursor == "" || result.NextCursor == cursor || len(result.Events) == 0 {
			return events, lastCursor, true, nil
		}
		cursor = result.NextCursor
	}
	return events, lastCursor, false, nil
}
