package api

// B (stigmergy) self-cycle. With no commander in the daily loop a project still
// has to move, so the scheduler turns the ledger's traces into runs: a
// participant claim is the trace that says "this is the next step", and a
// finished engagement is a trace that says "nothing is left".
//
// What this file does NOT do is as important as what it does. It never starts a
// project, never clears a pause, never bypasses the approval model and never
// invents a direction out of prose: the operator's start is the authorization
// act, pause/stop closes dispatch, tool approvals stay whatever the operator
// configured, and the seed below is an empty container for the executor's own
// judgement, not a plan.
//
// The cycle is: run settles -> a peer registers and claims the next direction ->
// the scheduler dispatches that claim -> a new run. When nobody claims, the
// cycle stops on its own instead of manufacturing work.

import (
	"log"
	"strings"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

// swarmSeedChainMax bounds how many consecutive seed directions may be spent
// without a real direction in between. The first seed starts an idle
// engagement; a run that registers its own next step re-arms the cycle because
// the newest row is no longer a seed. A run that produced nothing must not
// re-spawn forever, so after this many tries the supervisor files the idle
// operator request and stops.
const swarmSeedChainMax = 3

// swarmKick is the one entry point every event calls: dispatch claims, seed an
// idle engagement, file the idle operator request, and settle a finished
// project. The scheduler already holds pumpMu when it calls this.
func (s *Server) swarmKick() {
	if s == nil || s.Store == nil || !s.SwarmEnabled() {
		return
	}
	if s.paused.Load() || s.deleting.Load() || s.closing.Load() {
		return
	}
	s.swarmDispatch()
	s.swarmMaybeSeed()
	s.swarmSettleIfDone()
}

// swarmDispatch starts the run behind every participant claim. The claim stays
// the authority: this only materialises a decision an executor already recorded,
// it does not claim a direction nobody asked for.
func (s *Server) swarmDispatch() {
	if s.Lifecycle == nil {
		return
	}
	for _, in := range s.Store.ListIntents() {
		if !s.swarmWantsDispatch(in) {
			continue
		}
		if !s.hasCapacity() {
			return
		}
		if _, err := s.StartRun(in.ID); err != nil {
			// The claim stays in the ledger and the console's 待派发 list keeps
			// showing the refusal; a later event retries it. Log only when the
			// refusal changes: the watchdog re-enters here on every sweep, and the
			// same permanent error on every pass is noise, not a new event.
			msg := err.Error()
			if s.swarmFailed == nil {
				s.swarmFailed = map[string]string{}
			}
			if s.swarmFailed[in.ID] != msg {
				s.swarmFailed[in.ID] = msg
				log.Printf("swarm: 派发认领意图 %s 失败：%v", in.ID, err)
			}
			continue
		}
		delete(s.swarmFailed, in.ID)
	}
}

// swarmWantsDispatch reports whether a direction is waiting for the scheduler
// rather than for a model: a participant claim whose claimant is free, or a seed
// or closer the supervisor created but could not start last time (for example
// because the project was at its concurrency cap). The latter is what keeps a
// transient StartRun failure from stalling the loop: the row stays pending
// instead of becoming permanent live work.
func (s *Server) swarmWantsDispatch(in model.Intent) bool {
	if store.HasParticipantClaim(in) {
		// A claim is the *next* step of the claimant's current direction. Starting
		// it while that run is still live would run the next step in parallel with
		// the step that decided it.
		return !s.swarmClaimantBusy(in.ClaimedBy)
	}
	if !(in.SwarmSeed || in.SwarmAssess) {
		return false
	}
	return in.Status == model.StatusPending && !in.Hold && !in.Aborted && in.Wait == nil && in.RunID == ""
}

// swarmClaimantBusy reports whether the participant that made a claim is still
// running its own direction. A participant id encodes its home direction
// (pt_<intent>), so the answer is the home direction's live run.
func (s *Server) swarmClaimantBusy(participant string) bool {
	homeID, ok := collab.IntentIDFromParticipant(participant)
	if !ok || homeID == "" {
		return false
	}
	home, ok := s.Store.GetIntent(homeID)
	if !ok {
		return false
	}
	if home.Status == model.StatusRunning {
		return true
	}
	if home.RunID == "" {
		return false
	}
	run, ok := s.Store.GetRun(home.RunID)
	return ok && run.Status == model.RunRunning
}

// swarmMaybeSeed gives an idle engagement its start. It only fires when a goal
// is open and nothing is live: no direction queued, claimed, running or
// waiting. The seed is a container, not a plan — the executor reads the
// documents and the shared ledger and decides the step itself.
func (s *Server) swarmMaybeSeed() {
	if s.Lifecycle == nil || s.swarmHasLiveWork() {
		return
	}
	goal, ok := s.swarmOpenGoal()
	if !ok {
		return
	}
	// An operator answer is new input the previous seed could not have read, so
	// it may spend one direction past the convergence checks. The flag is
	// cleared only when this idle check consumes it.
	answer := s.swarmOperatorAnswer.Swap(false)
	intents := s.Store.ListIntents()
	if len(intents) > 0 && intents[0].SwarmAssess && !answer {
		// The closer already ran for this idle episode. Its verdict is the end of
		// the line: either it stamped the goal (settlement pauses) or it asked the
		// operator, and re-seeding would only re-spend.
		s.swarmIdleRequest()
		return
	}
	// Consecutive seeds count the runs that produced nothing. A real direction
	// (registered by an executor) resets the chain because the newest row is no
	// longer a seed.
	chain := 0
	var lastSeed model.Intent
	for _, in := range intents {
		if !in.SwarmSeed {
			break
		}
		if chain == 0 {
			lastSeed = in
		}
		chain++
	}
	if chain > 0 && !answer && (chain >= swarmSeedChainMax || !s.swarmSeedProduced(lastSeed)) {
		// The loop converged without a real direction. Hand the endpoint to the
		// closer instead of asking the operator first: the operator is the
		// fallback, not the first reader.
		s.swarmAssessNow(goal)
		return
	}
	s.swarmSeedNow(goal)
}

// swarmSeedNow writes and dispatches one seed direction. It runs under pumpMu:
// chain accounting and the operator-answer bypass are the scheduler's, and a
// second caller outside it could create two seeds for one idle moment.
func (s *Server) swarmSeedNow(goal model.Goal) {
	if s.Lifecycle == nil {
		return
	}
	seed, err := s.Store.CreateIntent(s.swarmSeedIntent(goal))
	if err != nil {
		log.Printf("swarm: 登记启动意图失败：%v", err)
		return
	}
	if _, err := s.StartRun(seed.ID); err != nil {
		log.Printf("swarm: 派发启动意图 %s 失败：%v", seed.ID, err)
	}
}

// swarmSeedProduced reports whether a seed direction declared any fact. It is
// the only progress signal the supervisor may read: a run that declared nothing
// did not advance the ledger, whatever its prose said.
func (s *Server) swarmSeedProduced(seed model.Intent) bool {
	return len(s.Store.ListFacts(seed.ID, 1)) > 0
}

// swarmAssessNow writes and dispatches the closer. It is the last automatic step
// before the operator: the closer either stamps the goal (which makes
// WorkFinished fire) or files the concrete blocker.
func (s *Server) swarmAssessNow(goal model.Goal) {
	if s.Lifecycle == nil {
		return
	}
	assess, err := s.Store.CreateIntent(s.swarmAssessIntent(goal))
	if err != nil {
		log.Printf("swarm: 登记收官判定失败：%v", err)
		s.swarmIdleRequest()
		return
	}
	if _, err := s.StartRun(assess.ID); err != nil {
		log.Printf("swarm: 派发收官判定 %s 失败：%v", assess.ID, err)
	}
}

func (s *Server) swarmHasLiveWork() bool {
	for _, in := range s.Store.ListIntents() {
		switch in.Status {
		case model.StatusPending, model.StatusClaimed, model.StatusRunning,
			model.StatusWaiting, model.StatusReviewing:
			return true
		}
	}
	for _, run := range s.Store.Runs() {
		if run.Status == model.RunRunning {
			return true
		}
	}
	return false
}

func (s *Server) swarmOpenGoal() (model.Goal, bool) {
	for _, g := range s.Store.Goals() {
		if !g.Closed && (!g.Met || g.ReceiptStale) {
			return g, true
		}
	}
	return model.Goal{}, false
}

// swarmProjectTexts reads the three project documents once and returns them
// with the source rows an intent records. It is shared by the seed and the
// closer so both name the same documents.
func (s *Server) swarmProjectTexts() (scope, goal, constraints string, sources []model.IntentSource) {
	for _, kind := range []string{store.DocumentScope, store.DocumentGoal, store.DocumentConstraints} {
		d, ok := s.Store.Document(kind)
		if !ok {
			continue
		}
		sources = append(sources, model.IntentSource{Kind: model.IntentSourceDocument, Document: kind})
		text := strings.TrimSpace(d.Text)
		switch kind {
		case store.DocumentScope:
			scope = text
		case store.DocumentGoal:
			goal = text
		case store.DocumentConstraints:
			constraints = text
		}
	}
	return scope, goal, constraints, sources
}

// swarmSeedIntent is deliberately thin. A route, a target list or a first move
// written here would be a hardcoded plan replacing the model's judgement; the
// only thing the control plane may say is "read the ledger and decide".
func (s *Server) swarmSeedIntent(goal model.Goal) model.Intent {
	_, _, constraints, sources := s.swarmProjectTexts()
	if constraints == "" {
		constraints = "沿用项目内置约束"
	}
	desc := "本意图没有预设路线：先读三份项目文档与共享信箱，判断当前最该推进的一步。" +
		"已有现场记录可接续时就接续；需要新方向时按登记要求写清来源、验收标准与适用约束；" +
		"确实无可推进时，写明卡在哪里、缺哪类证据。"
	if st := strings.TrimSpace(goal.Statement); st != "" {
		desc += "\n\n当前开放目标：" + st
	}
	return model.Intent{
		Title:       "读账本，确定目标的下一步",
		Description: desc,
		Constraints: constraints,
		Sources:     sources,
		SwarmSeed:   true,
	}
}

// swarmAssessIntent is the closer's brief: the one role that is handed the 起点
// and 终点 text, because judging the endpoint is its whole job. It is a
// container for a verdict, not a route: the model reads the ledger and decides
// whether the goal is reached, and has exactly one write (stamp with cited
// facts) plus the ordinary operator request.
func (s *Server) swarmAssessIntent(goal model.Goal) model.Intent {
	scope, _, constraints, sources := s.swarmProjectTexts()
	if constraints == "" {
		constraints = "沿用项目内置约束"
	}
	var b strings.Builder
	b.WriteString("本轮是收官判定，不是执行：只判断当前开放目标是否已经达成，不推进新工作、不登记新意图。\n")
	if scope != "" {
		b.WriteString("\n项目起点：\n" + scope + "\n")
	}
	b.WriteString("\n目标（终点）：\n")
	if st := strings.TrimSpace(goal.Statement); st != "" {
		b.WriteString(st + "\n")
	} else {
		b.WriteString("（项目文档里没有读到目标正文；按 goal_id " + goal.ID + " 核对账本）\n")
	}
	b.WriteString("\n内置约束：\n" + constraints + "\n")
	b.WriteString("\n判定：先按 ID 读账本里的事实、证据与意图产出，再逐条对照终点，不要用对话记忆代替账本。\n")
	b.WriteString("1. 已达成：调用 `POST $SAKER_AGENT/swarm/assess/complete`，body " +
		"`{\"goal_id\":\"" + goal.ID + "\",\"from\":[\"f_…\"],\"note\":\"这些证据为什么足够\"}`。" +
		"from 只能是你核对过的事实 ID，note 必须写理由。\n")
	b.WriteString("2. 未达成或卡住：不要盖章。把卡点写给操作员（`POST $SAKER_AGENT/messages`，`to=operator`），写清缺哪一步、缺哪类证据或哪项授权，然后结束本轮。\n")
	b.WriteString("3. 本轮不能登记、认领或派发意图；这些写入口对你关闭。\n")
	return model.Intent{
		Title:       "收官判定：目标是否达成",
		Description: b.String(),
		Constraints: constraints,
		Sources:     sources,
		SwarmAssess: true,
	}
}

// swarmIdleRequest is the operator-visible answer to "the peers converged and
// stopped". It is an inbox row, not a pause and not a fact: the project keeps
// its state and the operator decides what to authorize next.
func (s *Server) swarmIdleRequest() {
	if _, created, err := s.Store.EnsureIdleOperatorRequest(); err != nil {
		log.Printf("swarm: 写入操作员请求失败：%v", err)
	} else if created {
		s.routeAndDeliver()
	}
}

// swarmSettleIfDone is the project-level replacement for the commander's
// Settled hook. It uses the same predicate as the commander's round gate, so
// "finished" means the same thing in both modes: no open goal, nothing pending,
// claimed, running or waiting. An empty queue alone is not enough — a fresh
// engagement with an open goal and no directions yet is exactly the state the
// seed above handles.
func (s *Server) swarmSettleIfDone() {
	if !s.Store.WorkFinished() {
		return
	}
	s.AutoPause("目标已完成：项目自动暂停；新增工作后点「继续项目」重新派发")
}

// KickWork asks the scheduler for one pass. The hub calls it when a runtime
// switch (B on/off) changes who may dispatch, so the new owner of the next
// decision does not have to wait for the watchdog tick.
func (s *Server) KickWork() {
	if s == nil {
		return
	}
	s.pump()
}
