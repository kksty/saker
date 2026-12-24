package host

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/kksty/saker/internal/aop"
)

const HotApplyTimeout = 10 * time.Second

var hotApplyPoll = 250 * time.Millisecond

func PushRuntimeConfig(ctx context.Context, endpoint, token string, config map[string]any, agentID, wantProvider, wantModel string, timeout time.Duration) error {
	client := aop.New(endpoint, token)
	if _, err := client.UpdateConfig(ctx, config); err != nil {
		return fmt.Errorf("宿主拒绝热更新：%w", err)
	}
	if timeout <= 0 {
		timeout = HotApplyTimeout
	}
	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	lastBinding, lastErr := "", ""
	for {
		agents, err := client.Agents(waitCtx)
		if err == nil {
			agent, found := aop.Find(agents, agentID)
			switch {
			case !found:
				lastBinding = "宿主未注册本机执行者"
			case agent.ConfigError != "":
				lastBinding = "宿主报告配置错误：" + agent.ConfigError
			case bindingMatches(agent.Provider, wantProvider) && bindingMatches(agent.Model, wantModel):
				return nil
			default:
				lastBinding = fmt.Sprintf("宿主当前绑定 %s/%s", agent.Provider, agent.Model)
			}
			lastErr = ""
		} else if lastBinding == "" {
			lastErr = "读取宿主 agent 失败：" + err.Error()
		}
		select {
		case <-waitCtx.Done():
			reason := lastBinding
			if reason == "" {
				reason = lastErr
			}
			if reason == "" {
				reason = waitCtx.Err().Error()
			}
			return fmt.Errorf("等待宿主应用模型配置超时（%s）：%s", timeout, reason)
		case <-time.After(hotApplyPoll):
		}
	}
}

func bindingMatches(got, want string) bool {
	want = strings.TrimSpace(want)
	if want == "" {
		return true
	}
	return strings.EqualFold(strings.TrimSpace(got), want)
}

func (h *Host) StageConfig(env, hubArgs, nodeArgs []string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.cfg.Env = append([]string(nil), env...)
	h.cfg.HubArgs = append([]string(nil), hubArgs...)
	h.cfg.Args = append([]string(nil), nodeArgs...)
}
