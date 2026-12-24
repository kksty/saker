package aop

import (
	"encoding/json"
	"strings"

	"google.golang.org/protobuf/types/known/anypb"
)

const ToolEnvExtensionURL = "type.googleapis.com/saker.ToolEnv"

const DisableNativeIOASendEnv = "CYBER_IOA_SEND_DISABLED"

type toolEnvPayload struct {
	Env map[string]string `json:"env"`
}

func ToolEnvExtension(env map[string]string) *anypb.Any {
	clean := make(map[string]string, len(env))
	for key, value := range env {
		if strings.TrimSpace(key) != "" {
			clean[key] = value
		}
	}
	if len(clean) == 0 {
		return nil
	}
	raw, err := json.Marshal(toolEnvPayload{Env: clean})
	if err != nil {
		return nil
	}
	return &anypb.Any{TypeUrl: ToolEnvExtensionURL, Value: raw}
}
