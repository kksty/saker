package aop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	pb "github.com/kksty/saker/internal/aop/pb"
	types "github.com/kksty/saker/internal/aop/types"
)

const (
	connectSessionService = "cyber.rpc.chat.SessionService"
	connectConfigService  = "cyber.rpc.config.ConfigService"
)

type ConnectError struct {
	RPC     string
	Code    string
	Message string
	Status  int
}

func (e *ConnectError) Error() string {
	code := strings.TrimSpace(e.Code)
	if code == "" {
		code = fmt.Sprintf("HTTP %d", e.Status)
	}
	if msg := strings.TrimSpace(e.Message); msg != "" {
		return fmt.Sprintf("aop: %s 被宿主拒绝（%s）：%s", e.RPC, code, msg)
	}
	return fmt.Sprintf("aop: %s 被宿主拒绝（%s）", e.RPC, code)
}

func IsConnectCode(err error, codes ...string) bool {
	var ce *ConnectError
	if !errors.As(err, &ce) {
		return false
	}
	for _, code := range codes {
		if strings.EqualFold(strings.TrimSpace(code), strings.TrimSpace(ce.Code)) {
			return true
		}
	}
	return false
}

func IsConnectNotFound(err error) bool {
	return IsConnectCode(err, "not_found", "NOT_FOUND")
}

type SessionEvents struct {
	Events     []SessionEvent `json:"events"`
	NextCursor string         `json:"next_cursor,omitempty"`
}

type SessionEvent struct {
	Cursor string          `json:"cursor"`
	Event  json.RawMessage `json:"event"`
}

type SessionCommand struct {
	Name        string   `json:"name"`
	Aliases     []string `json:"aliases,omitempty"`
	Usage       string   `json:"usage,omitempty"`
	Description string   `json:"description,omitempty"`
}

type SessionReset struct {
	RequestID string
	Accepted  bool
	Previous  string
	Current   string
	Code      string
	Message   string
}

type SessionDelete struct {
	RequestID string
	Accepted  bool
	Code      string
	Message   string
}

type HostSession struct {
	ID       string
	Title    string
	NodeID   string
	WorkDir  string
	Archived bool
}

type LLMProbe struct {
	ProfileID string
	Provider  string
	BaseURL   string
	APIKey    string
	Model     string
	Proxy     string
}

type LLMProbeResult struct {
	OK        bool
	Provider  string
	Model     string
	LatencyMS int64
	Reply     string
	Error     string
}

type LLMModels struct {
	OK        bool
	Supported bool
	Models    []string
	Error     string
}

func (c *Client) ConnectJSON(ctx context.Context, service, method string, in, out any) error {
	path := "/" + service + "/" + method
	body, err := marshalConnectDocument(in)
	if err != nil {
		return fmt.Errorf("aop: %s 请求无法编码：%w", method, err)
	}
	url := c.BaseURL + path
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("aop: %s 请求无法创建：%w", method, err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Connect-Protocol-Version", "1")
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("aop: %s 连不上宿主 %s：%w", method, url, err)
	}
	defer resp.Body.Close()
	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if readErr != nil {
		return fmt.Errorf("aop: %s 读取回复失败：%w", method, readErr)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		code, message := decodeConnectError(raw)
		return &ConnectError{RPC: method, Code: code, Message: message, Status: resp.StatusCode}
	}
	if code, message := decodeConnectError(raw); code != "" && message != "" && out == nil {
		return &ConnectError{RPC: method, Code: code, Message: message, Status: resp.StatusCode}
	}
	if out == nil {
		return nil
	}
	if err := unmarshalConnectDocument(raw, out); err != nil {
		return fmt.Errorf("aop: %s 回复无法解码：%w", method, err)
	}
	return nil
}

func marshalConnectDocument(in any) ([]byte, error) {
	if message, ok := in.(proto.Message); ok {
		return protojson.Marshal(message)
	}
	return json.Marshal(in)
}

func unmarshalConnectDocument(raw []byte, out any) error {
	if message, ok := out.(proto.Message); ok {
		return protojson.UnmarshalOptions{DiscardUnknown: true}.Unmarshal(raw, message)
	}
	return json.Unmarshal(raw, out)
}

func decodeConnectError(raw []byte) (code, message string) {
	var body struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Error   string `json:"error"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		return "", ""
	}
	code = strings.TrimSpace(body.Code)
	message = strings.TrimSpace(body.Message)
	if message == "" && code == "" {
		message = strings.TrimSpace(body.Error)
	}
	return code, message
}

func (c *Client) SessionCreatedAt(ctx context.Context, sessionID string) (time.Time, error) {
	request := &types.GetSessionRequest{SessionId: sessionID}
	var response types.GetSessionResponse
	if err := c.ConnectJSON(ctx, connectSessionService, "GetSession", request, &response); err != nil {
		return time.Time{}, err
	}
	record := response.GetSession()
	if record.GetSession().GetId() != sessionID || record.GetCreatedAt() == nil {
		return time.Time{}, errors.New("aop: GetSession 未返回匹配的会话与创建时间")
	}
	return record.GetCreatedAt().AsTime(), nil
}

func (c *Client) Events(ctx context.Context, sessionID, afterCursor string, limit int) (*SessionEvents, error) {
	if strings.TrimSpace(sessionID) == "" {
		return nil, errors.New("aop: ListEvents 缺少 session_id")
	}
	request := &pb.ListEventsRequest{SessionId: sessionID, AfterCursor: strings.TrimSpace(afterCursor)}
	if limit > 0 {
		request.Limit = uint32(limit)
	}
	var response pb.ListEventsResponse
	if err := c.ConnectJSON(ctx, connectSessionService, "ListEvents", request, &response); err != nil {
		return nil, err
	}
	next := response.GetNextCursor()
	if next != "" && next == afterCursor {
		return nil, errors.New("aop: ListEvents 返回的游标未推进")
	}
	page := &SessionEvents{NextCursor: next, Events: make([]SessionEvent, 0, len(response.GetEvents()))}
	for _, delivery := range response.GetEvents() {
		event := json.RawMessage("null")
		if payload := delivery.GetEvent(); payload != nil {
			encoded, err := protojson.Marshal(payload)
			if err != nil {
				return nil, fmt.Errorf("aop: ListEvents 事件无法编码：%w", err)
			}
			event = encoded
		}
		page.Events = append(page.Events, SessionEvent{Cursor: delivery.GetCursor(), Event: event})
	}
	return page, nil
}

func (c *Client) Commands(ctx context.Context, sessionID string) ([]SessionCommand, error) {
	if strings.TrimSpace(sessionID) == "" {
		return nil, errors.New("aop: ListCommands 缺少 session_id")
	}
	request := &types.ListCommandsRequest{SessionId: sessionID}
	var response types.ListCommandsResponse
	if err := c.ConnectJSON(ctx, connectSessionService, "ListCommands", request, &response); err != nil {
		return nil, err
	}
	commands := make([]SessionCommand, 0, len(response.GetCommands()))
	for _, command := range response.GetCommands() {
		commands = append(commands, SessionCommand{
			Name:        command.GetName(),
			Aliases:     command.GetAliases(),
			Usage:       command.GetUsage(),
			Description: command.GetDescription(),
		})
	}
	return commands, nil
}

func (c *Client) ResetSession(ctx context.Context, requestID, sessionID, newSessionID, title string) (SessionReset, error) {
	request := &types.ResetSessionRequest{
		RequestId: requestID, SessionId: sessionID, NewSessionId: newSessionID, Title: title,
	}
	var response types.ResetSessionResponse
	outcome := SessionReset{RequestID: requestID}
	if err := c.ConnectJSON(ctx, connectSessionService, "ResetSession", request, &response); err != nil {
		return outcome, err
	}
	if rejected := response.GetRejected(); rejected != nil {
		outcome.Code, outcome.Message = rejected.GetCode(), rejected.GetMessage()
		return outcome, &ConnectError{RPC: "ResetSession", Code: outcome.Code, Message: outcome.Message, Status: http.StatusOK}
	}
	accepted := response.GetAccepted()
	if accepted == nil {
		return outcome, errors.New("aop: ResetSession 回复既没有 accepted 也没有 rejected")
	}
	outcome.Accepted = true
	outcome.Previous = accepted.GetPrevious().GetId()
	outcome.Current = accepted.GetCurrent().GetSession().GetId()
	return outcome, nil
}

func (c *Client) DeleteSession(ctx context.Context, requestID, sessionID string) (SessionDelete, error) {
	request := &types.DeleteSessionRequest{RequestId: requestID, SessionId: sessionID}
	var response types.DeleteSessionResponse
	outcome := SessionDelete{RequestID: requestID}
	if err := c.ConnectJSON(ctx, connectSessionService, "DeleteSession", request, &response); err != nil {
		return outcome, err
	}
	if rejected := response.GetRejected(); rejected != nil {
		outcome.Code, outcome.Message = rejected.GetCode(), rejected.GetMessage()
		return outcome, &ConnectError{RPC: "DeleteSession", Code: outcome.Code, Message: outcome.Message, Status: http.StatusOK}
	}
	if response.GetAccepted() == nil {
		return outcome, errors.New("aop: DeleteSession 回复既没有 accepted 也没有 rejected")
	}
	outcome.Accepted = true
	return outcome, nil
}

func (c *Client) ListSessions(ctx context.Context, includeClosed bool) ([]HostSession, error) {
	var out []HostSession
	for _, archived := range []bool{false, true} {
		cursor := ""
		archivedValue := archived
		for page := 0; page < 1000; page++ {
			request := &types.ListSessionsRequest{
				AfterCursor: cursor, Limit: 500, IncludeClosed: includeClosed, Archived: &archivedValue,
			}
			var response types.ListSessionsResponse
			if err := c.ConnectJSON(ctx, connectSessionService, "ListSessions", request, &response); err != nil {
				return nil, err
			}
			for _, record := range response.GetSessions() {
				session := record.GetSession()
				if session == nil {
					continue
				}
				item := HostSession{
					ID: session.GetId(), Title: session.GetTitle(), NodeID: session.GetNodeId(),
					Archived: archived || record.GetArchived(),
				}
				if section := record.GetExtensions()["saker"]; section != nil {
					item.WorkDir = strings.TrimSpace(section.GetFields()["work_dir"].GetStringValue())
				}
				out = append(out, item)
			}
			next := response.GetNextCursor()
			if next == "" {
				break
			}
			if next == cursor {
				return nil, errors.New("aop: ListSessions 返回的游标未推进")
			}
			cursor = next
		}
	}
	return out, nil
}

func (c *Client) ProbeLLM(ctx context.Context, probe LLMProbe) (LLMProbeResult, error) {
	request := &types.LLMProbeRequest{
		ProfileId: probe.ProfileID, Provider: probe.Provider, BaseUrl: probe.BaseURL,
		ApiKey: probe.APIKey, Model: probe.Model, Proxy: probe.Proxy,
	}
	var response types.LLMProbeResult
	if err := c.ConnectJSON(ctx, connectConfigService, "TestLLM", request, &response); err != nil {
		return LLMProbeResult{}, err
	}
	return LLMProbeResult{
		OK:        response.GetOk(),
		Provider:  response.GetProvider(),
		Model:     response.GetModel(),
		LatencyMS: response.GetLatencyMs(),
		Reply:     response.GetReply(),
		Error:     response.GetError(),
	}, nil
}

func (c *Client) ListModels(ctx context.Context, probe LLMProbe) (LLMModels, error) {
	request := &types.LLMProbeRequest{
		ProfileId: probe.ProfileID, Provider: probe.Provider, BaseUrl: probe.BaseURL,
		ApiKey: probe.APIKey, Model: probe.Model, Proxy: probe.Proxy,
	}
	var response types.ListModelsResult
	if err := c.ConnectJSON(ctx, connectConfigService, "ListModels", request, &response); err != nil {
		return LLMModels{}, err
	}
	return LLMModels{
		OK:        response.GetOk(),
		Supported: response.GetSupported(),
		Models:    response.GetModels(),
		Error:     response.GetError(),
	}, nil
}

func (c *Client) UpdateConfig(ctx context.Context, config map[string]any) (json.RawMessage, error) {
	document, err := json.Marshal(map[string]any{"config": config})
	if err != nil {
		return nil, fmt.Errorf("aop: UpdateConfig 请求无法编码：%w", err)
	}
	request := &types.UpdateConfigRequest{}
	if err := (protojson.UnmarshalOptions{}).Unmarshal(document, request); err != nil {
		return nil, fmt.Errorf("aop: UpdateConfig 请求不符合 cyber.config.DistributeConfig：%w", err)
	}
	var response types.UpdateConfigResponse
	if err := c.ConnectJSON(ctx, connectConfigService, "UpdateConfig", request, &response); err != nil {
		return nil, err
	}
	view, err := protojson.Marshal(&response)
	if err != nil {
		return nil, fmt.Errorf("aop: UpdateConfig 回复无法编码：%w", err)
	}
	return view, nil
}
