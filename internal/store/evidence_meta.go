package store

import (
	"fmt"
	"strings"

	"github.com/kksty/saker/internal/evidence"
	"github.com/kksty/saker/internal/model"
)

func normalizeEvidence(e model.Evidence) (model.Evidence, error) {
	e.Digest = strings.ToLower(strings.TrimSpace(e.Digest))
	if e.Size < 0 {
		return e, fmt.Errorf("证据 %s 的大小不能为负：%d", evidenceName(e), e.Size)
	}
	if e.Digest != "" && !isSHA256Hex(e.Digest) {
		return e, fmt.Errorf("证据 %s 的摘要不是 SHA-256 hex：%q", evidenceName(e), e.Digest)
	}
	if digest, preserved := evidence.ObjectDigest(e.URI); preserved {
		if e.Digest == "" {
			return e, fmt.Errorf("证据 %s 指向保全副本 %s，却没有记录摘要", evidenceName(e), e.URI)
		}
		if digest != e.Digest {
			return e, fmt.Errorf("证据 %s 的摘要 %s 与保全副本名 %s 不一致", evidenceName(e), e.Digest, e.URI)
		}
	}
	return e, nil
}

func EvidenceVerifiable(e model.Evidence) bool {
	return isSHA256Hex(strings.ToLower(strings.TrimSpace(e.Digest)))
}

func isSHA256Hex(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func evidenceName(e model.Evidence) string {
	switch {
	case e.ID != "":
		return e.ID
	case e.URI != "":
		return e.URI
	default:
		return "（无 id/uri）"
	}
}
