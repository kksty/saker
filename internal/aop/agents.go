package aop

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"time"

	"github.com/kksty/saker/internal/connectretry"
	"strings"
)

type Agent struct {
	ID          string        `json:"id"`
	Name        string        `json:"name,omitempty"`
	Hostname    string        `json:"hostname,omitempty"`
	OS          string        `json:"os,omitempty"`
	WorkingDir  string        `json:"working_dir,omitempty"`
	ConnectedAt time.Time     `json:"-"`
	Provider    string        `json:"provider,omitempty"`
	Model       string        `json:"model,omitempty"`
	Bound       bool          `json:"bound,omitempty"`
	ConfigError string        `json:"config_error,omitempty"`
	Commands    []CommandSpec `json:"commands"`
}

type CommandSpec struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Usage       string `json:"usage,omitempty"`
}

var agentsHTTPClient = http.DefaultClient

func (c *Client) Agents(ctx context.Context) ([]Agent, error) {
	url := c.BaseURL + "/cyber.rpc.agent.AgentService/ListAgents"
	resp, err := c.agentsDo(ctx, url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("aop: 列出 agent 失败：HTTP %d", resp.StatusCode)
	}
	var body struct {
		Agents []struct {
			Hello struct {
				NodeID  string `json:"nodeId"`
				Name    string `json:"name"`
				Runtime struct {
					Hostname   string `json:"hostname"`
					OS         string `json:"os"`
					WorkingDir string `json:"workingDir"`
				} `json:"runtime"`
			} `json:"hello"`
			Status struct {
				Provider    string `json:"provider"`
				Model       string `json:"model"`
				Bound       bool   `json:"bound"`
				ConfigError string `json:"configError"`
			} `json:"status"`
			Commands    []CommandSpec `json:"commands"`
			ConnectedAt time.Time     `json:"connectedAt"`
		} `json:"agents"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, fmt.Errorf("aop: agent 列表不是 JSON：%w", err)
	}
	out := make([]Agent, 0, len(body.Agents))
	for _, a := range body.Agents {
		out = append(out, Agent{
			ID:          a.Hello.NodeID,
			Name:        a.Hello.Name,
			Hostname:    a.Hello.Runtime.Hostname,
			OS:          a.Hello.Runtime.OS,
			WorkingDir:  a.Hello.Runtime.WorkingDir,
			ConnectedAt: a.ConnectedAt,
			Provider:    a.Status.Provider,
			Model:       a.Status.Model,
			Bound:       a.Status.Bound,
			ConfigError: a.Status.ConfigError,
			Commands:    a.Commands,
		})
	}
	return out, nil
}

func (c *Client) agentsDo(ctx context.Context, url string) (*http.Response, error) {
	deadline := time.Now().Add(connectretry.Window)
	var causes []string
	for attempt := 1; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader("{}"))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Connect-Protocol-Version", "1")
		if c.Token != "" {
			req.Header.Set("Authorization", "Bearer "+c.Token)
		}
		resp, err := agentsHTTPClient.Do(req)
		if err == nil {
			if attempt > 1 {
				log.Printf("aop: 管理接口 %s 第 %d 次尝试连上（前 %d 次连接超时）", url, attempt, attempt-1)
			}
			return resp, nil
		}
		causes = append(causes, err.Error())
		if !dialTimedOut(err) || ctx.Err() != nil {
			return nil, fmt.Errorf("aop: 列出 agent 失败：%w", err)
		}
		wait := connectretry.WaitForNext(attempt, deadline)
		if wait <= 0 {
			return nil, fmt.Errorf("aop: 列出 agent 失败（共 %d 次尝试，预算 %s）：%s；最后 %w",
				len(causes), connectretry.Label(), strings.Join(causes, "；"), err)
		}
		log.Printf("aop: 管理接口 %s 第 %d 次连接超时（%v），%s 后重试（第 %d/%d 次）",
			url, attempt, err, wait.Round(time.Millisecond), attempt, len(connectretry.Delays))
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, fmt.Errorf("aop: 列出 agent 失败（%v）：%w", ctx.Err(), err)
		case <-timer.C:
		}
	}
}

func dialTimedOut(err error) bool {
	var op *net.OpError
	if !errors.As(err, &op) || op.Op != "dial" {
		return false
	}
	return connectretry.IsTimeout(err)
}

func Find(agents []Agent, id string) (Agent, bool) {
	if id != "" {
		for _, a := range agents {
			if a.ID == id {
				return a, true
			}
		}
		var found Agent
		count := 0
		for _, a := range agents {
			if a.Name == id {
				found = a
				count++
			}
		}
		return found, count == 1 && found.ID != ""
	}
	if len(agents) == 1 {
		return agents[0], true
	}
	return Agent{}, false
}

func (c *Client) ResolveAgent(ctx context.Context, selector string) (Agent, error) {
	agents, err := c.Agents(ctx)
	if err != nil {
		return Agent{}, err
	}
	a, ok := Find(agents, selector)
	if !ok || a.ID == "" {
		return Agent{}, fmt.Errorf("AOP agent %q 不存在或不唯一", selector)
	}
	return a, nil
}

func (c *Client) NodeID(ctx context.Context, selector string) (string, error) {
	if raw, err := hex.DecodeString(selector); err == nil && len(raw) == 16 {
		return selector, nil
	}
	a, err := c.ResolveAgent(ctx, selector)
	if err != nil {
		return "", err
	}
	return a.ID, nil
}
