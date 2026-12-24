package aopexec

import (
	"fmt"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/anypb"

	"github.com/kksty/saker/internal/aop/guardrail"
	"github.com/kksty/saker/internal/aop/operation"
	pb "github.com/kksty/saker/internal/aop/pb"
	"github.com/kksty/saker/internal/executor"
)

type guardrailAudit struct {
	Kind             string
	Action           string
	Reason           string
	Tool             string
	State            string
	CallID           string
	OperationID      string
	ExpiresAt        *time.Time
	ResolutionSource string
	Text             string
}

func decodeGuardrail(ev *pb.Event) (guardrailAudit, bool) {
	ext := ev.GetExtension()
	if ext == nil {
		return guardrailAudit{}, false
	}
	switch {
	case ext.MessageIs(new(guardrail.Decision)):
		return decodeGuardrailDecision(ev, ext), true
	case ext.MessageIs(new(guardrail.Review)):
		return decodeGuardrailReview(ev, ext), true
	}
	return guardrailAudit{}, false
}

func decodeGuardrailDecision(ev *pb.Event, ext *anypb.Any) guardrailAudit {
	out := guardrailAudit{Kind: executor.KindGuardrailDecision}
	out.CallID, out.OperationID = guardrailRef(ev)
	value := new(guardrail.Decision)
	if err := ext.UnmarshalTo(value); err != nil {
		out.Action = "unspecified"
		out.Text = truncate("guardrail 判定解码失败："+err.Error(), 400)
		return out
	}
	out.Action = guardrailActionName(value.GetAction())
	out.Reason = truncate(value.GetReason(), 400)
	out.Text = truncate(guardrailLine(out.Action, "", out.Reason), 400)
	return out
}

func decodeGuardrailReview(ev *pb.Event, ext *anypb.Any) guardrailAudit {
	out := guardrailAudit{Kind: executor.KindGuardrailReview}
	out.CallID, out.OperationID = guardrailRef(ev)
	value := new(guardrail.Review)
	if err := ext.UnmarshalTo(value); err != nil {
		out.Action, out.State = "unspecified", "unspecified"
		out.Text = truncate("guardrail 审批解码失败："+err.Error(), 400)
		return out
	}
	if call := value.GetCall(); call != nil {
		out.Tool = truncate(call.GetName(), 200)
		if out.CallID == "" {
			out.CallID = call.GetId()
		}
	}
	if op := value.GetOperation(); op != nil {
		if out.CallID == "" {
			out.CallID = op.GetCallId()
		}
		if out.OperationID == "" {
			out.OperationID = op.GetOperationId()
		}
	}
	out.Action = "unspecified"
	if decision := value.GetDecision(); decision != nil {
		out.Action = guardrailActionName(decision.GetAction())
		out.Reason = truncate(decision.GetReason(), 400)
	}
	out.State = guardrailReviewStateName(value.GetState())
	out.ResolutionSource = truncate(value.GetResolutionSource(), 100)
	if expires := value.GetExpiresAt(); expires != nil && expires.IsValid() {
		at := expires.AsTime()
		out.ExpiresAt = &at
	}
	out.Text = truncate(guardrailLine(out.Action, out.Tool, out.Reason), 400)
	return out
}

func guardrailRef(ev *pb.Event) (callID, operationID string) {
	for _, sidecar := range ev.GetExtensions() {
		if sidecar == nil || !sidecar.MessageIs(new(operation.Ref)) {
			continue
		}
		ref := new(operation.Ref)
		if err := sidecar.UnmarshalTo(ref); err != nil {
			continue
		}
		return ref.GetCallId(), ref.GetOperationId()
	}
	return "", ""
}

func guardrailActionName(action guardrail.Action) string {
	if name, ok := guardrail.Action_name[int32(action)]; ok {
		return strings.ToLower(strings.TrimPrefix(name, "ACTION_"))
	}
	return fmt.Sprintf("action_%d", int32(action))
}

func guardrailReviewStateName(state guardrail.ReviewState) string {
	if name, ok := guardrail.ReviewState_name[int32(state)]; ok {
		return strings.ToLower(strings.TrimPrefix(name, "REVIEW_STATE_"))
	}
	return fmt.Sprintf("state_%d", int32(state))
}

func guardrailLine(action, tool, reason string) string {
	var b strings.Builder
	b.WriteString("guardrail ")
	b.WriteString(action)
	if tool != "" {
		b.WriteString(" ")
		b.WriteString(tool)
	}
	if reason != "" {
		b.WriteString("：")
		b.WriteString(reason)
	}
	return b.String()
}
