package aopexec

import (
	"fmt"
	"strings"

	"google.golang.org/protobuf/proto"

	pb "github.com/kksty/saker/internal/aop/pb"
	types "github.com/kksty/saker/internal/aop/types"
)

// evalDetailExtensionURL is the harness evaluator's detail extension on status
// events (state eval_start / eval_end / eval_error). Saker decodes the vendored
// generated cyber.agent.EvalDetail instead of a hand-written copy of the field
// numbers, so a harness field change is caught by the vendoring gate. An unknown
// or absent extension leaves the status event untouched, which is what an older
// harness without evaluation detail looks like.
const evalDetailExtensionURL = "type.googleapis.com/cyber.agent.EvalDetail"

// evalStateEnd is the only state that means "the round was judged". eval_start
// and eval_error carry progress or an error, never a verdict.
const evalStateEnd = "eval_end"

// evalDetail is the subset of cyber.agent.EvalDetail the run journal records.
type evalDetail struct {
	Round     int
	MaxRounds int
	// Pass is nil when the event carries no verdict (eval_start / eval_error).
	// "Not judged" must not be recorded as "failed", so presence is derived
	// from the event state instead of defaulting the bool to false.
	Pass   *bool
	Reason string
	Error  string
}

// findEvalDetail returns the evaluation detail carried by an event. A payload
// that cannot be decoded is reported as the detail's error: the event still
// reaches the journal and says why its detail is missing.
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

// decodeEvalDetail decodes the generated cyber.agent.EvalDetail. A proto3 bool
// omits false on the wire, so field presence cannot mean "judged": an eval_end
// state carrying EvalDetail is the judged marker and its pass value (true or
// the omitted false) is the verdict. eval_start / eval_error are never verdicts.
// Reading an absent pass field as "not judged" journaled every failed round as
// unjudged and could only ever report a 100% evaluator pass rate.
//
// Only an event that actually carries this extension reaches here: a plain
// eval_end from an old host (or a status event without EvalDetail) has no
// structured verdict and keeps Pass nil through findEvalDetail's absence, so it
// is not mistaken for a failed round.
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

// evalStatusText folds the evaluation detail into the status text. The run page
// already renders status text, so the verdict is visible without a front-end
// change; the structured fields stay on the event for later consumers.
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
