package buildinfo

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kksty/saker/internal/board"
	"github.com/kksty/saker/internal/bundle"
	"github.com/kksty/saker/internal/ioa"
	"github.com/kksty/saker/internal/store"
)

const ManifestVersion = 1

const ManifestPath = ".build/build-manifest.json"

type Manifest struct {
	ManifestVersion int             `json:"manifest_version"`
	GeneratedAt     string          `json:"generated_at"`
	Source          SourceIdentity  `json:"source"`
	Harness         HarnessIdentity `json:"harness"`
	AOPProto        *AOPProtoInfo   `json:"aop_proto,omitempty"`
	ControlPlane    ControlPlane    `json:"control_plane"`
	Versions        Versions        `json:"versions"`
	Platform        Platform        `json:"platform"`
	Model           ModelInfo       `json:"model"`
	Gate            *GateInfo       `json:"gate,omitempty"`
}

type SourceIdentity struct {
	Root           string          `json:"root"`
	Commit         string          `json:"commit"`
	Branch         string          `json:"branch"`
	Subject        string          `json:"subject"`
	Dirty          bool            `json:"dirty"`
	PatchSHA256    string          `json:"patch_sha256"`
	Untracked      []UntrackedFile `json:"untracked"`
	Submodules     []Submodule     `json:"submodules"`
	Status         []string        `json:"status"`
	SubmoduleError *string         `json:"submodule_error,omitempty"`
}

type UntrackedFile struct {
	Path   string `json:"path"`
	Kind   string `json:"kind"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

type Submodule struct {
	Path         string `json:"path"`
	Commit       string `json:"commit"`
	PinnedCommit string `json:"pinned_commit"`
	Initialized  bool   `json:"initialized"`
}

type HarnessIdentity struct {
	SourceDir     string   `json:"source_dir"`
	SourceMissing bool     `json:"source_missing,omitempty"`
	Commit        *string  `json:"commit"`
	Branch        *string  `json:"branch"`
	Subject       *string  `json:"subject"`
	Dirty         *bool    `json:"dirty"`
	SourceError   *string  `json:"source_error,omitempty"`
	Binaries      []Binary `json:"binaries"`
}

type ControlPlane struct {
	BinDir   string   `json:"bin_dir"`
	Binaries []Binary `json:"binaries"`
}

type Binary struct {
	Name            string  `json:"name"`
	Path            string  `json:"path"`
	Size            int64   `json:"size"`
	SHA256          string  `json:"sha256"`
	Missing         bool    `json:"missing,omitempty"`
	Version         string  `json:"version"`
	VersionError    *string `json:"version_error"`
	VersionExitCode *int    `json:"version_exit_code,omitempty"`
}

type Versions struct {
	IOAProtocol   int `json:"ioa_protocol"`
	StoreSchema   int `json:"store_schema"`
	Bundle        int `json:"bundle"`
	BundleProject int `json:"bundle_project"`
	Graph         int `json:"graph"`
}

type Platform struct {
	GOOS        string            `json:"goos"`
	GOARCH      string            `json:"goarch"`
	GOVersion   string            `json:"go_version"`
	NodeVersion *string           `json:"node_version"`
	PNPMVersion *string           `json:"pnpm_version"`
	GitVersion  *string           `json:"git_version"`
	Errors      map[string]string `json:"errors,omitempty"`
}

type ModelInfo struct {
	ConfigPath    string     `json:"config_path"`
	ConfigPresent bool       `json:"config_present"`
	ActiveProfile *string    `json:"active_profile"`
	Provider      *string    `json:"provider"`
	Protocol      *string    `json:"protocol"`
	ModelID       *string    `json:"model_id"`
	BaseURL       *string    `json:"base_url"`
	BaseURLPath   *string    `json:"base_url_path,omitempty"`
	APIKeyPresent bool       `json:"api_key_present"`
	Probe         *ProbeInfo `json:"probe,omitempty"`
	Error         *string    `json:"error,omitempty"`
}

type ProbeInfo struct {
	Probed           bool    `json:"probed"`
	Available        bool    `json:"available"`
	Reason           *string `json:"reason"`
	ReturnedModel    *string `json:"returned_model"`
	UpstreamModel    *string `json:"upstream_model"`
	UpstreamProvider *string `json:"upstream_provider"`
	HTTPStatus       *int    `json:"http_status"`
	FinishReason     *string `json:"finish_reason,omitempty"`
	LatencyMS        int64   `json:"latency_ms"`
	Error            *string `json:"error"`
}

type GateInfo struct {
	StartedAt  string             `json:"started_at"`
	FinishedAt string             `json:"finished_at"`
	Skips      Skips              `json:"skips"`
	Checks     []Check            `json:"checks"`
	Embedded   *EmbeddedArtifacts `json:"embedded_artifacts,omitempty"`
}

type Skips struct {
	Web     bool `json:"web"`
	Harness bool `json:"harness"`
}

type Check struct {
	Name       string `json:"name"`
	DurationMS int64  `json:"duration_ms"`
	Skipped    bool   `json:"skipped,omitempty"`
	SkipReason string `json:"skip_reason,omitempty"`
}

type EmbeddedArtifacts struct {
	Dir          string   `json:"dir"`
	BeforeStatus []string `json:"before_status"`
	AfterStatus  []string `json:"after_status"`
	BeforeSHA256 string   `json:"before_sha256"`
	AfterSHA256  string   `json:"after_sha256"`
	Changed      []string `json:"changed"`
}

type Options struct {
	Root          string
	HarnessDir    string
	BinDir        string
	HarnessConfig string
	ProbeModel    bool
	ProbeTimeout  time.Duration
	AOPProto      *AOPProtoInfo
	Gate          *GateInfo
}

func Collect(ctx context.Context, opts Options) (*Manifest, error) {
	if strings.TrimSpace(opts.Root) == "" {
		return nil, fmt.Errorf("缺少仓库根目录")
	}
	root, err := filepath.Abs(opts.Root)
	if err != nil {
		return nil, fmt.Errorf("解析仓库根目录：%w", err)
	}
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		return nil, fmt.Errorf("仓库根目录不可用：%s", root)
	}

	source, err := collectSource(root)
	if err != nil {
		return nil, err
	}

	binDir := opts.BinDir
	if strings.TrimSpace(binDir) == "" {
		binDir = "bin"
	}
	goos, goarch := targetPlatform()
	exe := executableSuffix(goos)

	aopProto := opts.AOPProto
	if aopProto == nil {
		aopProto = CheckAOPProto(root, opts.HarnessDir)
	}

	m := &Manifest{
		ManifestVersion: ManifestVersion,
		GeneratedAt:     time.Now().UTC().Format(time.RFC3339),
		Source:          source,
		Harness:         collectHarness(root, opts.HarnessDir, binDir, exe),
		AOPProto:        aopProto,
		ControlPlane: ControlPlane{
			BinDir: manifestPath(root, binDir),
			Binaries: []Binary{
				collectBinary(root, "saker", filepath.Join(binDir, "saker"+exe)),
				collectBinary(root, "saker-repair", filepath.Join(binDir, "saker-repair"+exe)),
			},
		},
		Versions: Versions{
			IOAProtocol:   ioa.ProtocolVersion,
			StoreSchema:   store.CurrentSchemaVersion(),
			Bundle:        bundle.Version,
			BundleProject: bundle.ProjectVersion,
			Graph:         board.GraphVersion,
		},
		Platform: collectPlatform(goos, goarch),
		Model:    collectModel(ctx, root, opts),
		Gate:     opts.Gate,
	}
	if m.Gate != nil {
		m.Gate.FinishedAt = time.Now().UTC().Format(time.RFC3339)
	}
	return m, nil
}

func Write(path string, m *Manifest) error {
	return writeManifest(path, m)
}

func ManifestRelPath(root, path string) string {
	return manifestPath(root, path)
}
