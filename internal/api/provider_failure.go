package api

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
)

type providerFailure int

const (
	providerFailureNone providerFailure = iota
	providerFailureAuth
	providerFailureQuota
	providerFailureRate
	providerFailureTransient
)

func (f providerFailure) String() string {
	switch f {
	case providerFailureAuth:
		return "auth"
	case providerFailureQuota:
		return "quota"
	case providerFailureRate:
		return "rate"
	case providerFailureTransient:
		return "transient"
	default:
		return "none"
	}
}

func (f providerFailure) requiresOperator() bool {
	return f == providerFailureAuth || f == providerFailureQuota
}

type providerFailureRule struct {
	class   providerFailure
	needles []string
}

var providerFailureRules = []providerFailureRule{
	{providerFailureAuth, []string{
		"api error (401)", "api error (403)",
		"invalid_api_key", "invalid api key", "incorrect api key",
		"unauthorized", "authentication", "authentication_error",
		"permission denied", "invalid token",
	}},
	{providerFailureQuota, []string{
		"api error (402)",
		"insufficient_quota", "insufficient quota",
		"insufficient_balance", "insufficient balance",
		"quota exceeded", "quota_exceeded", "billing", "credit balance",
		"payment required", "余额", "欠费",
		"额度已用尽", "额度用尽", "额度不足", "配额不足", "配额已用完",
	}},
	{providerFailureRate, []string{
		"api error (429)", "rate limit", "rate_limit", "too many requests",
		"overloaded", "overloaded_error",
	}},
}

func classifyProviderFailure(res executor.Result) providerFailure {
	if !res.IsError && !strings.EqualFold(strings.TrimSpace(res.StopReason), "error") {
		return providerFailureNone
	}
	text := strings.ToLower(providerFailureText(res))
	for _, rule := range providerFailureRules {
		for _, needle := range rule.needles {
			if strings.Contains(text, needle) {
				return rule.class
			}
		}
	}
	return providerFailureTransient
}

func providerFailureText(res executor.Result) string {
	return res.Output + "\n" + res.StopReason
}

func (s *Server) providerErrorEvidence(runID string) string {
	if strings.TrimSpace(s.DataDir) == "" || !isPlainID(runID) {
		return ""
	}
	data, err := os.ReadFile(filepath.Join(s.DataDir, "runs", runID+".jsonl"))
	if err != nil || len(data) == 0 {
		return ""
	}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if len(lines) > 400 {
		lines = lines[len(lines)-400:]
	}
	var b strings.Builder
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || !strings.Contains(line, `"kind":"`+executor.KindError+`"`) {
			continue
		}
		var ev struct {
			Kind string `json:"kind"`
			Text string `json:"text"`
		}
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			continue
		}
		if ev.Kind != executor.KindError || ev.Text == "" {
			continue
		}
		b.WriteString(ev.Text)
		b.WriteByte('\n')
	}
	return b.String()
}

func (s *Server) afterProviderFailure(runID, intentID, status string, res executor.Result) {
	if status != model.RunFailed {
		return
	}
	if class := s.providerFailureClass(runID, res); class.requiresOperator() {
		s.pauseForProviderFailure(class, "模型网关拒绝请求")
	}
}

func (s *Server) providerFailureClass(runID string, res executor.Result) providerFailure {
	probe := res
	if evidence := s.providerErrorEvidence(runID); evidence != "" {
		probe.Output = probe.Output + "\n" + evidence
	}
	return classifyProviderFailure(probe)
}

func (s *Server) pauseForProviderFailure(class providerFailure, why string) {
	if s.paused.Load() {
		return
	}
	s.SetPaused(true)
	reason := fmt.Sprintf("模型网关不可用（%s，%s）：检查外部模型网关后手动继续", class, why)
	if s.Decider != nil {
		s.Decider.PauseFor(reason)
	}
	canceled := s.CancelAllWithCause(model.CancelCausePause, reason)
	log.Printf("provider_event=project_paused class=%s why=%q canceled=%d", class, why, canceled)
}

func (s *Server) addProviderWarning(runID, text string) {
	s.addRunWarning(runID, text)
}
