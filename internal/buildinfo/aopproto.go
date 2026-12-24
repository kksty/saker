package buildinfo

import (
	"fmt"
	"strings"
)

const (
	AOPProtoStatusOK       = VendoredStatusOK
	AOPProtoStatusMismatch = VendoredStatusMismatch
	AOPProtoStatusSkipped  = VendoredStatusSkipped
)

type AOPProtoRewrite struct {
	Harness  string
	Vendored string
}

const (
	harnessAOPProto      = "github.com/chainreactors/cyber/aop"
	harnessAOPOperation  = harnessAOPProto + "/operation"
	harnessCoreTypes     = "github.com/chainreactors/cyber/core/types"
	vendoredAOPProto     = "github.com/kksty/saker/internal/aop/pb"
	vendoredAOPOperation = "github.com/kksty/saker/internal/aop/operation"
	vendoredCoreTypes    = "github.com/kksty/saker/internal/aop/types"
)

var aopProtoImportRewrites = []AOPProtoRewrite{
	{Harness: harnessAOPOperation, Vendored: vendoredAOPOperation},
	{Harness: harnessAOPProto, Vendored: vendoredAOPProto},
}

var aopTypesImportRewrites = []AOPProtoRewrite{
	{Harness: harnessAOPOperation, Vendored: vendoredAOPOperation},
	{Harness: harnessAOPProto, Vendored: vendoredAOPProto},
	{Harness: harnessCoreTypes, Vendored: vendoredCoreTypes},
}

type AOPProtoFile struct {
	Name            string
	HarnessPath     string
	VendoredPath    string
	VendoredPackage string
	Rewrites        []AOPProtoRewrite
}

var AOPProtoFiles = []AOPProtoFile{
	{Name: "aop/chat", HarnessPath: "aop/chat.pb.go", VendoredPath: "internal/aop/pb/chat.pb.go"},
	{Name: "aop/content", HarnessPath: "aop/content.pb.go", VendoredPath: "internal/aop/pb/content.pb.go"},
	{Name: "aop/envelope", HarnessPath: "aop/envelope.pb.go", VendoredPath: "internal/aop/pb/envelope.pb.go"},
	{Name: "aop/event", HarnessPath: "aop/event.pb.go", VendoredPath: "internal/aop/pb/event.pb.go"},
	{Name: "aop/protocol", HarnessPath: "aop/protocol.pb.go", VendoredPath: "internal/aop/pb/protocol.pb.go"},
	{Name: "aop/value", HarnessPath: "aop/value.pb.go", VendoredPath: "internal/aop/pb/value.pb.go"},
	{Name: "aop/operation", HarnessPath: "aop/operation/protocol.pb.go", VendoredPath: "internal/aop/operation/protocol.pb.go"},
	{Name: "aop/pty", HarnessPath: "aop/pty/protocol.pb.go", VendoredPath: "internal/aop/pty/protocol.pb.go"},
	{Name: "aop/tool", HarnessPath: "aop/tool/protocol.pb.go", VendoredPath: "internal/aop/tool/protocol.pb.go", Rewrites: aopProtoImportRewrites},
	{Name: "aop/traffic", HarnessPath: "aop/traffic/protocol.pb.go", VendoredPath: "internal/aop/traffic/protocol.pb.go", Rewrites: aopProtoImportRewrites},
	{Name: "types/command", HarnessPath: "core/types/command.pb.go", VendoredPath: "internal/aop/types/command.pb.go", Rewrites: aopTypesImportRewrites},
	{Name: "types/agent", HarnessPath: "core/types/agent.pb.go", VendoredPath: "internal/aop/types/agent.pb.go", Rewrites: aopTypesImportRewrites},
	{Name: "types/chat", HarnessPath: "core/types/chat.pb.go", VendoredPath: "internal/aop/types/chat.pb.go", Rewrites: aopTypesImportRewrites},
	{Name: "types/config", HarnessPath: "core/types/config.pb.go", VendoredPath: "internal/aop/types/config.pb.go"},
	{Name: "exts/guardrail", HarnessPath: "exts/guardrail/guardrail.pb.go", VendoredPath: "internal/aop/guardrail/guardrail.pb.go", Rewrites: aopProtoImportRewrites},
}

func aopProtoSpec() vendoredCheckSpec {
	pairs := make([]vendoredFilePair, 0, len(AOPProtoFiles))
	for _, file := range AOPProtoFiles {
		pairs = append(pairs, vendoredFilePair{
			Name:            file.Name,
			HarnessPath:     file.HarnessPath,
			VendoredPath:    file.VendoredPath,
			VendoredPackage: file.VendoredPackage,
			Rewrites:        file.Rewrites,
		})
	}
	return vendoredCheckSpec{
		ShortName:       "AOP proto",
		TableTitle:      "vendored AOP 生成文件",
		MismatchTitle:   "AOP 生成代码",
		Noun:            "生成文件",
		FingerprintSeed: "saker-aop-proto-v1\n",
		FixHint: "修复：从 harness 源重新同步 vendored 生成文件（只复制上游生成文件，不改语义）：\n" +
			"  Windows:     pwsh -File scripts/sync-aop-protos.ps1\n" +
			"  Linux/macOS: ./scripts/sync-aop-protos.sh\n" +
			"不要手改 vendored 的 .pb.go；升级流程见 CONTRIBUTING.md。",
		Pairs: pairs,
	}
}

func AOPProtoFileSHA256(content []byte, file AOPProtoFile) string {
	return vendoredFileSHA256(content, vendoredRules{VendoredPackage: file.VendoredPackage, Rewrites: file.Rewrites})
}

func AOPProtoVendoredContent(harnessContent []byte, file AOPProtoFile) []byte {
	return vendoredContent(harnessContent, vendoredRules{VendoredPackage: file.VendoredPackage, Rewrites: file.Rewrites})
}

func CheckAOPProto(root, harnessDir string) *AOPProtoInfo {
	return checkVendoredFiles(root, harnessDir, aopProtoSpec())
}

func AOPProtoSkipReason(root, harnessDir string) string {
	return vendoredSkipReason(root, harnessDir, aopProtoSpec().TableTitle)
}

func AOPProtoMismatchMessage(info *AOPProtoInfo) string {
	return vendoredMismatchMessage(info, aopProtoSpec())
}

func AOPProtoSummary(info *AOPProtoInfo) string {
	return vendoredSummary(info, aopProtoSpec())
}

func SyncAOPProto(root, harnessDir string, dryRun bool) (*AOPProtoSyncResult, error) {
	return syncVendoredFiles(root, harnessDir, aopProtoSpec(), copyVendoredProtocolFile, dryRun)
}

func harnessCommit(dir string) (string, error) {
	out, err := gitOutput(dir, "rev-parse", "HEAD")
	if err != nil {
		return "", err
	}
	commit := strings.TrimSpace(out)
	if commit == "" {
		return "", fmt.Errorf("空 commit")
	}
	return commit, nil
}
