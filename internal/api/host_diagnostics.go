package api

import (
	"context"
	"debug/buildinfo"
	"errors"
	"net/http"
	"os"
	"runtime/debug"
	"time"

	"github.com/kksty/saker/internal/aop"
)

const scanDiagnosticNote = "scan 节点不提供 /api/manifest，也没有自报版本的只读接口；上面的 Hub 版本与产品声明只代表 Hub，不能当作 scan 的版本或能力。"

type diagnosticProblem struct {
	Code        string `json:"code"`
	Reason      string `json:"reason"`
	HTTPStatus  int    `json:"http_status,omitempty"`
	ConnectCode string `json:"connect_code,omitempty"`
}

type sakerBuildDiagnostic struct {
	Available bool               `json:"available"`
	Source    string             `json:"source"`
	Version   string             `json:"version,omitempty"`
	Revision  string             `json:"revision,omitempty"`
	Dirty     *bool              `json:"dirty,omitempty"`
	GoVersion string             `json:"go_version,omitempty"`
	BuildTags string             `json:"build_tags,omitempty"`
	BuiltAt   string             `json:"built_at,omitempty"`
	Problem   *diagnosticProblem `json:"problem,omitempty"`
}

type hubStatusDiagnostic struct {
	Available           bool               `json:"available"`
	Source              string             `json:"source"`
	Version             string             `json:"version,omitempty"`
	ConfigLoaded        *bool              `json:"config_loaded,omitempty"`
	LLMAvailable        *bool              `json:"llm_available,omitempty"`
	LLMProvider         string             `json:"llm_provider,omitempty"`
	LLMModel            string             `json:"llm_model,omitempty"`
	LLMAPIKeyConfigured *bool              `json:"llm_api_key_configured,omitempty"`
	Agents              *uint32            `json:"agents,omitempty"`
	Problem             *diagnosticProblem `json:"problem,omitempty"`
}

type manifestDiagnostic struct {
	Available    bool                     `json:"available"`
	Source       string                   `json:"source"`
	Scope        string                   `json:"scope"`
	Product      string                   `json:"product,omitempty"`
	Version      string                   `json:"version,omitempty"`
	Capabilities []aop.ManifestCapability `json:"capabilities,omitempty"`
	Profiles     []aop.ManifestProfile    `json:"profiles,omitempty"`
	Problem      *diagnosticProblem       `json:"problem,omitempty"`
}

type scanDiagnosticScope struct {
	ManifestAvailable bool   `json:"manifest_available"`
	VersionKnown      bool   `json:"version_known"`
	Note              string `json:"note"`
}

type hostDiagnosticsResponse struct {
	Disk      map[string]sakerBuildDiagnostic `json:"disk"`
	Saved     modelIdentity                   `json:"saved"`
	Effective modelIdentity                   `json:"effective"`
	Node      string                          `json:"node"`
	CheckedAt time.Time                       `json:"checked_at"`
	Saker     sakerBuildDiagnostic            `json:"saker"`
	Hub       hubStatusDiagnostic             `json:"hub"`
	Manifest  manifestDiagnostic              `json:"manifest"`
	Scan      scanDiagnosticScope             `json:"scan"`
}

func (s *Server) hostDiagnostics(w http.ResponseWriter, r *http.Request) {
	node := s.localNode()
	view := hostDiagnosticsResponse{
		Node:      node,
		CheckedAt: time.Now().UTC(),
		Saker:     sakerProcessBuild(),
		Hub:       hubStatusDiagnostic{Source: "SystemService.GetStatus"},
		Manifest:  manifestDiagnostic{Source: "GET /api/manifest", Scope: "hub"},
		Scan:      scanDiagnosticScope{ManifestAvailable: false, VersionKnown: false, Note: scanDiagnosticNote},
	}
	exe, _ := os.Executable()
	hub, scan := "", ""
	if s.LocalBinaryPaths != nil {
		hub, scan = s.LocalBinaryPaths()
	}
	view.Disk = map[string]sakerBuildDiagnostic{"saker": diskBuild(exe), "hub": diskBuild(hub), "scan": diskBuild(scan)}
	if s.SavedModelIdentity != nil {
		view.Saved.Provider, view.Saved.Model, view.Saved.Available = s.SavedModelIdentity()
	}
	if s.ModelSettings != nil {
		view.Effective.Provider, view.Effective.Model, _ = s.ModelSettings()
		view.Effective.Available = true
	}
	base, token, _, ok := s.hostForNode(node)
	if !ok {
		problem := &diagnosticProblem{
			Code:   "host_unavailable",
			Reason: "本机没有可拨号的 AOP 宿主（未启动或未配置本机 Hub），诊断不可用；这不影响已有的宿主就绪判断",
		}
		view.Hub.Problem = problem
		view.Manifest.Problem = problem
		writeJSON(w, http.StatusOK, view)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), hostReadTimeout)
	defer cancel()
	client := aop.New(base, token)

	status, statusErr := client.SystemStatus(ctx)
	view.Hub.Version = status.Version
	view.Hub.ConfigLoaded = status.ConfigLoaded
	view.Hub.LLMAvailable = status.LLMAvailable
	view.Hub.LLMProvider = status.LLMProvider
	view.Hub.LLMModel = status.LLMModel
	view.Hub.LLMAPIKeyConfigured = status.LLMAPIKeyConfigured
	view.Hub.Agents = status.Agents
	if statusErr != nil {
		view.Hub.Available = aop.DiagnosticKind(statusErr) == aop.DiagnosticEmptyVersion
		view.Hub.Problem = diagnosticProblemOf(statusErr)
	} else {
		view.Hub.Available = true
	}

	manifest, manifestErr := client.ProductManifest(ctx)
	view.Manifest.Product = manifest.Product
	view.Manifest.Version = manifest.Version
	view.Manifest.Capabilities = manifest.Capabilities
	view.Manifest.Profiles = manifest.Profiles
	if manifestErr != nil {
		view.Manifest.Available = aop.DiagnosticKind(manifestErr) == aop.DiagnosticEmptyVersion
		view.Manifest.Problem = diagnosticProblemOf(manifestErr)
	} else {
		view.Manifest.Available = true
	}

	writeJSON(w, http.StatusOK, view)
}

func sakerProcessBuild() sakerBuildDiagnostic {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return sakerBuildDiagnostic{
			Source: "debug.ReadBuildInfo",
			Problem: &diagnosticProblem{
				Code:   "unavailable",
				Reason: "当前进程没有可读的 Go 构建信息，无法自报构建",
			},
		}
	}
	return projectBuild(info, "debug.ReadBuildInfo")
}

type modelIdentity struct {
	Available bool   `json:"available"`
	Provider  string `json:"provider,omitempty"`
	Model     string `json:"model,omitempty"`
}

func diskBuild(path string) sakerBuildDiagnostic {
	const source = "debug/buildinfo.ReadFile"
	if path != "" {
		if info, err := buildinfo.ReadFile(path); err == nil {
			return projectBuild(info, source)
		}
	}
	return sakerBuildDiagnostic{Source: source, Problem: &diagnosticProblem{Code: "unavailable", Reason: "无法读取磁盘构建信息"}}
}

func projectBuild(info *debug.BuildInfo, source string) sakerBuildDiagnostic {
	out := sakerBuildDiagnostic{
		Available: true, Source: source,
		Version:   info.Main.Version,
		GoVersion: info.GoVersion,
	}
	for _, setting := range info.Settings {
		switch setting.Key {
		case "vcs.revision":
			out.Revision = setting.Value
		case "vcs.time":
			out.BuiltAt = setting.Value
		case "vcs.modified":
			modified := setting.Value == "true"
			out.Dirty = &modified
		case "-tags":
			out.BuildTags = setting.Value
		}
	}
	return out
}

func diagnosticProblemOf(err error) *diagnosticProblem {
	var failure *aop.DiagnosticError
	if !errors.As(err, &failure) {
		return &diagnosticProblem{Code: "read_failed", Reason: "只读诊断读取失败"}
	}
	return &diagnosticProblem{
		Code:        failure.Kind,
		Reason:      diagnosticReason(failure),
		HTTPStatus:  failure.Status,
		ConnectCode: failure.Code,
	}
}

func diagnosticReason(failure *aop.DiagnosticError) string {
	switch failure.Kind {
	case aop.DiagnosticUnreachable:
		return "连不上本机 Hub（端点无响应或进程未运行）；这不影响已有的宿主就绪判断"
	case aop.DiagnosticTimeout:
		return "读取超过 5 秒只读预算，已放弃；诊断不阻塞其他操作，可稍后重试"
	case aop.DiagnosticUnauthorized:
		return "没有读取权限（Hub 返回 401/403 或 unauthenticated），检查节点访问令牌"
	case aop.DiagnosticMissing:
		return "Hub 没有提供这个只读接口（404 / not_found / unimplemented）；当前构建可能不包含它"
	case aop.DiagnosticEmptyVersion:
		return "Hub 回复里没有版本，保持未知，不把其他构建的版本套用过来"
	case aop.DiagnosticDecode:
		return "回复无法解析（接口字段可能与当前 Saker 客户端不一致），保持未知"
	case aop.DiagnosticRejected:
		if failure.Status != 0 {
			return "Hub 以非 2xx 状态拒绝了只读请求，具体接口不可用；保持未知"
		}
		return "Hub 拒绝了只读请求；保持未知"
	default:
		return "只读诊断读取失败；保持未知"
	}
}
