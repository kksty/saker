package aop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
)

const connectSystemService = "cyber.rpc.system.SystemService"

const manifestPath = "/api/manifest"

const (
	DiagnosticUnreachable  = "unreachable"
	DiagnosticTimeout      = "timeout"
	DiagnosticUnauthorized = "unauthorized"
	DiagnosticMissing      = "endpoint_missing"
	DiagnosticEmptyVersion = "version_empty"
	DiagnosticDecode       = "decode_failed"
	DiagnosticRejected     = "rejected"
)

type DiagnosticError struct {
	Op     string
	Kind   string
	Status int
	Code   string
	Detail string
}

func (e *DiagnosticError) Error() string {
	detail := strings.TrimSpace(e.Detail)
	if detail == "" {
		detail = "只读诊断读取失败"
	}
	if code := strings.TrimSpace(e.Code); code != "" {
		return fmt.Sprintf("aop: %s 读取失败（%s/%s）：%s", e.Op, e.Kind, code, detail)
	}
	if e.Status != 0 {
		return fmt.Sprintf("aop: %s 读取失败（%s/HTTP %d）：%s", e.Op, e.Kind, e.Status, detail)
	}
	return fmt.Sprintf("aop: %s 读取失败（%s）：%s", e.Op, e.Kind, detail)
}

func DiagnosticKind(err error) string {
	var de *DiagnosticError
	if !errors.As(err, &de) {
		return ""
	}
	return de.Kind
}

type HubStatus struct {
	Version             string
	LLMAvailable        *bool
	LLMProvider         string
	LLMModel            string
	LLMAPIKeyConfigured *bool
	ConfigLoaded        *bool
	Agents              *uint32
}

type ManifestCapability struct {
	ID      string `json:"id"`
	Title   string `json:"title,omitempty"`
	Version string `json:"version,omitempty"`
}

type ManifestProfile struct {
	ID    string `json:"id"`
	Title string `json:"title,omitempty"`
}

type ProductManifest struct {
	Product      string
	Version      string
	Capabilities []ManifestCapability
	Profiles     []ManifestProfile
}

type systemStatusDocument struct {
	Status *systemStatusFields `json:"status"`
}

type systemStatusFields struct {
	Version             string  `json:"version"`
	LLMAvailable        *bool   `json:"llmAvailable"`
	LLMProvider         string  `json:"llmProvider"`
	LLMModel            string  `json:"llmModel"`
	LLMAPIKeyConfigured *bool   `json:"llmApiKeyConfigured"`
	ConfigLoaded        *bool   `json:"configLoaded"`
	Agents              *uint32 `json:"agents"`
}

func (c *Client) SystemStatus(ctx context.Context) (HubStatus, error) {
	const op = "SystemService.GetStatus"
	var document systemStatusDocument
	if err := c.ConnectJSON(ctx, connectSystemService, "GetStatus", map[string]any{}, &document); err != nil {
		return HubStatus{}, newDiagnosticError(op, err)
	}
	if document.Status == nil {
		return HubStatus{}, &DiagnosticError{
			Op: op, Kind: DiagnosticDecode,
			Detail: "回复里没有 status 字段（接口形状与当前客户端不一致）",
		}
	}
	fields := document.Status
	status := HubStatus{
		Version:             strings.TrimSpace(fields.Version),
		LLMAvailable:        fields.LLMAvailable,
		LLMProvider:         strings.TrimSpace(fields.LLMProvider),
		LLMModel:            strings.TrimSpace(fields.LLMModel),
		LLMAPIKeyConfigured: fields.LLMAPIKeyConfigured,
		ConfigLoaded:        fields.ConfigLoaded,
		Agents:              fields.Agents,
	}
	if status.Version == "" {
		return status, &DiagnosticError{
			Op: op, Kind: DiagnosticEmptyVersion,
			Detail: "Hub 没有报告版本（保持未知，不推断）",
		}
	}
	return status, nil
}

func (c *Client) ProductManifest(ctx context.Context) (ProductManifest, error) {
	const op = "GET /api/manifest"
	raw, err := c.diagnosticGet(ctx, op)
	if err != nil {
		return ProductManifest{}, err
	}
	var document struct {
		Product      string `json:"product"`
		Version      string `json:"version"`
		Capabilities []struct {
			ID      string `json:"id"`
			Title   string `json:"title"`
			Version string `json:"version"`
		} `json:"capabilities"`
		Profiles []struct {
			ID    string `json:"id"`
			Title string `json:"title"`
		} `json:"profiles"`
	}
	if err := json.Unmarshal(raw, &document); err != nil {
		return ProductManifest{}, newDiagnosticError(op, err)
	}
	manifest := ProductManifest{
		Product:      strings.TrimSpace(document.Product),
		Version:      strings.TrimSpace(document.Version),
		Capabilities: make([]ManifestCapability, 0, len(document.Capabilities)),
		Profiles:     make([]ManifestProfile, 0, len(document.Profiles)),
	}
	for _, capability := range document.Capabilities {
		manifest.Capabilities = append(manifest.Capabilities, ManifestCapability{
			ID:      strings.TrimSpace(capability.ID),
			Title:   strings.TrimSpace(capability.Title),
			Version: strings.TrimSpace(capability.Version),
		})
	}
	for _, profile := range document.Profiles {
		manifest.Profiles = append(manifest.Profiles, ManifestProfile{
			ID:    strings.TrimSpace(profile.ID),
			Title: strings.TrimSpace(profile.Title),
		})
	}
	if manifest.Version == "" {
		return manifest, &DiagnosticError{
			Op: op, Kind: DiagnosticEmptyVersion,
			Detail: "产品声明没有给出版本（保持未知，不推断）",
		}
	}
	return manifest, nil
}

func (c *Client) diagnosticGet(ctx context.Context, op string) ([]byte, error) {
	url := c.BaseURL + manifestPath
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, &DiagnosticError{Op: op, Kind: DiagnosticUnreachable, Detail: "请求无法创建"}
	}
	if c.Token != "" {
		request.Header.Set("Authorization", "Bearer "+c.Token)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return nil, newDiagnosticError(op, err)
	}
	defer response.Body.Close()
	raw, readErr := io.ReadAll(io.LimitReader(response.Body, 4<<20))
	if readErr != nil {
		return nil, &DiagnosticError{Op: op, Kind: DiagnosticUnreachable, Detail: "读取回复中断"}
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, newDiagnosticHTTPError(op, response.StatusCode, "")
	}
	return raw, nil
}

func newDiagnosticHTTPError(op string, status int, code string) *DiagnosticError {
	failure := &DiagnosticError{Op: op, Status: status, Code: code}
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden:
		failure.Kind = DiagnosticUnauthorized
		failure.Detail = "宿主拒绝访问（无读取权限）"
	case http.StatusNotFound, http.StatusNotImplemented:
		failure.Kind = DiagnosticMissing
		failure.Detail = "宿主没有提供该只读接口（构建可能不包含它）"
	default:
		failure.Kind = DiagnosticRejected
		failure.Detail = fmt.Sprintf("宿主以 HTTP %d 拒绝了只读请求", status)
	}
	return failure
}

func newDiagnosticError(op string, err error) *DiagnosticError {
	var connectErr *ConnectError
	if errors.As(err, &connectErr) {
		failure := newDiagnosticHTTPError(op, connectErr.Status, connectErr.Code)
		switch {
		case IsConnectCode(connectErr, "unauthenticated", "permission_denied", "unauthorized"):
			failure.Kind = DiagnosticUnauthorized
			failure.Detail = "宿主拒绝访问（无读取权限）"
		case IsConnectCode(connectErr, "not_found", "unimplemented"):
			failure.Kind = DiagnosticMissing
			failure.Detail = "宿主没有提供该只读接口（构建可能不包含它）"
		}
		return failure
	}
	if errors.Is(err, context.DeadlineExceeded) || isTimeoutError(err) {
		return &DiagnosticError{Op: op, Kind: DiagnosticTimeout, Detail: "读取超过只读预算，已放弃"}
	}
	var syntax *json.SyntaxError
	var typeErr *json.UnmarshalTypeError
	if errors.As(err, &syntax) || errors.As(err, &typeErr) {
		return &DiagnosticError{Op: op, Kind: DiagnosticDecode, Detail: "宿主回复无法解析（字段可能与当前客户端不一致）"}
	}
	return &DiagnosticError{Op: op, Kind: DiagnosticUnreachable, Detail: "连不上宿主或回复读取中断"}
}

func isTimeoutError(err error) bool {
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}
