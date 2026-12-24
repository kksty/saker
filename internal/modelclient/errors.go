package modelclient

import (
	"encoding/json"
	"fmt"
	"strings"
)

type APIError struct {
	StatusCode int
	Body       string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("模型返回 %d：%s", e.StatusCode, e.Body)
}

func (e *APIError) NeedsHuman() bool {
	switch e.StatusCode {
	case 401, 402, 403:
		return true
	case 429:
		return quotaExhausted(e.Body)
	}
	return false
}

func quotaExhausted(body string) bool {
	var env struct {
		Code  string `json:"code"`
		Type  string `json:"type"`
		Error struct {
			Code string `json:"code"`
			Type string `json:"type"`
		} `json:"error"`
	}
	if json.Unmarshal([]byte(body), &env) == nil {
		for _, v := range []string{env.Code, env.Type, env.Error.Code, env.Error.Type} {
			switch strings.ToLower(strings.TrimSpace(v)) {
			case "insufficient_quota", "usage_limit_exceeded", "daily_limit_exceeded",
				"quota_exceeded", "billing_hard_limit_reached", "billing_not_active":
				return true
			}
		}
	}
	low := strings.ToLower(body)
	for _, marker := range []string{
		"insufficient_quota", "usage_limit", "daily_limit", "quota_exceeded",
		"billing", "credit", "余额", "额度",
	} {
		if strings.Contains(low, marker) {
			return true
		}
	}
	return false
}
