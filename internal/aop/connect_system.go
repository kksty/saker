package aop

// On-demand, read-only host diagnostics: what version and configuration the
// running Hub reports, and what product capabilities it declares.
//
// These two reads are deliberately separate from connect.go. They are not part
// of the vendored AOP type gate, and they exist only for an operator who asks
// "why does this machine behave differently from the source tree / the other
// binary?". Nothing here dispatches, writes, or feeds readiness: a failed read
// returns a classified reason and the caller shows it in one panel.
//
// Hand-written shapes, and why. internal/aop/types is generated from the
// vendored AOP protos (agent/chat/command/config only); upstream db2ac2c2 also
// has:
//
//	proto/types/system.proto   SystemStatus{version, llm_available,
//	    llm_provider, llm_model, llm_api_key_configured, config_path,
//	    config_loaded, agents, server_url} returned by
//	    cyber.rpc.system.SystemService/GetStatus;
//	pkg/web/manifest.go        GET /api/manifest -> {product, version,
//	    capabilities[{id,title,version,api_routes,aop_types,ui_contributions}],
//	    profiles[{id,title}]}.
//
// Neither shape is in Saker's vendoring gate. If the Hub build does not serve
// the route, or upstream renames a field, the answer must stay "unknown" — the
// structs below keep every optional field as a pointer and a missing/renamed
// document returns a typed failure instead of zero values that would look like
// "the Hub reported nothing". config_path is deliberately not decoded at all:
// the console must never display a configuration path, credentials or raw
// configuration, so the document is reduced to the fields that explain a
// version/capability difference.
//
// The product declaration is Hub-only. The scan node does not serve
// /api/manifest (docs/06 §4: zero route hits in the scan binary), so callers
// must keep it attributed to the Hub and must not copy it onto the scan node.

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

// connectSystemService is the generated service name from cyber-harness
// pkg/rpc (proto/rpc/system.proto). It stays a literal like the other Connect
// services so a build without it fails with a clear 404, not a silent decode.
const connectSystemService = "cyber.rpc.system.SystemService"

// manifestPath is a plain HTTP GET route from cyber-harness pkg/web/manifest.go,
// not a Connect procedure. Only the Hub serves it.
const manifestPath = "/api/manifest"

// DiagnosticError kinds. Callers classify a failed diagnostic read with these
// values instead of parsing text; the console prints one sentence per kind.
const (
	// DiagnosticUnreachable: no HTTP answer at all (connection refused, DNS,
	// reset, truncated body). The host may be stopped.
	DiagnosticUnreachable = "unreachable"
	// DiagnosticTimeout: the read did not finish inside the caller's read
	// budget (hostReadTimeout in internal/api, 5 seconds).
	DiagnosticTimeout = "timeout"
	// DiagnosticUnauthorized: the host answered 401/403 or Connect
	// unauthenticated/permission_denied: the token has no read permission.
	DiagnosticUnauthorized = "unauthorized"
	// DiagnosticMissing: the route does not exist on this build (404/501,
	// Connect not_found/unimplemented). The build may predate the interface.
	DiagnosticMissing = "endpoint_missing"
	// DiagnosticEmptyVersion: the read succeeded but the version field is
	// absent/empty. Kept as a failure so "unknown" is never shown as a version.
	DiagnosticEmptyVersion = "version_empty"
	// DiagnosticDecode: the host answered 2xx with a document this client
	// cannot decode (malformed JSON, or a field renamed to another type).
	DiagnosticDecode = "decode_failed"
	// DiagnosticRejected: the host refused the read with another code/status.
	DiagnosticRejected = "rejected"
)

// DiagnosticError is one classified failure of a read-only diagnostic request.
// It never carries the host's response body: the reason is fixed per kind so a
// configuration path or credential can never leak through an error message.
// It is a value so errors.As works across wrapped errors.
type DiagnosticError struct {
	// Op is the read that failed: "SystemService.GetStatus" or
	// "GET /api/manifest".
	Op string
	// Kind is one of the Diagnostic* constants above.
	Kind string
	// Status is the HTTP status when the transport answered, else 0.
	Status int
	// Code is the Connect error code when the host sent one, else "".
	Code string
	// Detail is a short, fixed explanation for the kind (never host text).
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

// DiagnosticKind returns the classification of err, or "" when err is not a
// DiagnosticError.
func DiagnosticKind(err error) string {
	var de *DiagnosticError
	if !errors.As(err, &de) {
		return ""
	}
	return de.Kind
}

// HubStatus is the Hub-process self-report reduced to the fields that explain
// a version/capability difference. Pointers are nil when the Hub did not send
// the field (proto JSON omits unpopulated values), so nil is "unknown", not
// "false". ConfigPath is absent on purpose.
type HubStatus struct {
	Version             string
	LLMAvailable        *bool
	LLMProvider         string
	LLMModel            string
	LLMAPIKeyConfigured *bool
	ConfigLoaded        *bool
	Agents              *uint32
}

// ManifestCapability is one product capability the Hub declares.
type ManifestCapability struct {
	ID      string `json:"id"`
	Title   string `json:"title,omitempty"`
	Version string `json:"version,omitempty"`
}

// ManifestProfile is one external node product the Hub says it can connect.
type ManifestProfile struct {
	ID    string `json:"id"`
	Title string `json:"title,omitempty"`
}

// ProductManifest is the Hub product declaration reduced to identity, version,
// capabilities and profiles. API routes, AOP types and UI contributions are
// dropped: they are not needed to explain a version/capability difference.
type ProductManifest struct {
	Product      string
	Version      string
	Capabilities []ManifestCapability
	Profiles     []ManifestProfile
}

// systemStatusDocument is the hand-written minimal shape of
// cyber.system.GetStatusResponse. See the file comment: this shape comes from
// upstream db2ac2c2 and did not enter the vendoring gate, so every field is
// optional and a document without "status" is a decode failure, not an empty
// successful read.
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

// SystemStatus reads the Hub's own SystemService.GetStatus. The Connect call
// reuses ConnectJSON (Content-Type: application/json, Connect-Protocol-Version:
// 1, Bearer token, request body {}). A transport rejection is classified into
// a DiagnosticError; an answered read with an empty version also returns the
// parsed fields together with a DiagnosticEmptyVersion failure, so the panel
// can say "version unknown" without discarding the rest.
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

// ProductManifest reads the Hub's product declaration at GET /api/manifest.
// Only the Hub serves this route; a scan endpoint answers 404 and that is
// reported as DiagnosticMissing rather than an invented declaration. Unknown
// document fields are discarded by decoding into the reduced structs.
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

// diagnosticGet performs the one non-Connect GET. The same Bearer token the
// AOP transport uses authenticates /api/* on the Hub; no credential or raw body
// leaves this function. The body cap keeps a misbehaving endpoint from growing
// the console response.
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

// newDiagnosticHTTPError classifies one non-2xx answer.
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

// newDiagnosticError classifies what ConnectJSON (or a transport) returned.
func newDiagnosticError(op string, err error) *DiagnosticError {
	var connectErr *ConnectError
	if errors.As(err, &connectErr) {
		failure := newDiagnosticHTTPError(op, connectErr.Status, connectErr.Code)
		// The Connect code can be more precise than the HTTP status (a proxy
		// may translate both to 200/500), so the code wins when it says
		// "no permission" or "no such interface".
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
	// Anything left is a transport failure: the request never produced a
	// readable 2xx document.
	return &DiagnosticError{Op: op, Kind: DiagnosticUnreachable, Detail: "连不上宿主或回复读取中断"}
}

func isTimeoutError(err error) bool {
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}
