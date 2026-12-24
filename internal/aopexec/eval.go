package aopexec

import (
	"fmt"
	"strings"

	"google.golang.org/protobuf/proto"

	pb "github.com/kksty/saker/internal/aop/pb"
	types "github.com/kksty/saker/internal/aop/types"
)

const evalDetailExtensionURL = "type.googleapis.com/cyber.agent.EvalDetail"

const evalStateEnd = "eval_end"

type evalDetail struct {
	Round     int
	MaxRounds int
	Pass      *bool
	Reason    string
	Error     string
}

func findEvalDetail(ev *pb.Event) (evalDetail, bool) {
	for _, ext := range ev.GetExtensions() {
		if ext == nil || ext.GetTypeUrl() != evalDetailExtensionURL {
			continue
		}
		detail, err := decodeEvalDetail(ext.GetValue(), ev.GetStatus().GetState())
		if err != nil {
			return evalDetail{Error: "评估详情解码失败：" + err.Error()}, true
		}
		return detail, true
	}
	return evalDetail{}, false
}

func decodeEvalDetail(raw []byte, state string) (evalDetail, error) {
	var decoded types.EvalDetail
	if err := proto.Unmarshal(raw, &decoded); err != nil {
		return evalDetail{}, err
	}
	out := evalDetail{
		Round:     int(decoded.GetRound()),
		MaxRounds: int(decoded.GetMaxRounds()),
		Reason:    decoded.GetReason(),
		Error:     decoded.GetError(),
	}
	if state == evalStateEnd {
		pass := decoded.GetPass()
		out.Pass = &pass
	}
	return out, nil
}

func evalStatusText(state string, detail evalDetail) string {
	var b strings.Builder
	b.WriteString(state)
	if detail.Round > 0 || detail.MaxRounds > 0 {
		fmt.Fprintf(&b, " 第%d/%d轮", detail.Round, detail.MaxRounds)
	}
	if detail.Pass != nil {
		if *detail.Pass {
			b.WriteString("：通过")
		} else {
			b.WriteString("：未通过")
		}
	}
	if reason := strings.TrimSpace(detail.Reason); reason != "" {
		b.WriteString(" " + reason)
	}
	if failure := strings.TrimSpace(detail.Error); failure != "" {
		b.WriteString(" " + failure)
	}
	return b.String()
}
