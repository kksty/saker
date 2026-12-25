package main

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/kksty/saker/internal/aopexec"
	"github.com/kksty/saker/internal/api"
	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/ioa"
	"github.com/kksty/saker/internal/model"
)

const (
	intentSentinelPrefix    = "saker:intent:"
	commanderSentinelPrefix = "saker:commander:"
	operatorSentinelPrefix  = "saker:operator:"
)

func commanderSentinel(projectID string) string { return commanderSentinelPrefix + projectID }
func operatorSentinel(projectID string) string  { return operatorSentinelPrefix + projectID }

func senderSource(from, projectID string) string {
	from = strings.TrimSpace(from)
	switch {
	case from == collab.CommanderID && strings.TrimSpace(projectID) != "":
		return commanderSentinel(projectID)
	case from == collab.OperatorID && strings.TrimSpace(projectID) != "":
		return operatorSentinel(projectID)
	case strings.HasPrefix(from, "pt_"):
		if intentID, ok := collab.IntentIDFromParticipant(from); ok {
			return intentSentinelPrefix + intentID
		}
	}
	return ""
}

func (h *hub) postMessage(ctx context.Context, k *kit, req api.PostMessageRequest) (string, error) {
	if k == nil || k.srv == nil || k.proj == nil {
		return "", fmt.Errorf("没有可写的项目")
	}
	if h.cfg.Nodes == nil {
		return "", fmt.Errorf("没有节点清单，IOA 不可用")
	}
	target := strings.TrimSpace(req.ToParticipantID)
	text := strings.TrimSpace(req.Text)
	if target == "" {
		return "", fmt.Errorf("消息没有收件人")
	}
	if text == "" {
		return "", fmt.Errorf("消息内容为空")
	}

	address := ioa.SendTarget{}
	nodeID := ""
	switch {
	case target == collab.CommanderID:
		address.SessionID = commanderSentinel(k.proj.ID)
		nodeID = h.localNodeID()
		if run, live := liveCommanderRun(k); live {
			if sess, ok := boundSession(k.srv.CommanderDir(), run); ok {
				address.SessionID = sess.Session
				if run.Node != "" {
					nodeID = run.Node
				}
			}
		}
	case strings.HasPrefix(target, "pt_"):
		intentID, ok := collab.IntentIDFromParticipant(target)
		if !ok {
			return "", fmt.Errorf("无法识别的参与者 %s", target)
		}
		in, ok := k.proj.Store.GetIntent(intentID)
		if !ok {
			return "", fmt.Errorf("意图 %s 不存在", intentID)
		}
		address.SessionID = intentSentinelPrefix + in.ID
		address.TaskID = in.ID
		if liveIntent(k, in) {
			if run, ok := k.proj.Store.GetRun(in.RunID); ok {
				if sess, bound := boundSession(filepath.Join(k.srv.CaseRoot, in.ID), run); bound {
					address.SessionID = sess.Session
				}
			}
			nodeID = in.Node
		} else {
			nodeID = h.localNodeID()
		}
	case target == collab.OperatorID:
		address.SessionID = operatorSentinel(k.proj.ID)
		nodeID = h.localNodeID()
	default:
		return "", fmt.Errorf("无法识别的参与者 %s", target)
	}
	if nodeID == "" {
		nodeID = h.localNodeID()
	}
	spec, ok := h.cfg.Nodes.Spec(nodeID)
	if !ok {
		return "", fmt.Errorf("参与者所在节点 %s 不在清单里", nodeID)
	}
	if spec.Audit {
		return "", fmt.Errorf("节点 %s 是 audit 节点，没有 IOA 消息服务", nodeID)
	}
	if spec.AOP == "" {
		return "", api.ErrSayUnavailable
	}

	msgID, err := h.ioaFor(spec).SendTo(ctx, address, text, ioa.Outgoing{
		EventID:    strings.TrimSpace(req.EventID),
		ReplyTo:    strings.TrimSpace(req.ReplyTo),
		Interrupt:  req.Interrupt,
		TaskResult: req.Kind == model.MessageResult,
		Chain:      req.Chain,
		From:       strings.TrimSpace(req.From),
		Kind:       strings.TrimSpace(req.Kind),
		FactRefs:   req.FactRefs,
		InReplyTo:  strings.TrimSpace(req.InReplyTo),
		Source:     senderSource(req.From, k.proj.ID),
	})
	if err != nil {
		return "", fmt.Errorf("写 IOA 失败：%w", err)
	}
	return msgID, nil
}

func liveCommanderRun(k *kit) (model.Run, bool) {
	if k == nil || k.srv == nil || k.srv.Store == nil {
		return model.Run{}, false
	}
	for _, run := range k.srv.Store.Runs() {
		if run.Purpose == "commander" && run.Status == model.RunRunning {
			return run, true
		}
	}
	return model.Run{}, false
}

func liveIntent(k *kit, in model.Intent) bool {
	if in.Status != model.StatusRunning || in.RunID == "" {
		return false
	}
	run, ok := k.proj.Store.GetRun(in.RunID)
	if !ok || run.Status != model.RunRunning {
		return false
	}
	_, ok = boundSession(filepath.Join(k.srv.CaseRoot, in.ID), run)
	return ok
}

func boundSession(workDir string, run model.Run) (aopexec.SessionInfo, bool) {
	if info, ok := aopexec.ReadSessionForRun(workDir, run.ID); ok {
		return info, true
	}
	if strings.TrimSpace(run.SessionID) != "" {
		if info, ok := aopexec.ReadSession(workDir); ok && info.Session == run.SessionID {
			return info, true
		}
	}
	if !run.StartedAt.IsZero() {
		if info, ok := aopexec.ReadSessionFreshSince(workDir, run.StartedAt); ok {
			return info, true
		}
	}
	return aopexec.SessionInfo{}, false
}

func (h *hub) localNodeID() string {
	if id := strings.TrimSpace(h.cfg.Nodes.LocalID()); id != "" {
		return id
	}
	return h.cfg.Nodes.Default()
}
