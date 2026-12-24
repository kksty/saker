package aop

import (
	"context"
	"fmt"

	"github.com/kksty/saker/internal/aop/guardrail"
)

func (c *Conn) Pending(ctx context.Context, sessionID string) ([]*guardrail.Review, error) {
	message := &guardrail.ProtocolMessage{Message: &guardrail.ProtocolMessage_Pending{
		Pending: &guardrail.PendingRequest{SessionId: sessionID},
	}}
	env, err := c.callRequest(ctx, message)
	if err != nil {
		return nil, err
	}
	var reply guardrail.ProtocolMessage
	if err := decodeReply(env, &reply); err != nil {
		return nil, err
	}
	result := reply.GetPendingResult()
	if result == nil {
		return nil, fmt.Errorf("aop: 意外的 guardrail 回复 %T", reply.Message)
	}
	return result.GetReviews(), nil
}

func (c *Conn) Resolve(ctx context.Context, sessionID, operationID string, approve bool) error {
	message := &guardrail.ProtocolMessage{Message: &guardrail.ProtocolMessage_Resolve{
		Resolve: &guardrail.ResolveRequest{SessionId: sessionID, OperationId: operationID, Approve: approve},
	}}
	env, err := c.callRequest(ctx, message)
	if err != nil {
		return err
	}
	var reply guardrail.ProtocolMessage
	if err := decodeReply(env, &reply); err != nil {
		return err
	}
	if reply.GetResolved() == nil {
		return fmt.Errorf("aop: 意外的 guardrail 回复 %T", reply.Message)
	}
	return nil
}
