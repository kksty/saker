package aop

import (
	"encoding/json"
	"strings"

	"google.golang.org/protobuf/types/known/anypb"
)

const RunGoalExtensionURL = "type.googleapis.com/saker.RunGoal"

type runGoalPayload struct {
	Goal       string `json:"goal"`
	EvalRounds string `json:"eval_rounds,omitempty"`
}

func RunGoalExtension(goal, evalRounds string) *anypb.Any {
	goal = strings.TrimSpace(goal)
	evalRounds = strings.TrimSpace(evalRounds)
	if goal == "" && evalRounds == "" {
		return nil
	}
	raw, err := json.Marshal(runGoalPayload{Goal: goal, EvalRounds: evalRounds})
	if err != nil {
		return nil
	}
	return &anypb.Any{TypeUrl: RunGoalExtensionURL, Value: raw}
}
