package ioa

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Client struct {
	BaseURL string
	Token   string
	Agent   string
	HTTP    *http.Client

	mu     sync.Mutex
	space  string
	sender string
	target string
}

func New(baseURL, token, agent string) *Client {
	return &Client{
		BaseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		Token:   strings.TrimSpace(token),
		Agent:   strings.TrimSpace(agent),
		HTTP:    &http.Client{Timeout: 10 * time.Second},
	}
}

type space struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Nodes []node `json:"nodes"`
}

type node struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type sendMessage struct {
	Content map[string]any `json:"content"`
	Refs    *refs          `json:"refs,omitempty"`
	Meta    map[string]any `json:"meta,omitempty"`
}

type refs struct {
	Messages []string `json:"messages,omitempty"`
	Nodes    []string `json:"nodes,omitempty"`
}

type message struct {
	ID string `json:"id"`
}

var ErrCursorGone = errors.New("IOA 消息游标已失效")

type responseError struct {
	path   string
	status int
	detail string
}

func (e *responseError) Error() string {
	return fmt.Sprintf("IOA %s 失败（%d %s）：%s", e.path, e.status, http.StatusText(e.status), e.detail)
}

type Message struct {
	ID        string         `json:"id"`
	SpaceID   string         `json:"space_id,omitempty"`
	Sender    string         `json:"sender"`
	CreatedAt string         `json:"created_at"`
	Content   map[string]any `json:"content"`
	Refs      *refs          `json:"refs,omitempty"`
	Meta      map[string]any `json:"meta,omitempty"`
}

func (c *Client) Read(ctx context.Context, after string, limit int) ([]Message, error) {
	space, sender, _, err := c.ids(ctx)
	if err != nil {
		return nil, err
	}
	path := "/spaces/" + url.PathEscape(space) + "/messages"
	q := url.Values{}
	if after != "" {
		q.Set("after", after)
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	q.Set("all", "true")
	if encoded := q.Encode(); encoded != "" {
		path += "?" + encoded
	}
	var out []Message
	if err := c.getHeaders(ctx, path, &out, map[string]string{"X-Node-ID": sender}); err != nil {
		c.invalidate()
		var response *responseError
		if after != "" && errors.As(err, &response) && response.status == http.StatusUnprocessableEntity {
			return nil, fmt.Errorf("%w：%w", ErrCursorGone, err)
		}
		return nil, err
	}
	return out, nil
}

func (c *Client) Send(ctx context.Context, sessionID, text string, interrupt bool) (string, error) {
	return c.SendEvent(ctx, sessionID, text, interrupt, "")
}

func (c *Client) SendEvent(ctx context.Context, sessionID, text string, interrupt bool, eventID string) (string, error) {
	return c.SendEventReply(ctx, sessionID, text, interrupt, eventID, "")
}

func (c *Client) SendEventReply(ctx context.Context, sessionID, text string, interrupt bool, eventID, replyTo string) (string, error) {
	return c.SendEventReplyAttributed(ctx, sessionID, text, interrupt, eventID, replyTo, MessageAttribution{})
}

type MessageAttribution struct {
	From      string
	Kind      string
	FactRefs  []string
	InReplyTo string
	Source    string
}

func withSource(meta map[string]any, source string) map[string]any {
	if source = strings.TrimSpace(source); source != "" {
		meta["source"] = map[string]any{"session_id": source}
	}
	return meta
}

func (c *Client) SendEventReplyAttributed(ctx context.Context, sessionID, text string, interrupt bool, eventID, replyTo string, attribution MessageAttribution) (string, error) {
	meta := map[string]any{
		"version":   1,
		"event":     "message",
		"target":    map[string]any{"session_id": sessionID},
		"interrupt": interrupt,
	}
	if eventID != "" {
		meta["id"] = eventID
	}
	withSource(meta, attribution.Source)
	return c.send(ctx, SendTarget{SessionID: sessionID}, meta, attributedContent(text, attribution), replyTo)
}

type SendTarget struct {
	SessionID string
	TaskID    string
}

type Outgoing struct {
	EventID    string
	ReplyTo    string
	Interrupt  bool
	TaskResult bool
	Chain      []string
	From       string
	Kind       string
	FactRefs   []string
	InReplyTo  string
	Source     string
}

func (c *Client) SendTo(ctx context.Context, target SendTarget, text string, outgoing Outgoing) (string, error) {
	target.SessionID = strings.TrimSpace(target.SessionID)
	target.TaskID = strings.TrimSpace(target.TaskID)
	if target.SessionID == "" && target.TaskID == "" {
		return "", errors.New("消息没有目标地址")
	}
	address := map[string]any{}
	if target.SessionID != "" {
		address["session_id"] = target.SessionID
	}
	if target.TaskID != "" {
		address["task_id"] = target.TaskID
	}
	attribution := MessageAttribution{From: outgoing.From, Kind: outgoing.Kind, FactRefs: outgoing.FactRefs, InReplyTo: outgoing.InReplyTo}
	content := attributedContent(text, attribution)
	if outgoing.TaskResult {
		if outgoing.EventID == "" {
			return "", errors.New("task.result 需要稳定的 event id")
		}
		meta := map[string]any{
			"version": 1,
			"event":   "task.result",
			"id":      outgoing.EventID,
			"target":  address,
		}
		if len(outgoing.Chain) > 0 {
			meta["chain"] = outgoing.Chain
		}
		withSource(meta, outgoing.Source)
		return c.send(ctx, target, meta, content, "")
	}
	meta := map[string]any{
		"version": 1,
		"event":   "message",
		"target":  address,
	}
	if outgoing.EventID != "" {
		meta["id"] = outgoing.EventID
	}
	if outgoing.Interrupt {
		meta["interrupt"] = true
	}
	withSource(meta, outgoing.Source)
	return c.send(ctx, target, meta, content, outgoing.ReplyTo)
}

func (c *Client) SendResult(ctx context.Context, sessionID, text, eventID string, chain []string) (string, error) {
	return c.SendResultAttributed(ctx, sessionID, text, eventID, chain, MessageAttribution{})
}

func (c *Client) SendResultAttributed(ctx context.Context, sessionID, text, eventID string, chain []string, attribution MessageAttribution) (string, error) {
	return c.SendTo(ctx, SendTarget{SessionID: sessionID}, text, Outgoing{
		EventID: eventID, TaskResult: true, Chain: chain, From: attribution.From, Kind: attribution.Kind,
		Source: attribution.Source,
	})
}

func attributedContent(text string, attribution MessageAttribution) map[string]any {
	content := map[string]any{"text": strings.TrimSpace(text)}
	if from := strings.TrimSpace(attribution.From); from != "" {
		content["saker_from"] = from
	}
	if kind := strings.TrimSpace(attribution.Kind); kind != "" {
		content["kind"] = kind
	}
	if len(attribution.FactRefs) > 0 {
		facts := make([]string, 0, len(attribution.FactRefs))
		for _, ref := range attribution.FactRefs {
			if ref = strings.TrimSpace(ref); ref != "" {
				facts = append(facts, ref)
			}
		}
		if len(facts) > 0 {
			content["facts"] = facts
		}
	}
	if inReplyTo := strings.TrimSpace(attribution.InReplyTo); inReplyTo != "" {
		content["in_reply_to"] = inReplyTo
	}
	return content
}

func (c *Client) send(ctx context.Context, target SendTarget, meta map[string]any, content map[string]any, replyTo string) (string, error) {
	if c == nil || c.BaseURL == "" {
		return "", errors.New("宿主没有 IOA 地址")
	}
	if target.SessionID == "" && target.TaskID == "" {
		return "", errors.New("消息没有目标地址")
	}
	if text, ok := content["text"].(string); !ok || strings.TrimSpace(text) == "" {
		return "", errors.New("插话内容为空")
	}
	body := sendMessage{
		Content: content,
		Meta:    meta,
	}

	for attempt := 0; attempt < 2; attempt++ {
		spaceID, sender, target, err := c.ids(ctx)
		if err != nil {
			return "", err
		}
		edge := &refs{Nodes: []string{target}}
		if replyTo = strings.TrimSpace(replyTo); replyTo != "" {
			edge.Messages = []string{replyTo}
		}
		body.Refs = edge
		data, err := json.Marshal(body)
		if err != nil {
			return "", err
		}
		endpoint := c.apiURL("/spaces/" + url.PathEscape(spaceID) + "/messages")
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(data))
		if err != nil {
			return "", err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Node-ID", sender)
		if c.Token != "" {
			req.Header.Set("Authorization", "Bearer "+c.Token)
		}
		resp, err := c.http().Do(req)
		if err != nil {
			c.invalidate()
			return "", fmt.Errorf("IOA 发送失败：%w", err)
		}
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		_ = resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			c.invalidate()
			if (resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone) && attempt == 0 {
				continue
			}
			return "", fmt.Errorf("IOA 发送失败（%s）：%s", resp.Status, clip(string(raw), 300))
		}
		var out message
		if err := json.Unmarshal(raw, &out); err != nil {
			return "", fmt.Errorf("IOA 回复无法解析：%w", err)
		}
		if out.ID == "" {
			return "", errors.New("IOA 接受了请求但没有返回 message id")
		}
		return out.ID, nil
	}
	return "", errors.New("IOA 发送失败：缓存的 space/node id 已失效，重试后仍不可用")
}

func (c *Client) invalidate() {
	c.mu.Lock()
	c.space, c.sender, c.target = "", "", ""
	c.mu.Unlock()
}

func (c *Client) ids(ctx context.Context) (space, sender, target string, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.space == "" || c.sender == "" || c.target == "" {
		if err := c.resolve(ctx); err != nil {
			return "", "", "", err
		}
	}
	return c.space, c.sender, c.target, nil
}

func (c *Client) http() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return http.DefaultClient
}

func (c *Client) apiURL(path string) string {
	base := strings.TrimRight(c.BaseURL, "/")
	if strings.HasSuffix(base, "/ioa") {
		return base + path
	}
	return base + "/ioa" + path
}

func (c *Client) resolve(ctx context.Context) error {
	var spaces []space
	if err := c.get(ctx, "/spaces", &spaces); err != nil {
		return err
	}
	if len(spaces) == 0 {
		return errors.New("IOA 没有 space")
	}
	var nodes []node
	if err := c.get(ctx, "/nodes", &nodes); err != nil {
		return err
	}
	if len(nodes) == 0 {
		return errors.New("IOA 没有已注册节点")
	}

	target := c.pickTarget(nodes)
	if target == "" {
		return fmt.Errorf("IOA 里找不到 agent %q 对应的节点", c.Agent)
	}
	sender := c.pickSender(nodes, target)
	if sender == "" {
		return errors.New("IOA 里没有可作为发送方的节点（需要 cyber.web 或另一个非 agent 节点）")
	}

	chosen := ""
	for _, s := range spaces {
		if s.Name == "default" {
			chosen = s.ID
			break
		}
	}
	if chosen == "" {
		for _, s := range spaces {
			for _, n := range s.Nodes {
				if n.ID == target {
					chosen = s.ID
					break
				}
			}
			if chosen != "" {
				break
			}
		}
	}
	if chosen == "" {
		chosen = spaces[0].ID
	}
	c.space, c.sender, c.target = chosen, sender, target
	return nil
}

func (c *Client) pickTarget(nodes []node) string {
	selector := c.Agent
	if selector != "" {
		for _, n := range nodes {
			if n.ID == selector {
				return n.ID
			}
		}
	} else {
		selector = "local"
	}
	selected := ""
	for _, n := range nodes {
		if n.Name == selector {
			if selected != "" {
				return ""
			}
			selected = n.ID
		}
	}
	return selected
}

func (c *Client) pickSender(nodes []node, target string) string {
	for _, n := range nodes {
		if n.Name == "cyber.web" && n.ID != target {
			return n.ID
		}
	}
	for _, n := range nodes {
		if n.ID != target {
			return n.ID
		}
	}
	return ""
}

func (c *Client) get(ctx context.Context, path string, out any) error {
	return c.getHeaders(ctx, path, out, nil)
}

func (c *Client) getHeaders(ctx context.Context, path string, out any, headers map[string]string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.apiURL(path), nil)
	if err != nil {
		return err
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	resp, err := c.http().Do(req)
	if err != nil {
		return fmt.Errorf("IOA 请求失败：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return &responseError{path: path, status: resp.StatusCode, detail: clip(string(raw), 200)}
	}
	decoder := json.NewDecoder(resp.Body)
	if err := decoder.Decode(out); err != nil {
		return fmt.Errorf("IOA %s 回复无法解析：%w", path, err)
	}
	var extra json.RawMessage
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			err = errors.New("回复包含多个 JSON 值")
		}
		return fmt.Errorf("IOA %s 回复无法解析：%w", path, err)
	}
	return nil
}

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
