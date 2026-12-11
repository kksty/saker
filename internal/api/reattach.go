package api

// Boot-time reattachment of tracked runs.
//
// A local harness host can outlive a crashed control plane: the turn keeps
// running on the host, or already finished, while the ledger row still says
// running. Before the crash sweep treats that row as an orphan, this step reads
// the tracked session's timeline once:
//
//   - the run's own turn already has a turn_ended: settle the real result through
//     the same status mapping and finish path dispatch uses — no turn is sent and
//     no external action is replayed;
//   - the host session is reachable and this turn has events but no terminal yet:
//     adopt the row with a bounded observer, registered in the lifecycle's live
//     cancel registry (so operator stop, park, pause, delete, shutdown and the
//     idle watchdog cancel it with their existing causes) and poll until the
//     terminal, then settle the same way;
//   - anything else (no locator, no turn id to filter by, no events, probe error)
//     is left running for ReconcileAfterRestart, which cancels it as before.
//
// Only intent runs are handled. A commander round has no intent and a different
// settlement contract, and report/verifier runs are one-shot work whose session
// the executor closes; both keep the old reconcile path (TODO: define the
// commander round's reattachment separately when it is needed).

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
	// reattachProbeTimeout bounds one timeline read. Boot blocks on the first
	// probe before serving HTTP, so a dead host must fail fast; a poll is bounded
	// the same way so a hung read cannot stop the observer from noticing a cancel.
	reattachProbeTimeout = 10 * time.Second
	reattachPageSize     = 500
	reattachMaxPages     = 40
	// reattachProbeErrorLimit is how many consecutive failed polls end a
	// takeover: the host is gone or its timeline is unreadable, so the row must
	// not stay running under a watcher that cannot see anything.
	reattachProbeErrorLimit = 5
	// reattachCancelTimeout bounds the best-effort CancelTurn a giving-up
	// observer sends to the host. The observer may be settling during shutdown,
	// so a dead host must not hold the stop for long.
	reattachCancelTimeout = 3 * time.Second
	// reattachChildrenTimeout bounds the stop's one connection (stopTrackedHost):
	// canceling the turn, then reading the session timeline to find the
	// subagents still running and closing each. It is longer than the cancel
	// because a long session has a long timeline.
	reattachChildrenTimeout = 10 * time.Second
)

// reattachPollInterval is how often an adopted host turn is re-read. A variable
// so tests do not wait two seconds per poll.
var reattachPollInterval = 2 * time.Second

// reattachTrackedRunsLocked settles or adopts the running rows whose host turn
// outlived the previous process, before the crash sweep treats them as orphans.
// The caller holds controlMu and no goroutine of this process owns a run yet.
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
		// The snapshot is not the claim: re-read before touching the row.
		cur, ok := s.Store.GetRun(run.ID)
		if !ok || cur.Status != model.RunRunning {
			continue
		}
		// A row with a live cancel handle is being watched by this process: it
		// is not an orphan, whatever the caller's reason for running recovery.
		if s.Lifecycle.RunActive(cur.ID) {
			continue
		}
		if !s.reattachableIntent(cur) {
			continue
		}
		workDir := filepath.Join(s.CaseRoot, cur.IntentID)
		loc, ok := s.trackedSessionFor(cur, workDir)
		if !ok || strings.TrimSpace(loc.Session) == "" {
			// No tracked session: the host cannot tell us what happened, so
			// leave the row to the crash sweep.
			continue
		}
		if loc.Node == "" {
			loc.Node = cur.Node
		}
		res, finalized, cursor, err := s.probeTrackedRun(context.Background(), loc)
		if err != nil {
			// A probe failure is not a boot failure and not a settlement: the
			// row stays running and the crash sweep converges it as before.
			log.Printf("run %s：重启接续读不到受跟踪的宿主会话（保持运行，交给对账）：%v", cur.ID, err)
			continue
		}
		if res.Events == 0 && strings.TrimSpace(loc.Cursor) != "" && strings.TrimSpace(loc.Turn) != "" {
			// The executor commits its delivery cursor when it returns; a crash
			// between that commit and the control-plane settlement leaves the
			// pointer already past this turn's terminal. One read from the start
			// finds it. If that read shows unfinished events the startup cursor
			// cannot follow them, so the row is not adopted either.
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
			// The host is still running this turn. A takeover can only filter
			// by the tracked turn id; without one the events cannot be told
			// apart from an earlier turn's, so the row stays with the sweep.
			if strings.TrimSpace(loc.Turn) != "" && res.Events > 0 {
				s.adoptTrackedRun(cur, loc)
			}
			continue
		}
		s.settleReattachedRun(cur, loc, cursor, res)
	}
}

// reattachableIntent reports whether the direction is still held by this exact
// run and no replacement is being prepared. A completed handoff already parks
// the direction in RecoverHandoffs; a newer run owns the direction otherwise.
//
// A stop that landed while the run was live is also excluded: settling the
// host's terminal over it would erase the operator's or commander's decision.
// Such a row stays with the crash sweep, which keeps the stamp.
func (s *Server) reattachableIntent(run model.Run) bool {
	in, ok := s.Store.GetIntent(run.IntentID)
	return ok && in.Status == model.StatusRunning && in.RunID == run.ID &&
		in.HandoffOperation == "" && in.StoppedBy == "" && in.StoppedReason == ""
}

// trackedSessionFor resolves the trajectory of this run. The case marker is the
// live locator the executor writes at turn start; the run row is written only
// when a run settles. A row locator therefore describes this run only when the
// row is this run (a crash between pointer write and settlement) or the run this
// one continued (a continue reuses the same session). Any other row belongs to a
// different trajectory and must not be probed: its terminal would be settled
// onto this run.
func (s *Server) trackedSessionFor(run model.Run, workDir string) (aopexec.SessionInfo, bool) {
	if loc, ok := aopexec.ReadSession(workDir); ok && strings.TrimSpace(loc.Session) != "" {
		return loc, true
	}
	prev, ok := s.latestSessionRun(workDir)
	if !ok || prev.SessionID == "" {
		return aopexec.SessionInfo{}, false
	}
	if prev.ID != run.ID && prev.ID != run.ContinuedFrom {
		return aopexec.SessionInfo{}, false
	}
	return sessionInfoFromRun(prev), true
}

// adoptTrackedRun registers a boot observer as this run's live cancel handle and
// starts polling. Registration happens before ReconcileAfterRestart, so the
// crash sweep leaves the row alone; from then on every cancel path reaches the
// observer through the lifecycle registry.
func (s *Server) adoptTrackedRun(run model.Run, loc aopexec.SessionInfo) {
	ctx, cancel := context.WithCancel(context.Background())
	release := s.Lifecycle.AdoptRun(run.ID, cancel)
	// Every poll reads from the startup cursor and folds the whole turn again:
	// the usage stays one authoritative turn total instead of a merge of the
	// deltas the observer happened to see.
	start := loc
	log.Printf("run %s：重启接续：宿主会话仍在跑，接管观察直到终态", run.ID)
	go func() {
		defer release()
		defer cancel()
		s.observeAdoptedRun(ctx, run, start)
	}()
}

// observeAdoptedRun polls the tracked session until the turn settles or the
// observer is stopped. The four endings are deliberate:
//
//   - a terminal: settle the real result, the same path as the boot-time probe;
//   - the context canceled: settle canceled with the cause and reason the
//     canceller recorded (operator, park, pause, delete, shutdown, idle watchdog);
//   - repeated probe failures: the host is gone, settle canceled/restart;
//   - the dispatch turn timeout: settle canceled/watchdog, stamped so the
//     direction is not redispatched under the same limit.
//
// A silent turn is not this observer's business: the idle watchdog owns
// silence, and every cursor advance keeps it from firing.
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
			// Dispatch's deadline path stamps the watchdog stop before
			// settlement; without it the canceled direction would be
			// redispatched immediately under the same limit.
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
			// A cancel that landed while the probe was in flight wins over a
			// terminal seen in the same window, like dispatch's wasCanceled.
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
			// A turn that keeps producing events is alive, not idle: reset the
			// idle watchdog's clock so it does not reap a working host turn.
			lastCursor = cursor
			s.Store.TouchRunEvent(run.ID, time.Now())
		}
		if finalized {
			s.settleReattachedRun(run, loc, lastCursor, res)
			return
		}
	}
}

// probeTrackedRun is one bounded read of the tracked session. The seam is the
// only host-facing part, so tests replace it without a websocket. The read is
// bound to the caller's context too, so an observed turn notices a cancel
// without waiting out the probe timeout.
func (s *Server) probeTrackedRun(ctx context.Context, loc aopexec.SessionInfo) (executor.Result, bool, string, error) {
	probeCtx, cancel := context.WithTimeout(ctx, reattachProbeTimeout)
	defer cancel()
	return s.ReplayTrackedSession(probeCtx, loc)
}

// settleAdoptedStopped settles a run the observer was told to stop. The cause
// and reason are the canceller's (operator stop, park, pause, delete, shutdown,
// idle watchdog); empty values are the historical operator fallback.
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
	// The observer has no live turn connection, so the host keeps working
	// unless it is told: the ledger row alone would stop nothing. Best effort,
	// like the live executor's CancelTurn on ctx cancellation. Canceling the
	// turn and closing the still-working subagents share one dial — each of
	// them alone used to dial separately, so a host that was already gone
	// logged the same dial failure twice per stop.
	s.stopTrackedHost(run, loc, cause)
	s.finishReattachedRun(run, loc, cursor, res, model.RunCanceled, reason)
}

// stopTrackedHost makes one connection to the node that runs an adopted run's
// session do both halves of a stop: cancel the turn, then read the session
// timeline and close the subagents still running (the harness ends children
// with the parent session, and a stopped run is not followed by another turn
// that would read them — the same gap the live executor closes for a stopped
// run). Reasons follow the two halves' own wording.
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

// cancelTrackedTurn asks the host to stop the adopted turn when the observer
// gives up on a still-running turn (turn timeout, unreadable timeline). The
// settle path folds the cancel and its children sweep into one dial
// (stopTrackedHost); these two paths only cancel. A failure leaves exactly the
// old behavior — the run settles and the host finishes a turn whose result is
// discarded.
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

// withTrackedHost opens one bounded connection to the node that runs an adopted
// run's session and hands it to use. The observer has no live turn connection,
// so each request it makes on the run's behalf dials again. It is deliberately
// best effort: the host may be gone or may have finished between the last poll
// and this call, and the ledger settlement must not depend on it.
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

// stampAdoptedTimeout writes the watchdog stop before settlement, mirroring the
// dispatch deadline path: the canceled direction must stay pending under the
// watchdog's stamp instead of being redispatched under the same limit.
func (s *Server) stampAdoptedTimeout(run model.Run, reason string) {
	if _, err := s.Store.UpdateIntent(run.IntentID, func(i *model.Intent) {
		i.StoppedBy = model.StopActorWatchdog
		i.StoppedReason = reason
	}); err != nil {
		log.Printf("run %s：接续观察超时后停止字段未写入：%v；意图可能被反复重派", run.ID, err)
	}
}

// settleReattachedRun settles a turn the host already finished. It mirrors the
// dispatch tail: locator first (so history says where the result came from),
// declarations, routing, then the one lifecycle settlement.
func (s *Server) settleReattachedRun(run model.Run, loc aopexec.SessionInfo, cursor string, res executor.Result) {
	// A cancel that landed before settlement wins over the host terminal, the
	// same precedence dispatch gives wasCanceled: the observer must not record
	// "done" over somebody's stop decision.
	if s.Lifecycle.WasCanceled(run.ID) {
		s.settleAdoptedStopped(run, loc, cursor, res)
		return
	}
	status, reason := reattachedOutcome(res)
	log.Printf("run %s：重启接续：宿主时间线显示本轮已结束（%s），按真实终态结算，未重发回合", run.ID, status)
	s.finishReattachedRun(run, loc, cursor, res, status, reason)
}

// finishReattachedRun applies one reattached outcome. The row is re-read first:
// a cancel path may have settled it while the probe was in flight, and a
// reattach must never overwrite another settlement.
func (s *Server) finishReattachedRun(run model.Run, loc aopexec.SessionInfo, cursor string, res executor.Result, status, reason string) {
	if cur, ok := s.Store.GetRun(run.ID); !ok || cur.Status != model.RunRunning {
		return
	}
	workDir := filepath.Join(s.CaseRoot, run.IntentID)
	s.persistReattachedSession(run.ID, loc, cursor)
	settled := s.Ingest.Settle(run.ID, run.IntentID, s.CaseRoot, workDir, run.StartedAt)
	s.routeAndDeliver()
	// The exit reason is persisted and shown in the console; the live path
	// redacts it for the same reason before settlement.
	reason = s.redactSecrets(reason)
	if status == model.RunCanceled {
		// A canceled turn with no recorded cause converged an orphan exactly
		// like the crash sweep: restart is the honest cause. An adopted run's
		// canceller has already recorded its own cause and it is kept.
		if strings.TrimSpace(s.Lifecycle.CancelCause(run.ID)) == "" {
			s.Lifecycle.SetCancelCause(run.ID, model.CancelCauseRestart)
		}
		s.noteRunCancelCause(run.ID)
	}
	s.finish(run.ID, run.IntentID, status, reason, res, settled.Declared)
}

// reattachedOutcome maps a replayed Result the same way dispatch maps a live
// one. There is no exit code or run error to read — the process that saw them
// is gone — so the harness's own terminal decides. A turn the host reports as
// canceled is settled as canceled: calling it done would invent a result nobody
// produced.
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

// persistReattachedSession writes the trajectory locator the probe actually
// read back onto the run row, including the cursor it reached. Without this the
// ledger would keep the pre-crash pointer (or none for a row that never
// settled), and the next continue would replay events this probe already
// applied.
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

// probeTrackedSession is the default ReplayTrackedSession: it pages the host's
// canonical history for the tracked session and folds the run's turn with
// aopexec.Replay. The returned string is the delivery cursor to persist.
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
		// The latest-closed-turn fallback reasons over the whole session; a
		// truncated read could hide a newer turn and turn an old end into this
		// run's result.
		finalized = false
	}
	return res, finalized, cursor, nil
}

// readTrackedEvents pages one session's history from afterCursor. complete says
// the read reached the end of the session; lastCursor is the newest delivery
// cursor seen (the input cursor when nothing new arrived).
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
