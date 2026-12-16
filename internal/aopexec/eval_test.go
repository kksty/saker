package aopexec

// Evaluation detail: the harness attaches cyber.agent.EvalDetail to status
// events (eval_start / eval_end / eval_error). Saker decodes the vendored
// generated message, so the fixtures below build the real generated type and
// let proto3 marshal it; the only hand-written wire assertion left is the
// "a false bool is omitted" fact, which is exactly what the decoder must not
// mistake for "not judged".

import (
	"encoding/json"
	"strings"
	"testing"

	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"

	pb "github.com/kksty/saker/internal/aop/pb"
	types "github.com/kksty/saker/internal/aop/types"
	"github.com/kksty/saker/internal/executor"
)

// evalEvent builds the status event an evaluator emits: the state names the
// phase and the generated detail rides as the Any extension.
func evalEvent(t *testing.T, state string, detail *types.EvalDetail) *pb.Event {
	t.Helper()
	extension, err := anypb.New(detail)
	if err != nil {
		t.Fatal(err)
	}
	return &pb.Event{
		Payload:    &pb.Event_Status{Status: &pb.Status{State: state}},
		Extensions: []*anypb.Any{extension},
	}
}

// hasWireField reports whether one field number appears in a marshalled
// message. It is the only place the tests still name a field number, and only
// to prove proto3 omits a false bool.
func hasWireField(raw []byte, want protowire.Number) bool {
	for len(raw) > 0 {
		number, kind, n := protowire.ConsumeTag(raw)
		if n < 0 {
			return false
		}
		raw = raw[n:]
		if number == want {
			return true
		}
		n = protowire.ConsumeFieldValue(number, kind, raw)
		if n < 0 {
			return false
		}
		raw = raw[n:]
	}
	return false
}

// A passing eval_end carries round/max_rounds/pass/reason into the structured
// event fields and folds the verdict into the status text the run page already
// renders.
func TestEvalDetailPassingVerdictReachesStatusEvent(t *testing.T) {
	got := event(evalEvent(t, "eval_end", &types.EvalDetail{
		Round: 2, MaxRounds: 3, Pass: true, Reason: "找到可复现 SQLi",
	}))
	if got.Kind != executor.KindStatus || got.State != "eval_end" {
		t.Fatalf("status event = %+v", got)
	}
	if got.EvalRound != 2 || got.EvalMaxRounds != 3 || got.EvalPass == nil || !*got.EvalPass {
		t.Fatalf("eval detail = %+v", got)
	}
	if got.EvalReason != "找到可复现 SQLi" || got.EvalError != "" {
		t.Fatalf("eval reason/error = %q/%q", got.EvalReason, got.EvalError)
	}
	for _, want := range []string{"eval_end", "第2/3轮", "通过", "找到可复现 SQLi"} {
		if !strings.Contains(got.Text, want) {
			t.Fatalf("status text %q lacks %q", got.Text, want)
		}
	}
	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"eval_pass":true`, `"eval_round":2`, `"eval_max_rounds":3`, `"eval_reason":"找到可复现 SQLi"`} {
		if !strings.Contains(string(encoded), want) {
			t.Fatalf("journal line %s lacks %s", encoded, want)
		}
	}
}

// eval_start carries progress but no verdict: pass must stay absent, not false,
// and the text must not claim the goal failed.
func TestEvalDetailStartHasNoVerdict(t *testing.T) {
	got := event(evalEvent(t, "eval_start", &types.EvalDetail{Round: 1, MaxRounds: 3}))
	if got.EvalRound != 1 || got.EvalMaxRounds != 3 {
		t.Fatalf("eval detail = %+v", got)
	}
	if got.EvalPass != nil {
		t.Fatalf("a start event gained a verdict: %v", *got.EvalPass)
	}
	if strings.Contains(got.Text, "通过") || !strings.Contains(got.Text, "第1/3轮") {
		t.Fatalf("start text = %q", got.Text)
	}
	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "eval_pass") {
		t.Fatalf("start event wrote a zero verdict: %s", encoded)
	}
}

// An eval_error carries the evaluator failure, no verdict, and the reason the
// round could not be judged is visible in the status text.
func TestEvalDetailErrorReachesStatusEvent(t *testing.T) {
	got := event(evalEvent(t, "eval_error", &types.EvalDetail{Round: 2, MaxRounds: 3, Error: "provider timeout"}))
	if got.EvalPass != nil {
		t.Fatalf("an error event gained a verdict: %v", *got.EvalPass)
	}
	if got.EvalError != "provider timeout" || got.EvalReason != "" {
		t.Fatalf("eval error = %q", got.EvalError)
	}
	if !strings.Contains(got.Text, "eval_error") || !strings.Contains(got.Text, "provider timeout") {
		t.Fatalf("status text = %q", got.Text)
	}
}

// A failing verdict on an eval_end is judged and failed: the generated pass
// field is false, so proto3 omits it, and the state still has to produce an
// explicit false verdict.
func TestEvalDetailFailingVerdictIsExplicitFalse(t *testing.T) {
	got := event(evalEvent(t, "eval_end", &types.EvalDetail{Round: 3, MaxRounds: 3, Pass: false, Reason: "端口 443 未扫描"}))
	if got.EvalPass == nil || *got.EvalPass {
		t.Fatalf("fail verdict = %v", got.EvalPass)
	}
	if !strings.Contains(got.Text, "未通过") || !strings.Contains(got.Text, "端口 443 未扫描") {
		t.Fatalf("status text = %q", got.Text)
	}
	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encoded), `"eval_pass":false`) {
		t.Fatalf("failed verdict was omitted: %s", encoded)
	}
}

// The real proto3 wire omits a false bool, so a failed eval_end from the
// harness carries round/reason but no pass field. The decoder used to read that
// absence as "no verdict", which journaled every failed round as unjudged and
// could only ever report a 100% evaluator pass rate. An eval_end means the round
// was judged; when the field is absent the verdict is false.
func TestEvalDetailProto3OmitsAFailingVerdict(t *testing.T) {
	raw, err := proto.Marshal(&types.EvalDetail{Round: 3, MaxRounds: 3, Reason: "端口 443 未扫描"})
	if err != nil {
		t.Fatal(err)
	}
	if hasWireField(raw, 3) {
		t.Fatalf("proto3 wrote the false pass field: %x", raw)
	}
	got := event(&pb.Event{
		Payload:    &pb.Event_Status{Status: &pb.Status{State: evalStateEnd}},
		Extensions: []*anypb.Any{{TypeUrl: evalDetailExtensionURL, Value: raw}},
	})
	if got.EvalPass == nil || *got.EvalPass {
		t.Fatalf("proto3-omitted fail verdict = %v, want explicit false", got.EvalPass)
	}
	if !strings.Contains(got.Text, "未通过") || !strings.Contains(got.Text, "端口 443 未扫描") {
		t.Fatalf("status text = %q", got.Text)
	}
	encoded, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encoded), `"eval_pass":false`) {
		t.Fatalf("failed verdict was omitted from the journal line: %s", encoded)
	}

	// eval_start and eval_error still mean "no verdict", even though their
	// pass field is also absent on the wire.
	for _, state := range []string{"eval_start", "eval_error"} {
		other := event(&pb.Event{
			Payload:    &pb.Event_Status{Status: &pb.Status{State: state}},
			Extensions: []*anypb.Any{{TypeUrl: evalDetailExtensionURL, Value: raw}},
		})
		if other.EvalPass != nil {
			t.Fatalf("%s gained a verdict: %v", state, *other.EvalPass)
		}
	}
}

// An eval_end from an old host (or any plain status event) carries no
// EvalDetail. It has no structured verdict: treating that absence like the
// proto3-omitted false above would turn an unjudged round into a failed one.
// Only an eval_end that actually carries EvalDetail is judged; the stop line
// must see Pass nil here and not count it as a dry judged round.
func TestEvalEndWithoutDetailCarriesNoVerdict(t *testing.T) {
	got := event(&pb.Event{Payload: &pb.Event_Status{Status: &pb.Status{State: "eval_end"}}})
	if got.Kind != executor.KindStatus || got.State != "eval_end" {
		t.Fatalf("status event = %+v", got)
	}
	if got.EvalPass != nil {
		t.Fatalf("plain eval_end gained a verdict: %v", *got.EvalPass)
	}
	if got.Text != "eval_end" {
		t.Fatalf("plain eval_end text = %q, want the untouched state", got.Text)
	}
}

// Unknown fields are skipped (the harness message may grow) and an event with
// no eval extension keeps the old plain status text.
func TestEvalDetailSkipsUnknownFieldsAndAbsentExtension(t *testing.T) {
	raw, err := proto.Marshal(&types.EvalDetail{Round: 1, MaxRounds: 2, Pass: true})
	if err != nil {
		t.Fatal(err)
	}
	raw = protowire.AppendTag(raw, 99, protowire.VarintType)
	raw = protowire.AppendVarint(raw, 7)
	detail, err := decodeEvalDetail(raw, evalStateEnd)
	if err != nil {
		t.Fatal(err)
	}
	if detail.Round != 1 || detail.MaxRounds != 2 || detail.Pass == nil || !*detail.Pass {
		t.Fatalf("decoded = %+v", detail)
	}

	plain := event(&pb.Event{Payload: &pb.Event_Status{Status: &pb.Status{State: "compact_start"}}})
	if plain.Text != "compact_start" || plain.EvalPass != nil || plain.EvalRound != 0 {
		t.Fatalf("plain status = %+v", plain)
	}
	if _, ok := findEvalDetail(&pb.Event{}); ok {
		t.Fatal("absent extension reported as present")
	}
	if _, err := decodeEvalDetail([]byte{0xff}, evalStateEnd); err == nil {
		t.Fatal("malformed detail decoded without an error")
	}
}
