package aopexec

import (
	"strconv"

	"google.golang.org/protobuf/proto"

	pb "github.com/kksty/saker/internal/aop/pb"
	types "github.com/kksty/saker/internal/aop/types"
)

const compactDetailExtensionURL = "type.googleapis.com/cyber.agent.CompactDetail"

type compactDetail struct {
	Error        string
	KeptMessages uint64
	TokensAfter  uint64
	TokensBefore uint64
}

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

func decodeCompactDetail(raw []byte) (compactDetail, error) {
	var decoded types.CompactDetail
	if err := proto.Unmarshal(raw, &decoded); err != nil {
		return compactDetail{}, err
	}
	return compactDetail{
		Error:        decoded.GetError(),
		KeptMessages: decoded.GetKeptMessages(),
		TokensAfter:  decoded.GetTokensAfter(),
		TokensBefore: decoded.GetTokensBefore(),
	}, nil
}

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
