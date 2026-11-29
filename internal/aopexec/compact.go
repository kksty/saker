package aopexec

// Typed context-compaction detail (docs/02, "AOP typed 压缩及窗口上报").
//
// The harness emits compact_start / compact_end / compact_error as status
// events and attaches cyber.agent.CompactDetail to the end/error states. Saker
// decodes the four declared fields by hand instead of linking the harness module
// for the whole agent type package, the same way the evaluator detail is read
// (internal/aopexec/eval.go). The state string names the phase; the typed detail
// is what marks a completed compaction and carries the harness's own before/after
// measurements, so the consumer no longer has to match "compact" in prose.

import (
	"strconv"

	"google.golang.org/protobuf/encoding/protowire"

	pb "github.com/kksty/saker/internal/aop/pb"
)

// compactDetailExtensionURL is the harness's typed compaction detail on status
// events. An absent extension is not an error: compact_start carries none, and
// an older harness may carry none at all.
const compactDetailExtensionURL = "type.googleapis.com/cyber.agent.CompactDetail"

// compactDetail is the subset of cyber.agent.CompactDetail the run records.
type compactDetail struct {
	Error        string
	KeptMessages uint64
	TokensAfter  uint64
	TokensBefore uint64
}

// findCompactDetail returns the detail carried by a status event. A payload that
// cannot be decoded keeps its error so the event still says why the measurement
// is missing.
func findCompactDetail(ev *pb.Event) (compactDetail, bool) {
	for _, ext := range ev.GetExtensions() {
		if ext == nil || ext.GetTypeUrl() != compactDetailExtensionURL {
			continue
		}
		detail, err := decodeCompactDetail(ext.GetValue())
		if err != nil {
			return compactDetail{Error: "压缩详情解码失败：" + err.Error()}, true
		}
		return detail, true
	}
	return compactDetail{}, false
}

// decodeCompactDetail parses cyber.agent.CompactDetail:
//
//	1 error (string), 2 kept_messages (uint64),
//	3 tokens_after (uint64), 4 tokens_before (uint64).
func decodeCompactDetail(raw []byte) (compactDetail, error) {
	var out compactDetail
	for len(raw) > 0 {
		num, typ, n := protowire.ConsumeTag(raw)
		if n < 0 {
			return out, protowire.ParseError(n)
		}
		raw = raw[n:]
		switch {
		case num == 1 && typ == protowire.BytesType:
			value, n := protowire.ConsumeString(raw)
			if n < 0 {
				return out, protowire.ParseError(n)
			}
			out.Error, raw = value, raw[n:]
		case num == 2 && typ == protowire.VarintType:
			value, n := protowire.ConsumeVarint(raw)
			if n < 0 {
				return out, protowire.ParseError(n)
			}
			out.KeptMessages, raw = value, raw[n:]
		case num == 3 && typ == protowire.VarintType:
			value, n := protowire.ConsumeVarint(raw)
			if n < 0 {
				return out, protowire.ParseError(n)
			}
			out.TokensAfter, raw = value, raw[n:]
		case num == 4 && typ == protowire.VarintType:
			value, n := protowire.ConsumeVarint(raw)
			if n < 0 {
				return out, protowire.ParseError(n)
			}
			out.TokensBefore, raw = value, raw[n:]
		default:
			n := protowire.ConsumeFieldValue(num, typ, raw)
			if n < 0 {
				return out, protowire.ParseError(n)
			}
			raw = raw[n:]
		}
	}
	return out, nil
}

// compactStatusText folds the typed measurement into the status line the run
// page already renders. An error keeps the harness's reason; a completed
// compaction shows the size change and how many messages were kept.
func compactStatusText(state string, detail compactDetail) string {
	if detail.Error != "" {
		return state + "：" + detail.Error
	}
	if detail.TokensBefore == 0 && detail.TokensAfter == 0 {
		return state
	}
	return state + " " + strconv.FormatUint(detail.TokensBefore, 10) + "→" +
		strconv.FormatUint(detail.TokensAfter, 10) +
		"（保留 " + strconv.FormatUint(detail.KeptMessages, 10) + " 条）"
}
