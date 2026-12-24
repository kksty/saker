package api

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"google.golang.org/protobuf/encoding/protojson"

	"github.com/kksty/saker/internal/aop"
	pb "github.com/kksty/saker/internal/aop/pb"
	_ "github.com/kksty/saker/internal/aop/types"
	"github.com/kksty/saker/internal/aopexec"
	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
)

var (
	observationPollInterval = 2 * time.Second
	observationIdleWindow   = 15 * time.Minute
	observationMaxWindow    = 6 * time.Hour
	observationPageSize     = 200
	observationReadTimeout  = 30 * time.Second
)

func (s *Server) startObservation(runID string, res executor.Result) {
	if s == nil || s.Store == nil {
		return
	}
	run, ok := s.Store.GetRun(runID)
	if !ok || run.Status == model.RunRunning {
		return
	}
	obs := observationFromResult(run, res)
	if _, err := s.Store.UpdateRun(runID, func(r *model.Run) {
		if r.Observation == nil {
			r.Observation = obs
		}
		child := obs.ChildUsage
		r.ChildUsage = &child
	}); err != nil {
		return
	}
	s.launchObservation(runID)
}

func (s *Server) launchObservation(runID string) {
	ctx, done, ok := s.beginObservation(runID)
	if !ok {
		return
	}
	go s.observeRun(ctx, done, runID)
}

func observationFromResult(run model.Run, res executor.Result) *model.RunObservation {
	cursor := res.ObservationCursor
	if len(res.Children) == 0 && res.ObservationStartKnown {
		cursor = res.ObservationStartCursor
	}
	obs := &model.RunObservation{
		Cursor:            cursor,
		ToolCalls:         append([]string{}, res.ParentToolCalls...),
		StartedAt:         time.Now(),
		Children:          map[string]model.ObservedChild{},
		SettledChildUsage: toModelChildUsage(res.ChildUsage),
		ChildUsage:        toModelChildUsage(res.ChildUsage),
		SettledTokens:     run.Tokens,
		SettledUsage:      run.Usage,
		SettledEvents:     run.Events,
	}
	for _, child := range res.Children {
		if child.SessionID == "" {
			continue
		}
		obs.Children[child.SessionID] = toModelChild(child)
	}
	return obs
}

func toModelChildUsage(u executor.ChildUsage) model.ChildUsage {
	return model.ChildUsage{
		Tokens: u.Tokens, InputTokens: u.InputTokens, OutputTokens: u.OutputTokens,
		CachedInputTokens: u.CachedInputTokens, CacheWriteTokens: u.CacheWriteTokens,
		UsageRequests: u.UsageRequests, UsageMissing: u.UsageMissing, UsageKnown: u.UsageKnown,
	}
}

func toModelChild(child executor.ChildSession) model.ObservedChild {
	out := model.ObservedChild{
		SessionID: child.SessionID, ParentToolCallID: child.ParentToolCallID,
		RunMode: child.RunMode, ContextMode: child.ContextMode,
		Ended: child.Ended, Closed: child.Closed,
		Usage: toModelChildUsage(child.Usage),
	}
	for _, turn := range child.Turns {
		out.Turns = append(out.Turns, model.ObservedTurn{
			ID: turn.ID, Generation: turn.Generation, Ended: turn.Ended,
			Usage: toModelChildUsage(turn.Usage),
		})
	}
	if len(out.Turns) == 0 && (child.Usage.Tokens != 0 || child.Usage.UsageRequests != 0) {
		out.Turns = append(out.Turns, model.ObservedTurn{Usage: toModelChildUsage(child.Usage)})
	}
	return out
}

func (s *Server) liveChildObserver(runID string) (func(executor.Event), func()) {
	state := &model.RunObservation{Children: make(map[string]model.ObservedChild)}
	return func(ev executor.Event) {
		if ev.SessionID == "" || ev.ParentSessionID == "" || ev.SessionID == ev.ParentSessionID {
			return
		}
		switch ev.Kind {
		case executor.KindSession, executor.KindSessionEnd, executor.KindTurnStart, executor.KindUsage, executor.KindTurnEnd:
		default:
			return
		}
		child, exists := state.Children[ev.SessionID]
		if !exists {
			child = model.ObservedChild{
				SessionID: ev.SessionID, ParentToolCallID: ev.ParentToolCallID,
				RunMode: ev.RunMode, ContextMode: ev.ContextMode,
			}
		}
		var turn *model.ObservedTurn
		switch ev.Kind {
		case executor.KindTurnStart, executor.KindUsage, executor.KindTurnEnd:
			turn = observationTurn(&child, ev)
		}
		applyObservedChildEvent(&child, ev, turn)
		state.Children[ev.SessionID] = child
		recomputeChildUsage(state)
		s.Store.PublishRunObservation(runID, cloneObservation(state))
	}, func() { s.Store.PublishRunObservation(runID, nil) }
}

func (s *Server) beginObservation(runID string) (context.Context, context.CancelFunc, bool) {
	ctx, cancel := context.WithCancel(context.Background())
	s.obsMu.Lock()
	defer s.obsMu.Unlock()
	if s.observations == nil {
		s.observations = map[string]context.CancelFunc{}
	}
	if _, exists := s.observations[runID]; exists {
		cancel()
		return nil, nil, false
	}
	s.observations[runID] = cancel
	return ctx, func() {
		s.obsMu.Lock()
		delete(s.observations, runID)
		s.obsMu.Unlock()
		cancel()
	}, true
}

func (s *Server) observeRun(ctx context.Context, done func(), runID string) {
	defer done()

	run, ok := s.Store.GetRun(runID)
	if !ok || run.Observation == nil || run.SessionID == "" {
		return
	}
	base, token, _, ok := s.hostForNode(run.Node)
	if !ok {
		s.stopObservation(runID, "运行所在节点没有可拨号的 AOP 宿主，迟到子会话终态保留为未知")
		return
	}

	journal, err := s.openObservationJournal(runID)
	if err != nil {
		s.stopObservation(runID, "运行事件日志打不开，迟到子会话终态保留为未知："+err.Error())
		return
	}
	defer func() { _ = journal.close() }()

	state, err := s.rebuildObservation(runID, run)
	if err != nil {
		s.stopObservation(runID, "重放迟到子会话记录失败："+err.Error())
		return
	}
	if err := s.commitObservation(runID, state); err != nil {
		s.stopObservation(runID, "写入子会话投影失败："+err.Error())
		return
	}

	client := aop.New(base, token)
	deadline := time.Now().Add(observationMaxWindow)
	idleSince := time.Now()
	lastRead := time.Now()
	for {
		if err := ctx.Err(); err != nil {
			return
		}
		readCtx, cancel := context.WithTimeout(ctx, observationReadTimeout)
		page, err := client.Events(readCtx, run.SessionID, state.Cursor, observationPageSize)
		cancel()
		if err != nil {
			if time.Since(lastRead) >= observationIdleWindow || time.Now().After(deadline) {
				s.stopObservation(runID, "补读迟到子会话事件失败："+err.Error())
				return
			}
			if !sleepContext(ctx, observationPollInterval) {
				return
			}
			continue
		}
		lastRead = time.Now()
		if len(page.Events) == 0 {
			if observationDrained(state) {
				state.Complete = true
				_ = s.commitObservation(runID, state)
				return
			}
			if time.Since(idleSince) >= observationIdleWindow || time.Now().After(deadline) {
				s.stopObservation(runID, "观察窗口结束时子会话仍未报告终态，保留为未知")
				return
			}
			if !sleepContext(ctx, observationPollInterval) {
				return
			}
			continue
		}
		idleSince = time.Now()
		for _, item := range page.Events {
			ev, decodeErr := decodeObservedEvent(item.Event)
			if decodeErr != nil {
				state.Cursor = item.Cursor
				continue
			}
			if applyErr := s.applyObservedEvent(journal, state, run.SessionID, ev, item.Cursor); applyErr != nil {
				s.stopObservation(runID, "写入迟到子会话事件失败："+applyErr.Error())
				return
			}
			state.Cursor = item.Cursor
		}
		if err := s.commitObservation(runID, state); err != nil {
			s.stopObservation(runID, "写入子会话投影失败："+err.Error())
			return
		}
	}
}

func sleepContext(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func observationDrained(o *model.RunObservation) bool {
	if o == nil || len(o.Children) == 0 {
		return true
	}
	for _, child := range o.Children {
		if !child.Closed {
			return false
		}
	}
	return true
}

func decodeObservedEvent(raw json.RawMessage) (*pb.Event, error) {
	var ev pb.Event
	if err := protojson.Unmarshal(raw, &ev); err != nil {
		return nil, err
	}
	return &ev, nil
}

func (s *Server) applyObservedEvent(journal *runJournal, state *model.RunObservation, parentSession string, ev *pb.Event, cursor string) error {
	sessionID := strings.TrimSpace(ev.GetSessionId())
	out := aopexec.EventOf(ev)
	if out.Kind == executor.KindToolCall && out.CallID != "" {
		if _, isChild := state.Children[sessionID]; !isChild && !observationOwnsCall(state, out.CallID) {
			state.ToolCalls = append(state.ToolCalls, out.CallID)
		}
	}
	if sessionID == "" || sessionID == parentSession {
		return nil
	}
	if _, delta := ev.GetPayload().(*pb.Event_MessageDelta); delta {
		return nil
	}
	identity := executor.EventIdentity(sessionID, ev.GetId())
	if identity == "" {
		return nil
	}
	if observationApplied(state, identity) {
		return nil
	}
	child, ok := state.Children[sessionID]
	if !ok {
		started := ev.GetSessionStarted()
		if started == nil || started.GetParentSessionId() != parentSession || !observationOwnsCall(state, started.GetParentToolCallId()) {
			state.Applied = append(state.Applied, identity)
			return nil
		}
		child = model.ObservedChild{
			SessionID: sessionID, ParentToolCallID: started.GetParentToolCallId(),
			RunMode: out.RunMode, ContextMode: out.ContextMode,
		}
	}
	out.ParentSessionID = parentSession
	out.ParentToolCallID = child.ParentToolCallID
	out.RunMode, out.ContextMode = child.RunMode, child.ContextMode
	var turn *model.ObservedTurn
	switch out.Kind {
	case executor.KindTurnStart, executor.KindUsage, executor.KindTurnEnd:
		turn = observationTurn(&child, out)
		out.TurnGeneration = turn.Generation
	}
	out.ObservationCursor = cursor
	if err := journal.append(out); err != nil {
		return err
	}
	applyObservedChildEvent(&child, out, turn)
	state.Children[sessionID] = child
	state.Applied = append(state.Applied, identity)
	state.BackfilledEvents++
	now := time.Now()
	state.LastAppliedAt = &now
	recomputeChildUsage(state)
	return nil
}

func observationTurn(child *model.ObservedChild, ev executor.Event) *model.ObservedTurn {
	turnID := strings.TrimSpace(ev.TurnID)
	if turnID == "" && ev.Kind != executor.KindTurnStart && len(child.Turns) > 0 {
		return &child.Turns[len(child.Turns)-1]
	}
	var latest *model.ObservedTurn
	for i := range child.Turns {
		if child.Turns[i].ID != turnID {
			continue
		}
		if latest == nil || child.Turns[i].Generation > latest.Generation {
			latest = &child.Turns[i]
		}
	}
	if ev.Kind == executor.KindTurnStart {
		if latest != nil && !latest.Ended {
			return latest
		}
		gen := 0
		if latest != nil {
			gen = latest.Generation + 1
		}
		child.Turns = append(child.Turns, model.ObservedTurn{ID: turnID, Generation: gen})
		return &child.Turns[len(child.Turns)-1]
	}
	if latest != nil {
		return latest
	}
	child.Turns = append(child.Turns, model.ObservedTurn{ID: turnID})
	return &child.Turns[len(child.Turns)-1]
}

func applyObservedChildEvent(child *model.ObservedChild, ev executor.Event, turn *model.ObservedTurn) {
	if ev.Kind == executor.KindSessionEnd {
		child.Ended = true
		child.Closed = true
		return
	}
	if turn == nil {
		return
	}
	switch ev.Kind {
	case executor.KindTurnStart:
		turn.Ended = false
		child.Ended = false
	case executor.KindUsage:
		addChildUsage(&turn.Usage, ev)
	case executor.KindTurnEnd:
		if observationUsageReported(ev) {
			setChildUsageFinal(&turn.Usage, ev)
		}
		turn.Ended = true
		child.Ended = true
	}
}

func addChildUsage(u *model.ChildUsage, ev executor.Event) {
	u.Tokens += ev.Tokens
	u.InputTokens += ev.InputTokens
	u.OutputTokens += ev.OutputTokens
	u.CachedInputTokens += ev.CachedInputTokens
	u.CacheWriteTokens += ev.CacheWriteTokens
	u.UsageRequests += ev.UsageRequests
	u.UsageMissing += ev.UsageMissing
	u.UsageKnown = u.UsageKnown || observationUsageReported(ev)
}

func setChildUsageFinal(u *model.ChildUsage, ev executor.Event) {
	u.Tokens = ev.Tokens
	u.InputTokens = ev.InputTokens
	u.OutputTokens = ev.OutputTokens
	u.CachedInputTokens = ev.CachedInputTokens
	u.CacheWriteTokens = ev.CacheWriteTokens
	if ev.UsageRequests > 0 {
		u.UsageRequests, u.UsageMissing = ev.UsageRequests, ev.UsageMissing
		u.UsageKnown = ev.UsageMissing < ev.UsageRequests
		return
	}
	if u.UsageRequests == 0 && observationUsageReported(ev) {
		u.UsageRequests = 1
	}
	u.UsageKnown = u.UsageKnown || observationUsageReported(ev)
}

func observationUsageReported(ev executor.Event) bool {
	return ev.UsageRequests > 0 || ev.Tokens > 0 || ev.InputTokens > 0 || ev.OutputTokens > 0 ||
		ev.CachedInputTokens > 0 || ev.CacheWriteTokens > 0
}

func recomputeChildUsage(state *model.RunObservation) {
	var total model.ChildUsage
	for id, child := range state.Children {
		var one model.ChildUsage
		for _, turn := range child.Turns {
			one.Tokens += turn.Usage.Tokens
			one.InputTokens += turn.Usage.InputTokens
			one.OutputTokens += turn.Usage.OutputTokens
			one.CachedInputTokens += turn.Usage.CachedInputTokens
			one.CacheWriteTokens += turn.Usage.CacheWriteTokens
			one.UsageRequests += turn.Usage.UsageRequests
			one.UsageMissing += turn.Usage.UsageMissing
			one.UsageKnown = one.UsageKnown || turn.Usage.UsageKnown
		}
		child.Usage = one
		state.Children[id] = child
		total.Tokens += one.Tokens
		total.InputTokens += one.InputTokens
		total.OutputTokens += one.OutputTokens
		total.CachedInputTokens += one.CachedInputTokens
		total.CacheWriteTokens += one.CacheWriteTokens
		total.UsageRequests += one.UsageRequests
		total.UsageMissing += one.UsageMissing
		total.UsageKnown = total.UsageKnown || one.UsageKnown
	}
	state.ChildUsage = total
}

func observationApplied(state *model.RunObservation, identity string) bool {
	for _, applied := range state.Applied {
		if applied == identity {
			return true
		}
	}
	return false
}

func observationOwnsCall(state *model.RunObservation, callID string) bool {
	callID = strings.TrimSpace(callID)
	if callID == "" {
		return false
	}
	for _, seen := range state.ToolCalls {
		if seen == callID {
			return true
		}
	}
	return false
}

func (s *Server) commitObservation(runID string, state *model.RunObservation) error {
	recomputeChildUsage(state)
	_, err := s.Store.UpdateRun(runID, func(r *model.Run) {
		obs := cloneObservation(state)
		r.Observation = obs
		child := state.ChildUsage
		r.ChildUsage = &child
		if n := len(state.Children); n > r.NativeSubagentCalls {
			r.NativeSubagentCalls = n
		}
		r.Events = state.SettledEvents + state.BackfilledEvents
		if activity := observationActivity(state); activity != "" {
			r.SessionActivity = activity
		}
		delta := childDelta(state)
		r.Tokens = state.SettledTokens + delta.Tokens
		usage := state.SettledUsage
		usage.InputTokens += delta.InputTokens
		usage.OutputTokens += delta.OutputTokens
		usage.CachedInputTokens += delta.CachedInputTokens
		usage.CacheWriteTokens += delta.CacheWriteTokens
		usage.TotalTokens += delta.Tokens
		usage.Requests += delta.UsageRequests
		usage.Missing += delta.UsageMissing
		r.Usage = usage
	})
	return err
}

func observationActivity(state *model.RunObservation) string {
	if state == nil || len(state.Children) == 0 {
		return ""
	}
	for _, child := range state.Children {
		if !child.Closed && !child.Ended {
			return executor.SessionActivityActive
		}
	}
	return executor.SessionActivityEnded
}

func childDelta(state *model.RunObservation) model.ChildUsage {
	cur, settled := state.ChildUsage, state.SettledChildUsage
	return model.ChildUsage{
		Tokens:            cur.Tokens - settled.Tokens,
		InputTokens:       cur.InputTokens - settled.InputTokens,
		OutputTokens:      cur.OutputTokens - settled.OutputTokens,
		CachedInputTokens: cur.CachedInputTokens - settled.CachedInputTokens,
		CacheWriteTokens:  cur.CacheWriteTokens - settled.CacheWriteTokens,
		UsageRequests:     cur.UsageRequests - settled.UsageRequests,
		UsageMissing:      cur.UsageMissing - settled.UsageMissing,
	}
}

func (s *Server) stopObservation(runID, reason string) {
	reason = strings.TrimSpace(reason)
	_, _ = s.Store.UpdateRun(runID, func(r *model.Run) {
		if r.Observation == nil {
			return
		}
		obs := cloneObservation(r.Observation)
		obs.Stopped = reason
		r.Observation = obs
		appendRunWarning(r, "迟到子会话终态未补齐："+reason)
	})
}

func (s *Server) rebuildObservation(runID string, run model.Run) (*model.RunObservation, error) {
	state := *run.Observation
	state.Children = cloneObservedChildren(state.Children)
	state.Applied = append([]string{}, state.Applied...)
	applied, _, late, err := s.scanObservationJournal(runID, run.SessionID)
	if err != nil {
		return nil, err
	}
	uncommittedCursor := ""
	for _, ev := range late {
		identity := executor.EventIdentity(ev.SessionID, ev.ID)
		if identity == "" || observationApplied(&state, identity) {
			continue
		}
		child, ok := state.Children[ev.SessionID]
		if !ok {
			if ev.Kind == executor.KindSession && ev.ParentSessionID == run.SessionID &&
				ev.ParentToolCallID != "" && !observationOwnsCall(&state, ev.ParentToolCallID) {
				state.ToolCalls = append(state.ToolCalls, ev.ParentToolCallID)
			}
			if ev.Kind != executor.KindSession || ev.ParentSessionID != run.SessionID ||
				!observationOwnsCall(&state, ev.ParentToolCallID) {
				continue
			}
			child = model.ObservedChild{
				SessionID: ev.SessionID, ParentToolCallID: ev.ParentToolCallID,
				RunMode: ev.RunMode, ContextMode: ev.ContextMode,
			}
		}
		var turn *model.ObservedTurn
		switch ev.Kind {
		case executor.KindTurnStart, executor.KindUsage, executor.KindTurnEnd:
			turn = observationTurn(&child, ev)
		}
		applyObservedChildEvent(&child, ev, turn)
		state.Children[ev.SessionID] = child
		state.Applied = append(state.Applied, identity)
		state.BackfilledEvents++
		if ev.ObservationCursor != "" {
			uncommittedCursor = ev.ObservationCursor
		}
	}
	for _, identity := range applied {
		if !observationApplied(&state, identity) {
			state.Applied = append(state.Applied, identity)
		}
	}
	if uncommittedCursor != "" {
		state.Cursor = uncommittedCursor
	}
	recomputeChildUsage(&state)
	return &state, nil
}

func cloneObservedChildren(in map[string]model.ObservedChild) map[string]model.ObservedChild {
	out := make(map[string]model.ObservedChild, len(in))
	for id, child := range in {
		child.Turns = append([]model.ObservedTurn{}, child.Turns...)
		out[id] = child
	}
	return out
}

func cloneObservation(in *model.RunObservation) *model.RunObservation {
	out := *in
	out.ToolCalls = append([]string{}, in.ToolCalls...)
	out.Applied = append([]string{}, in.Applied...)
	out.Children = cloneObservedChildren(in.Children)
	return &out
}

func (s *Server) scanObservationJournal(runID, parentSession string) (applied []string, lastCursor string, late []executor.Event, err error) {
	path := s.observationJournalPath(runID)
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, "", nil, nil
		}
		return nil, "", nil, err
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64*1024), 32<<20)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var ev executor.Event
		if json.Unmarshal([]byte(line), &ev) != nil {
			continue
		}
		if ev.SessionID == "" || ev.SessionID == parentSession {
			continue
		}
		if identity := executor.EventIdentity(ev.SessionID, ev.ID); identity != "" {
			applied = append(applied, identity)
		}
		if ev.ObservationCursor != "" {
			late = append(late, ev)
			lastCursor = ev.ObservationCursor
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, "", nil, err
	}
	return applied, lastCursor, late, nil
}

func (s *Server) observationJournalPath(runID string) string {
	if s.Store != nil {
		if run, ok := s.Store.GetRun(runID); ok && strings.TrimSpace(run.LogPath) != "" {
			return run.LogPath
		}
	}
	return filepath.Join(s.DataDir, "runs", runID+".jsonl")
}

func (s *Server) openObservationJournal(runID string) (*runJournal, error) {
	f, err := os.OpenFile(s.observationJournalPath(runID), os.O_APPEND|os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if info, statErr := f.Stat(); statErr == nil && info.Size() > 0 {
		if _, seekErr := f.Seek(-1, io.SeekEnd); seekErr == nil {
			var last [1]byte
			if _, readErr := f.Read(last[:]); readErr == nil && last[0] != '\n' {
				if _, writeErr := f.Write([]byte("\n")); writeErr != nil {
					_ = f.Close()
					return nil, writeErr
				}
			}
		}
	}
	return newRunJournal(f, s.redactJSONLine), nil
}

func (s *Server) resumeObservations() {
	if s == nil || s.Store == nil {
		return
	}
	for _, run := range s.Store.Runs() {
		if run.Observation == nil || run.Observation.Complete {
			continue
		}
		if run.Status == model.RunRunning {
			continue
		}
		if run.Observation.Stopped != "" {
			_, _ = s.Store.UpdateRun(run.ID, func(r *model.Run) {
				if r.Observation != nil {
					obs := cloneObservation(r.Observation)
					obs.Stopped = ""
					r.Observation = obs
				}
			})
		}
		s.launchObservation(run.ID)
	}
}
