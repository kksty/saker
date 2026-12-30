package aopexec

import (
	"context"
	"errors"
	"fmt"
	"github.com/kksty/saker/internal/aop/operation"
	"github.com/kksty/saker/internal/aop/tool"
	"github.com/kksty/saker/internal/aop/traffic"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/kksty/saker/internal/aop"
	pb "github.com/kksty/saker/internal/aop/pb"
	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
)

type Executor struct {
	BaseURL string
	Token   string
	Agent   string
	Timeout time.Duration
}

func (e *Executor) Name() string { return "aop(" + e.BaseURL + ")" }

func (e *Executor) Run(ctx context.Context, req executor.Request, emit func(executor.Event)) (executor.Result, error) {
	if strings.TrimSpace(e.BaseURL) == "" {
		return executor.Result{ExitCode: -1}, errors.New("AOP 节点缺地址：在 nodes.json 里写 \"aop\": \"http://host:port\"")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if e.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, e.Timeout)
		defer cancel()
	}

	client := aop.New(e.BaseURL, e.Token)
	conn, err := client.Dial(ctx)
	if err != nil {
		return executor.Result{ExitCode: -1}, err
	}
	defer conn.Close()

	sess, continued, err := e.session(ctx, conn, req)
	if err != nil {
		return executor.Result{ExitCode: -1}, err
	}

	if req.Purpose != "" && req.Purpose != "commander" {
		defer func() {
			cctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_ = conn.CloseSession(cctx, sess.GetId(), "saker: "+req.Purpose+" 一次性 run 结束")
		}()
	}

	closeUnstartedSession := func(why string) {
		if continued {
			return
		}
		cctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = conn.CloseSession(cctx, sess.GetId(), "saker: "+why)
		_ = os.Remove(markerPath(req.WorkDir))
	}

	skills, skillErr := skillPrompt(req.Skills, req.WorkDir)
	if skillErr != nil {
		closeUnstartedSession("技能读不到")
		return executor.Result{ExitCode: -1}, skillErr
	}
	host := e.sessionAgent(ctx, client, sess.GetNodeId())
	gotHost := strings.TrimSpace(host.WorkingDir) != ""
	fullPrompt, promptErr := promptFor(req.Prompt+skills, req.WorkDir, host.WorkingDir)
	if promptErr != nil {
		closeUnstartedSession("工作目录不在宿主里")
		return executor.Result{ExitCode: -1}, promptErr
	}

	cursor := ""
	if req.Resume {
		if m, ok := readMarker(req.WorkDir); ok {
			cursor = m.Cursor
		}
	}
	observationStart := cursor
	observationStartKnown := true
	if err := conn.Watch(ctx, sess.GetId(), cursor); err != nil {
		closeUnstartedSession("订阅事件失败")
		return executor.Result{ExitCode: -1}, err
	}
	defer func() { _ = conn.CancelWatch("saker: 回合结束") }()

	turnID := fmt.Sprintf("turn-%d", time.Now().UnixNano())
	rootAlias := ""
	maxTurns := req.MaxTurns
	if maxTurns < 0 {
		maxTurns = 0
	}
	if maxTurns > executor.MaxTurnsCap {
		maxTurns = executor.MaxTurnsCap
	}
	restoreHistory := false
	if continued && !host.ConnectedAt.IsZero() {
		createdAt, err := client.SessionCreatedAt(ctx, sess.GetId())
		if err != nil && !aop.IsConnectNotFound(err) {
			return executor.Result{ExitCode: -1}, err
		}
		restoreHistory = err == nil && createdAt.Before(host.ConnectedAt)
	}
	if restoreHistory {
		rotated, rebuildErr := e.rebuildFromHistory(ctx, conn, req, sess.GetId())
		if rebuildErr != nil {
			return executor.Result{ExitCode: -1}, fmt.Errorf("历史恢复失败：%w", rebuildErr)
		}
		sess = &pb.Session{Id: rotated, NodeId: sess.GetNodeId(), State: "open"}
		if watchErr := conn.Watch(ctx, rotated, ""); watchErr != nil {
			return executor.Result{ExitCode: -1}, fmt.Errorf("历史恢复后订阅失败：%w", watchErr)
		}
		observationStart = ""
		_ = writeMarker(req.WorkDir, marker{Node: req.Node, URL: e.BaseURL, Agent: sess.GetNodeId(), Session: rotated})
	}
	emit(executor.Event{Kind: executor.KindPrompt, SessionID: sess.GetId(), Role: "user", At: time.Now(), Text: fullPrompt})
	turnOpts := aop.TurnOptions{
		Continue:   continued,
		MaxTurns:   uint32(maxTurns),
		Eval:       req.Eval,
		Goal:       req.Goal,
		EvalRounds: req.EvalRounds,
		ToolEnv:    sessionToolEnv(req.WorkDir),
		WorkDir:    req.WorkDir,
	}
	receipt, err := conn.RunTurnOpts(ctx, sess.GetId(), turnID, fullPrompt, turnOpts)
	if err != nil {
		if continued && strings.Contains(err.Error(), "NOT_FOUND") {
			_ = os.Remove(markerPath(req.WorkDir))
			return executor.Result{ExitCode: -1, ResumeGone: true}, err
		}
		closeUnstartedSession("首轮提交失败")
		return executor.Result{ExitCode: -1}, err
	}
	if id := receipt.GetTurnId(); id != "" {
		turnID = id
	}
	publish := emit
	emit = func(ev executor.Event) {
		if ev.SessionID == "" {
			ev.SessionID = sess.GetId()
		}
		if rootAlias != "" && ev.SessionID == rootAlias {
			ev.SessionID = sess.GetId()
		}
		if ev.SessionID == sess.GetId() {
			ev.ParentSessionID = ""
			ev.ParentToolCallID = ""
		}
		publish(ev)
	}
	preserveMedia := func(ev *pb.Event, child *childSession) {
		turn := turnID
		if id := ev.GetTurnId(); id != "" {
			turn = id
		}
		media, err := mediaEvents(req.WorkDir, ev, turn)
		for _, item := range media {
			if child != nil {
				item.ParentSessionID = sess.GetId()
				item.ParentToolCallID = child.ParentToolCallID
				item.RunMode, item.ContextMode = child.RunMode, child.ContextMode
			}
			emit(item)
		}
		if err != nil {
			failure := executor.Event{Kind: executor.KindError, TurnID: turn, At: time.Now(), Text: truncate("媒体保全："+err.Error(), 400)}
			if child != nil {
				failure.ParentSessionID = sess.GetId()
				failure.ParentToolCallID = child.ParentToolCallID
				failure.RunMode, failure.ContextMode = child.RunMode, child.ContextMode
			}
			emit(failure)
		}
	}
	if req.Purpose == "" || req.Purpose == "commander" {
		_ = writeMarker(req.WorkDir, marker{Node: req.Node, URL: e.BaseURL, Agent: sess.GetNodeId(), Session: sess.GetId(), Turn: turnID})
		defer func() { updateMarkerCursor(req.WorkDir, conn.Cursor()) }()
	}

	res := executor.Result{Events: 1, ObservationStartCursor: observationStart, ObservationStartKnown: observationStartKnown}
	if !gotHost {
		res.Output = "宿主没有上报 agent 的工作目录（本轮按绝对工作目录下发）"
	}
	var deltas strings.Builder
	var lastMessage string
	children := make(map[string]*childSession)
	turnCalls := make(map[string]bool)
	type reasoningStream struct {
		text      strings.Builder
		turnID    string
		messageID string
		at        time.Time
	}
	reasoning := make(map[string]*reasoningStream)

	appendReasoning := func(sessionID, turnID, messageID string, at time.Time, text string) {
		stream := reasoning[sessionID]
		if stream == nil {
			if strings.TrimSpace(text) == "" {
				return
			}
			stream = &reasoningStream{}
			reasoning[sessionID] = stream
		}
		if stream.turnID == "" {
			stream.turnID = turnID
		}
		if stream.messageID == "" {
			stream.messageID = messageID
		}
		if !at.IsZero() {
			stream.at = at
		}
		stream.text.WriteString(text)
	}
	replaceReasoning := func(sessionID, turnID, messageID string, at time.Time, text string) {
		if strings.TrimSpace(text) == "" {
			return
		}
		stream := reasoning[sessionID]
		if stream == nil {
			stream = &reasoningStream{}
			reasoning[sessionID] = stream
		}
		stream.text.Reset()
		stream.text.WriteString(text)
		if turnID != "" {
			stream.turnID = turnID
		}
		if messageID != "" {
			stream.messageID = messageID
		}
		if !at.IsZero() {
			stream.at = at
		}
	}
	flushReasoning := func(sessionID, fallbackTurn, fallbackMessage string, fallbackAt time.Time, parent *childSession) {
		stream := reasoning[sessionID]
		if stream == nil {
			return
		}
		delete(reasoning, sessionID)
		text := strings.TrimSpace(stream.text.String())
		if text == "" {
			return
		}
		turnID := stream.turnID
		if turnID == "" {
			turnID = fallbackTurn
		}
		messageID := stream.messageID
		if messageID == "" {
			messageID = fallbackMessage
		}
		at := stream.at
		if at.IsZero() {
			at = fallbackAt
		}
		if at.IsZero() {
			at = time.Now()
		}
		out := executor.Event{
			Kind:      executor.KindReasoning,
			Role:      "assistant",
			SessionID: sessionID,
			TurnID:    turnID,
			MessageID: messageID,
			Text:      text,
			At:        at,
		}
		if parent != nil {
			out.ParentSessionID = sess.GetId()
			out.ParentToolCallID = parent.ParentToolCallID
			out.RunMode, out.ContextMode = parent.RunMode, parent.ContextMode
		}
		res.Events++
		emit(out)
	}
	flushAllReasoning := func(at time.Time) {
		for sessionID := range reasoning {
			var parent *childSession
			if sessionID != sess.GetId() {
				parent = children[sessionID]
			}
			flushReasoning(sessionID, "", "", at, parent)
		}
	}

	finishTurn := func(ev *pb.Event) {
		flushReasoning(sess.GetId(), ev.GetTurnId(), "", emittedAt(ev), nil)
		if lastMessage == "" && deltas.Len() > 0 {
			msg := executor.Event{Kind: executor.KindMessage, Role: "assistant", Text: truncate(deltas.String(), 400), At: time.Now()}
			res.Events++
			absorb(&res, msg)
			emit(msg)
		}
		end := event(ev)
		end.SessionActivity = childrenActivity(children)
		res.Events++
		absorb(&res, end)
		emit(end)
	}

	isChild := func(ev *pb.Event) bool {
		sid := ev.GetSessionId()
		return sid != "" && sid != sess.GetId() && children[sid] != nil
	}

	childEvent := func(ev *pb.Event) (executor.Event, *childSession, bool) {
		child := children[ev.GetSessionId()]
		if child == nil {
			return executor.Event{}, nil, false
		}
		out := event(ev)
		out.ParentSessionID = sess.GetId()
		out.ParentToolCallID = child.ParentToolCallID
		out.RunMode, out.ContextMode = child.RunMode, child.ContextMode
		return out, child, true
	}

	accept := func(ev *pb.Event) bool {
		if started := ev.GetSessionStarted(); started != nil {
			switch {
			case started.GetParentSessionId() == sess.GetId() &&
				ev.GetSessionId() != "" && ev.GetSessionId() != sess.GetId():
				if call := started.GetParentToolCallId(); call != "" && turnCalls[call] {
					if _, exists := children[ev.GetSessionId()]; !exists {
						runMode, contextMode := delegationModes(ev)
						children[ev.GetSessionId()] = &childSession{
							SessionID: ev.GetSessionId(), ParentToolCallID: call,
							RunMode: runMode, ContextMode: contextMode,
						}
					}
				}
			case ev.GetSessionId() == sess.GetId() && started.GetParentSessionId() != "":
				rootAlias = started.GetParentSessionId()
			default:
				if parent := children[started.GetParentSessionId()]; parent != nil {
					if call := started.GetParentToolCallId(); call != "" &&
						ev.GetSessionId() != "" && ev.GetSessionId() != sess.GetId() {
						if _, exists := children[ev.GetSessionId()]; !exists {
							runMode, contextMode := delegationModes(ev)
							children[ev.GetSessionId()] = &childSession{
								SessionID: ev.GetSessionId(), ParentToolCallID: call,
								RunMode: runMode, ContextMode: contextMode,
							}
						}
					}
				}
			}
		}
		sid := ev.GetSessionId()
		if sid == "" {
			return belongsToTurn(ev, sess.GetId(), turnID)
		}
		if sid == rootAlias {
			return ev.GetTurnId() == turnID && belongsToTurn(ev, sid, turnID)
		}
		if sid == sess.GetId() {
			return belongsToTurn(ev, sess.GetId(), turnID)
		}
		_, ok := children[sid]
		return ok
	}

	noteObservation := func() {
		res.ObservationCursor = conn.Cursor()
		calls := make([]string, 0, len(turnCalls))
		for id := range turnCalls {
			calls = append(calls, id)
		}
		sort.Strings(calls)
		res.ParentToolCalls = calls
	}

	finish := func() (executor.Result, error) {
		noteObservation()
		foldChildren(&res, children)
		res.Output = droppedNote(conn, res.Output)
		return res, nil
	}

	for {
		select {
		case <-ctx.Done():
			stopCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = conn.CancelTurn(stopCtx, sess.GetId(), turnID, "saker: 取消")
			cancel()
			flushAllReasoning(time.Now())
			canceledEvent := func(ev *pb.Event) {
				res.Events++
				if isChild(ev) {
					ce, child, _ := childEvent(ev)
					child.observe(ce)
					ce.TurnGeneration = child.generationFor(ce.TurnID)
					if activityEvent(ce.Kind) {
						ce.SessionActivity = childrenActivity(children)
					}
					if ce.Kind == executor.KindJudgeUsage {
						absorb(&res, ce)
					}
					emit(ce)
					return
				}
				if call := ev.GetToolCall().GetId(); call != "" {
					turnCalls[call] = true
				}
				absorb(&res, event(ev))
				emit(event(ev))
			}
			drain(conn, accept, func(ev *pb.Event) bool {
				return ev.GetTurnEnded() != nil && ev.GetSessionId() == sess.GetId()
			}, 2*time.Second, canceledEvent)
			if res.StopReason == "" {
				res.StopReason = "canceled"
			}
			stopped := executor.StoppedCauseOf(ctx)
			if executor.StopEndsChildren(req.Purpose, stopped.Cause) {
				why := "saker: 运行已停止"
				if stopped.Cause != "" {
					why += "（" + stopped.Cause + "）"
				}
				childCtx, cancelChildren := context.WithTimeout(context.Background(), 5*time.Second)
				err := endChildSessions(childCtx, client, conn, accept, sess.GetId(), continued, children, why, canceledEvent)
				cancelChildren()
				if err != nil {
					report := truncate("停止时没能结束子会话（意图 "+req.IntentID+"）："+err.Error(), 600)
					emit(executor.Event{Kind: executor.KindError, At: time.Now(), Text: report, Warning: report})
				}
			}
			noteObservation()
			foldChildren(&res, children)
			res.Output = droppedNote(conn, res.Output)
			return res, ctx.Err()

		case ev, ok := <-conn.Events():
			if !ok {
				flushAllReasoning(time.Now())
				res.Output = droppedNote(conn, res.Output)
				res.FailureClass = aop.DisconnectClass(conn.ReadError())
				noteObservation()
				foldChildren(&res, children)
				return res, errors.New(aop.DisconnectReason(conn.ReadError()))
			}
			if !accept(ev) {
				continue
			}
			if isChild(ev) {
				ce, child, _ := childEvent(ev)
				switch p := ev.GetPayload().(type) {
				case *pb.Event_MessageDelta:
					if r := messageDeltaReasoning(p.MessageDelta); r != "" {
						appendReasoning(ce.SessionID, ce.TurnID, p.MessageDelta.GetMessageId(), emittedAt(ev), r)
					}
					continue
				case *pb.Event_Message:
					if p.Message.GetRole() == "assistant" {
						replaceReasoning(ce.SessionID, ce.TurnID, ce.MessageID, emittedAt(ev), contentReasoning(p.Message.GetContent()))
					}
				}
				flushReasoning(ce.SessionID, ce.TurnID, ce.MessageID, emittedAt(ev), child)
				preserveMedia(ev, child)
				res.Events++
				child.observe(ce)
				ce.TurnGeneration = child.generationFor(ce.TurnID)
				if activityEvent(ce.Kind) {
					ce.SessionActivity = childrenActivity(children)
				}
				if ce.Kind == executor.KindJudgeUsage {
					absorb(&res, ce)
				}
				emit(ce)
				continue
			}
			switch p := ev.GetPayload().(type) {
			case *pb.Event_MessageDelta:
				if r := messageDeltaReasoning(p.MessageDelta); r != "" {
					appendReasoning(sess.GetId(), ev.GetTurnId(), p.MessageDelta.GetMessageId(), emittedAt(ev), r)
					continue
				}
				deltas.WriteString(messageDeltaText(p.MessageDelta))
				continue
			case *pb.Event_Message:
				if p.Message.GetRole() == "assistant" {
					replaceReasoning(sess.GetId(), ev.GetTurnId(), p.Message.GetId(), emittedAt(ev), contentReasoning(p.Message.GetContent()))
					if t := contentText(p.Message.GetContent()); t != "" {
						lastMessage = t
					}
				}
			case *pb.Event_ToolCall:
				if p.ToolCall.GetId() != "" {
					turnCalls[p.ToolCall.GetId()] = true
				}
			case *pb.Event_TurnEnded:
				finishTurn(ev)
				return finish()
			}
			flushReasoning(sess.GetId(), ev.GetTurnId(), "", emittedAt(ev), nil)
			preserveMedia(ev, nil)
			if ev.GetError() != nil {
				res.Events++
				absorb(&res, event(ev))
				emit(event(ev))
				continue
			}
			res.Events++
			absorb(&res, event(ev))
			emit(event(ev))
		}
	}
}

func activityEvent(kind string) bool {
	switch kind {
	case executor.KindSession, executor.KindTurnStart, executor.KindTurnEnd, executor.KindSessionEnd:
		return true
	}
	return false
}

func belongsToTurn(ev *pb.Event, sessionID, turnID string) bool {
	if ext := ev.GetExtension(); ext != nil && ext.MessageIs(new(traffic.Flow)) {
		return ev.GetSessionId() == sessionID && ev.GetTurnId() == turnID && sessionID != "" && turnID != ""
	}
	return (ev.GetSessionId() == "" || ev.GetSessionId() == sessionID) && (ev.GetTurnId() == "" || ev.GetTurnId() == turnID)
}

func (e *Executor) session(ctx context.Context, conn *aop.Conn, req executor.Request) (*pb.Session, bool, error) {
	if req.Resume {
		m, ok := readMarker(req.WorkDir)
		if !ok {
			return nil, false, ErrNoSession
		}
		if m.URL != e.BaseURL {
			return nil, false, fmt.Errorf("这个 case 的 AOP 会话属于 %s，不是 %s", m.URL, e.BaseURL)
		}
		selected := m.Agent
		if e.Agent != "" || selected == "" {
			var err error
			selected, err = aop.New(e.BaseURL, e.Token).NodeID(ctx, e.Agent)
			if err != nil {
				return nil, false, err
			}
		}
		if m.Agent != "" && m.Agent != selected {
			return nil, false, fmt.Errorf("这个 case 的 AOP 会话跑在 agent %q 上，不是 %q", m.Agent, selected)
		}
		node := m.Agent
		if node == "" {
			node = selected
		}
		return &pb.Session{Id: m.Session, NodeId: node, State: "open"}, true, nil
	}

	if old, ok := readMarker(req.WorkDir); ok && old.URL == e.BaseURL {
		_ = conn.CloseSession(ctx, old.Session, "saker: 重派")
	}
	title := "saker"
	if req.IntentID != "" {
		title = "saker: " + req.IntentID
	}
	workDir := req.WorkDir
	if abs, err := filepath.Abs(workDir); err == nil {
		workDir = abs
	}
	nodeID, err := aop.New(e.BaseURL, e.Token).NodeID(ctx, e.Agent)
	if err != nil {
		return nil, false, err
	}
	sess, err := conn.OpenSession(ctx, nodeID, title, workDir)
	if err != nil {
		return nil, false, err
	}
	if req.Purpose == "" {
		if err := writeMarker(req.WorkDir, marker{URL: e.BaseURL, Agent: sess.GetNodeId(), Session: sess.GetId()}); err != nil {
			log.Printf("写入 aop 会话标记失败（本轮 steer/resume 将不可用）：%v", err)
		}
	}
	return sess, false, nil
}

func (e *Executor) sessionAgent(ctx context.Context, c *aop.Client, nodeID string) aop.Agent {
	if nodeID == "" {
		nodeID = e.Agent
	}
	if nodeID == "" {
		return aop.Agent{}
	}
	agents, err := c.Agents(ctx)
	if err != nil {
		return aop.Agent{}
	}
	a, _ := aop.Find(agents, nodeID)
	return a
}

var ErrNoSession = errors.New("要续话，但这个 case 没有 AOP 会话（.saker/aop-session.json）")

func skillPrompt(paths []string, workDir string) (string, error) {
	if len(paths) == 0 {
		return "", nil
	}
	var b strings.Builder
	seen := make(map[string]bool, len(paths))
	for _, p := range paths {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		target := p
		if !filepath.IsAbs(target) && workDir != "" {
			target = filepath.Join(workDir, target)
		}
		target = filepath.Clean(target)
		if seen[target] {
			continue
		}
		seen[target] = true
		info, err := os.Stat(target)
		if err != nil {
			return "", fmt.Errorf("AOP 节点读不到技能 %s：%w", p, err)
		}
		if !info.Mode().IsRegular() || info.Size() == 0 {
			return "", fmt.Errorf("技能文件为空或不是普通文件：%s", p)
		}
		fmt.Fprintf(&b, "\n\n本轮选定的技能文件：`%s`。执行前读取完整契约，附属资源相对该文件所在目录解析。", p)
	}
	return b.String(), nil
}

func promptFor(prompt, workDir, hostDir string) (string, error) {
	if strings.TrimSpace(workDir) == "" {
		return prompt, nil
	}
	abs := workDir
	if a, err := filepath.Abs(workDir); err == nil {
		abs = a
	}

	var b strings.Builder
	b.WriteString(prompt)
	b.WriteString("\n\n## 工作目录\n")
	if strings.TrimSpace(hostDir) == "" {
		b.WriteString("本轮的工作目录是 `" + abs + "`。\n")
		b.WriteString("本轮文件与交接产物保存在此目录；工具的相对路径由会话工作目录解析。\n")
		return b.String(), nil
	}

	rel, err := filepath.Rel(hostDir, abs)
	if err != nil {
		return "", fmt.Errorf("宿主工作目录 %s 与本轮 case %s 不在同一个卷上：AOP 节点要求 case 在宿主的工作目录里面", hostDir, abs)
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("宿主的工作目录是 %s，不包含本轮 case %s：把宿主起在实例根（saker 的 --data 目录）上，或给这个意图换一个节点", hostDir, abs)
	}
	rel = filepath.ToSlash(rel)
	b.WriteString("本轮的工作目录是 `" + abs + "`（宿主进程目录 `" + hostDir + "` 下的 `" + rel + "`）。\n")
	b.WriteString("本轮文件与交接产物保存在此目录；工具的相对路径由会话工作目录解析。\n")
	return b.String(), nil
}

func drain(conn *aop.Conn, ours func(*pb.Event) bool, stop func(*pb.Event) bool, d time.Duration, emit func(*pb.Event)) {
	deadline := time.After(d)
	for {
		select {
		case ev, ok := <-conn.Events():
			if !ok {
				return
			}
			if !ours(ev) {
				continue
			}
			emit(ev)
			if stop != nil && stop(ev) {
				return
			}
		case <-deadline:
			return
		}
	}
}

func droppedNote(conn *aop.Conn, out string) string {
	if n := conn.Dropped(); n > 0 {
		note := fmt.Sprintf("AOP 通道丢了 %d 个事件（消费太慢）", n)
		if out == "" {
			return note
		}
		return out + "；" + note
	}
	return out
}

func absorb(res *executor.Result, ev executor.Event) {
	judge := executor.JudgeOf(ev.Emitter)
	if judge == "" && ev.Kind == executor.KindJudgeUsage {
		judge = ev.Judge
	}
	if judge != "" && (ev.Kind == executor.KindUsage || ev.Kind == executor.KindJudgeUsage) {
		absorbJudgeUsage(res, judge, ev)
		return
	}
	if ev.ContextWindow > 0 {
		res.ContextWindow = ev.ContextWindow
	}
	if ev.ContextTokens > 0 {
		res.FinalContextTokens = ev.ContextTokens
		if ev.ContextTokens > res.ContextTokens {
			res.ContextTokens = ev.ContextTokens
		}
	}
	switch ev.Kind {
	case executor.KindTurnEnd:
		res.StopReason = ev.StopReason
		res.IsError = ev.NotOK()
		if usageReported(ev) {
			res.Tokens = ev.Tokens
			res.InputTokens, res.OutputTokens = ev.InputTokens, ev.OutputTokens
			res.CachedInputTokens, res.CacheWriteTokens = ev.CachedInputTokens, ev.CacheWriteTokens
			res.UsageSource = executor.UsageFromTurnFinal
		}
		if ev.UsageRequests > 0 {
			res.UsageRequests, res.UsageMissing = ev.UsageRequests, ev.UsageMissing
			res.UsageKnown = ev.UsageMissing < ev.UsageRequests
		} else if usageReported(ev) {
			res.UsageKnown = true
		}
	case executor.KindUsage:
		if usageReported(ev) && res.UsageSource == "" {
			res.UsageSource = executor.UsageFromObservedCalls
		}
		res.Tokens += ev.Tokens
		res.InputTokens += ev.InputTokens
		res.OutputTokens += ev.OutputTokens
		res.CachedInputTokens += ev.CachedInputTokens
		res.CacheWriteTokens += ev.CacheWriteTokens
		res.UsageRequests += ev.UsageRequests
		res.UsageMissing += ev.UsageMissing
		res.UsageKnown = res.UsageKnown || ev.UsageMissing < ev.UsageRequests || ev.Tokens > 0 || ev.InputTokens > 0 || ev.OutputTokens > 0 || ev.CachedInputTokens > 0 || ev.CacheWriteTokens > 0
	case executor.KindError:
		res.IsError = true
		if res.StopReason == "" {
			res.StopReason = "error"
		}
	case executor.KindStatus:
		if ev.EvalRound > res.EvalRounds {
			res.EvalRounds = ev.EvalRound
		}
		if ev.EvalMaxRounds > res.EvalMaxRounds {
			res.EvalMaxRounds = ev.EvalMaxRounds
		}
		if ev.EvalPass != nil {
			res.EvalPass = ev.EvalPass
			res.EvalReason = ev.EvalReason
		}
		if ev.State != "" {
			res.LastState = ev.State
		}
		if ev.Compact != nil {
			if ev.Compact.Error != "" {
				res.CompactError = ev.Compact.Error
				res.CompactionUnknown = true
			} else {
				res.Compacted = true
				res.CompactionUnknown = false
				res.CompactBefore = ev.Compact.TokensBefore
				res.CompactAfter = ev.Compact.TokensAfter
				res.CompactKept = ev.Compact.KeptMessages
				res.FinalContextTokens = 0
			}
		} else if executor.IsCompactionState(ev.State) {
			res.CompactionUnknown = true
		}
	case executor.KindMessage:
		if ev.Role == "assistant" && ev.Text != "" {
			res.Text = ev.Text
		}
	}
}

func absorbJudgeUsage(res *executor.Result, judge string, ev executor.Event) {
	dst := &res.JudgeJEV
	if judge == executor.JudgeLLM {
		dst = &res.JudgeLLM
	}
	total, in, out := ev.Total, ev.Input, ev.Output
	if total == 0 && ev.Tokens != 0 {
		total = ev.Tokens
	}
	if in == 0 && ev.InputTokens != 0 {
		in = ev.InputTokens
	}
	if out == 0 && ev.OutputTokens != 0 {
		out = ev.OutputTokens
	}
	dst.Tokens += total
	dst.InputTokens += in
	dst.OutputTokens += out
	dst.Calls++
}

func event(ev *pb.Event) executor.Event {
	out := executor.Event{ID: ev.GetId(), TurnID: ev.GetTurnId(), Kind: executor.KindRaw, At: time.Now(), SessionID: ev.GetSessionId(), Emitter: ev.GetEmitter(), Raw: rawJSON(ev)}
	if ext := ev.GetExtension(); ext != nil && ext.MessageIs(new(traffic.Flow)) {
		value := new(traffic.Flow)
		if err := ext.UnmarshalTo(value); err != nil {
			out.Kind, out.Text = executor.KindError, "HTTP 观察事件解码失败："+err.Error()
		} else {
			out.Kind, out.NativeFlow, out.NativeEventID = "http", value, ev.GetId()
			if value.Timestamp != nil {
				out.At = value.Timestamp.AsTime()
			}
			out.Text = truncate(value.GetRequest().GetMethod()+" "+value.GetRequest().GetUrl(), 400)
			for _, sidecar := range ev.Extensions {
				if sidecar.MessageIs(new(operation.Ref)) {
					ref := new(operation.Ref)
					if sidecar.UnmarshalTo(ref) == nil {
						out.NativeOperation = ref
					}
				}
			}
		}
		return out
	}
	if ext := ev.GetExtension(); ext != nil && ext.MessageIs(new(tool.Artifact)) {
		value := new(tool.Artifact)
		if err := ext.UnmarshalTo(value); err != nil {
			out.Kind, out.Text = executor.KindError, "原生结果解码失败："+err.Error()
		} else {
			out.Kind, out.Tool, out.Text = "artifact", value.Tool, value.Kind
			out.Native, out.NativeEventID = value, ev.GetId()
		}
		return out
	}
	if audit, ok := decodeGuardrail(ev); ok {
		out.Kind = audit.Kind
		out.GuardrailAction = audit.Action
		out.GuardrailReason = audit.Reason
		out.GuardrailTool = audit.Tool
		out.GuardrailState = audit.State
		out.GuardrailCallID = audit.CallID
		out.GuardrailOperationID = audit.OperationID
		out.GuardrailExpiresAt = audit.ExpiresAt
		out.GuardrailResolutionSource = audit.ResolutionSource
		out.Text = audit.Text
	}
	if ts := ev.GetEmittedAt(); ts != nil {
		out.At = ts.AsTime()
	}
	switch p := ev.GetPayload().(type) {
	case *pb.Event_SessionStarted:
		out.Kind = executor.KindSession
		out.Text = truncate(p.SessionStarted.GetModel(), 400)
		out.ParentSessionID = p.SessionStarted.GetParentSessionId()
		out.ParentToolCallID = p.SessionStarted.GetParentToolCallId()
		out.RunMode, out.ContextMode = delegationModes(ev)
	case *pb.Event_SessionEnded:
		out.Kind = executor.KindSessionEnd
		out.Text = truncate(p.SessionEnded.GetReason(), 400)
	case *pb.Event_TurnStarted:
		out.Kind = executor.KindTurnStart
	case *pb.Event_TurnEnded:
		te := p.TurnEnded
		out.Kind = executor.KindTurnEnd
		out.StopReason = te.GetStopReason()
		out.OK = executor.BoolPtr(te.GetError() == nil)
		fillUsage(&out, te.GetUsage())
		out.ContextTokens = int(te.GetContextTokens())
		if out.ContextTokens == 0 {
			out.ContextTokens = int(te.GetUsage().GetDetail()["context_tokens"])
		}
		out.ContextWindow = int(te.GetUsage().GetDetail()["context_window"])
		out.Text = truncate(out.StopReason, 400)
		if e := te.GetError(); e != nil {
			out.Text = truncate(out.StopReason+" "+e.GetCode()+" "+e.GetMessage(), 400)
		}
	case *pb.Event_Message:
		out.Kind, out.Role = executor.KindMessage, p.Message.GetRole()
		out.MessageID = p.Message.GetId()
		out.Text = truncate(contentText(p.Message.GetContent()), 400)
	case *pb.Event_ToolCall:
		out.Kind = executor.KindToolCall
		out.Tool = p.ToolCall.GetName()
		out.CallID = p.ToolCall.GetId()
		out.Text = truncate(strings.TrimSpace(p.ToolCall.GetName()+" "+p.ToolCall.GetKind()), 400)
		out.Raw, out.Warning = executor.PlainToolArguments(rawJSON(ev))
	case *pb.Event_ToolResult:
		out.Kind = executor.KindToolResult
		out.Tool = p.ToolResult.GetName()
		out.OK = executor.BoolPtr(!p.ToolResult.GetIsError())
		out.DurationMs = int(p.ToolResult.GetDurationMs())
		out.CallID = p.ToolResult.GetCallId()
		out.Text = truncate(contentText(p.ToolResult.GetOutput()), 400)
	case *pb.Event_Usage:
		if judge := executor.JudgeOf(ev.GetEmitter()); judge != "" {
			out.Kind, out.Judge = executor.KindJudgeUsage, judge
			u := p.Usage
			out.Input = int(u.GetInputTokens())
			out.Output = int(u.GetOutputTokens())
			out.Total = int(u.GetTotalTokens())
			return out
		}
		out.Kind = executor.KindUsage
		fillUsage(&out, p.Usage)
		out.ContextTokens = int(p.Usage.GetDetail()["context_tokens"])
		out.ContextWindow = int(p.Usage.GetDetail()["context_window"])
	case *pb.Event_Error:
		out.Kind = executor.KindError
		out.Text = truncate(strings.TrimSpace(p.Error.GetCode()+" "+p.Error.GetMessage()), 400)
	case *pb.Event_Status:
		out.Kind = executor.KindStatus
		out.State = truncate(p.Status.GetState(), 400)
		out.Text = out.State
		if detail, ok := findEvalDetail(ev); ok {
			out.EvalRound, out.EvalMaxRounds = detail.Round, detail.MaxRounds
			out.EvalPass = detail.Pass
			out.EvalReason = truncate(detail.Reason, 400)
			out.EvalError = truncate(detail.Error, 400)
			out.Text = truncate(evalStatusText(out.State, detail), 400)
		}
		if detail, ok := findCompactDetail(ev); ok {
			out.Compact = &executor.CompactInfo{
				Error:        detail.Error,
				KeptMessages: int(detail.KeptMessages),
				TokensBefore: int(detail.TokensBefore),
				TokensAfter:  int(detail.TokensAfter),
			}
			out.Text = truncate(compactStatusText(out.State, detail), 400)
		}
	}
	return out
}

func fillUsage(out *executor.Event, u *pb.TokenUsage) {
	if u == nil {
		return
	}
	out.InputTokens = int(u.GetInputTokens())
	out.OutputTokens = int(u.GetOutputTokens())
	out.Tokens = model.ReportedTokenTotal(int(u.GetTotalTokens()), out.InputTokens, out.OutputTokens)
	out.CachedInputTokens = int(u.GetDetail()["cache_read"])
	out.CacheWriteTokens = int(u.GetDetail()["cache_write"])
	out.UsageRequests = int(u.GetDetail()["requests"])
	out.UsageMissing = int(u.GetDetail()["usage_missing"])
}

func rawJSON(ev *pb.Event) []byte {
	clone := proto.CloneOf(ev)
	clone.Extensions = nil
	if clone.GetExtension() != nil {
		clone.Payload = nil
	}
	raw, err := protojson.MarshalOptions{UseProtoNames: true}.Marshal(clone)
	if err != nil {
		return nil
	}
	return raw
}

func mediaEvents(workdir string, ev *pb.Event, turnID string) ([]executor.Event, error) {
	switch ev.GetPayload().(type) {
	case *pb.Event_Message, *pb.Event_ToolResult:
	default:
		return nil, nil
	}
	media, err := PreserveMedia(workdir, ev)
	out := make([]executor.Event, 0, len(media))
	for _, item := range media {
		event := item.Event(ev)
		event.TurnID = turnID
		out = append(out, event)
	}
	return out, err
}

func contentText(items []*pb.Content) string {
	var b strings.Builder
	for _, item := range items {
		if item == nil {
			continue
		}
		if t := item.GetText(); t != nil {
			b.WriteString(t.GetText())
		}
	}
	return b.String()
}

func contentReasoning(items []*pb.Content) string {
	var b strings.Builder
	for _, item := range items {
		if item == nil {
			continue
		}
		if r := item.GetReasoning(); r != nil {
			b.WriteString(r.GetText())
		}
	}
	return b.String()
}

func messageDeltaReasoning(delta *pb.MessageDelta) string {
	if delta == nil {
		return ""
	}
	if r := delta.GetReasoning(); r != "" {
		return r
	}
	if content := delta.GetContent(); content != nil {
		if r := content.GetReasoning(); r != nil {
			return r.GetText()
		}
	}
	return ""
}

func messageDeltaText(delta *pb.MessageDelta) string {
	if delta == nil {
		return ""
	}
	if t := delta.GetText(); t != "" {
		return t
	}
	if content := delta.GetContent(); content != nil {
		if t := content.GetText(); t != nil {
			return t.GetText()
		}
	}
	return ""
}

func emittedAt(ev *pb.Event) time.Time {
	if ts := ev.GetEmittedAt(); ts != nil {
		return ts.AsTime()
	}
	return time.Time{}
}

func truncate(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

func EventOf(ev *pb.Event) executor.Event { return event(ev) }
