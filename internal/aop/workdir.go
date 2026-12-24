package aop

import (
	"encoding/json"
	"strings"

	"google.golang.org/protobuf/types/known/anypb"
)

const WorkDirExtensionURL = "type.googleapis.com/saker.WorkDir"

type workDirPayload struct {
	WorkDir    string `json:"work_dir"`
	SingleTask bool   `json:"single_task"`
}

func WorkDirExtension(dir string) *anypb.Any {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return nil
	}
	raw, err := json.Marshal(workDirPayload{WorkDir: dir, SingleTask: true})
	if err != nil {
		return nil
	}
	return &anypb.Any{TypeUrl: WorkDirExtensionURL, Value: raw}
}
