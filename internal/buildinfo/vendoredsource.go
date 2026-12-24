package buildinfo

import (
	"strings"
)

type VendoredSourceFile struct {
	Name            string
	HarnessPath     string
	VendoredPath    string
	VendoredPackage string
	Rewrites        []AOPProtoRewrite
	HeaderTemplate  string
}

var VendoredSources = []VendoredSourceFile{
	{
		Name:            "ioa/protocol",
		HarnessPath:     "core/collaboration/message.go",
		VendoredPath:    "internal/ioa/protocol/message.go",
		VendoredPackage: "protocol",
		HeaderTemplate: "// Vendored from cyber-harness (github.com/chainreactors/cyber).\n" +
			"//\n" +
			"// Source: core/collaboration/message.go\n" +
			"// Checkout: saker/fixes @ {{commit}}\n" +
			"//\n" +
			"// Only the package clause and this header differ from the upstream file.\n" +
			"// Do not hand-edit: sync with `go run ./cmd/saker-gate -sync-vendored-sources`\n" +
			"// and see internal/ioa/protocol/README.md.",
	},
}

const vendoredSourceFixHint = "修复：从 harness 源重新同步 vendored Go 源文件（只复制上游源文件，只改 package 与来源头）：\n" +
	"  go run ./cmd/saker-gate -sync-vendored-sources\n" +
	"不要手改 vendored 源文件；升级流程见 CONTRIBUTING.md 与 internal/ioa/protocol/README.md。"

type VendoredSourceInfo = vendoredCheckInfo

type VendoredSourceSyncFile = vendoredSyncFile

type VendoredSourceSyncResult = vendoredSyncResult

func (f VendoredSourceFile) pair() vendoredFilePair {
	return vendoredFilePair{
		Name:            f.Name,
		HarnessPath:     f.HarnessPath,
		VendoredPath:    f.VendoredPath,
		VendoredPackage: f.VendoredPackage,
		Rewrites:        f.Rewrites,
	}
}

func vendoredSourceSpec() vendoredCheckSpec {
	pairs := make([]vendoredFilePair, 0, len(VendoredSources))
	for _, file := range VendoredSources {
		pairs = append(pairs, file.pair())
	}
	return vendoredCheckSpec{
		ShortName:       "vendored 源",
		TableTitle:      "vendored Go 源文件",
		MismatchTitle:   "vendored Go 源文件",
		Noun:            "源文件",
		FingerprintSeed: "saker-vendored-source-v1\n",
		FixHint:         vendoredSourceFixHint,
		Pairs:           pairs,
	}
}

func VendoredSourceSHA256(content []byte, file VendoredSourceFile) string {
	return vendoredFileSHA256(content, vendoredRules{VendoredPackage: file.VendoredPackage, Rewrites: file.Rewrites})
}

func VendoredSourceContent(harnessContent []byte, file VendoredSourceFile, commit string) []byte {
	return vendoredSourceCopy(harnessContent, file.pair(), file.HeaderTemplate, commit)
}

func vendoredSourceCopy(harnessContent []byte, pair vendoredFilePair, header, commit string) []byte {
	text := strings.ReplaceAll(string(harnessContent), "\r\n", "\n")
	lines := strings.Split(text, "\n")
	packageAt := -1
	for i, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "package ") {
			packageAt = i
			break
		}
	}
	if packageAt < 0 {
		packageAt = 0
	}
	body := append([]string(nil), lines[packageAt:]...)
	if pkg := strings.TrimSpace(pair.VendoredPackage); pkg != "" && len(body) > 0 {
		body[0] = "package " + pkg
	}
	var b strings.Builder
	b.WriteString(strings.ReplaceAll(header, "{{commit}}", vendoredHeaderCommit(commit)))
	b.WriteString("\n")
	for _, line := range body {
		b.WriteString(line)
		b.WriteByte('\n')
	}
	return []byte(strings.TrimRight(b.String(), "\n") + "\n")
}

func vendoredHeaderCommit(commit string) string {
	commit = strings.TrimSpace(commit)
	if commit == "" {
		return "unknown"
	}
	return commit
}

func CheckVendoredSources(root, harnessDir string) *VendoredSourceInfo {
	return checkVendoredFiles(root, harnessDir, vendoredSourceSpec())
}

func VendoredSourceSkipReason(root, harnessDir string) string {
	return vendoredSkipReason(root, harnessDir, vendoredSourceSpec().TableTitle)
}

func VendoredSourceMismatchMessage(info *VendoredSourceInfo) string {
	return vendoredMismatchMessage(info, vendoredSourceSpec())
}

func VendoredSourceSummary(info *VendoredSourceInfo) string {
	return vendoredSummary(info, vendoredSourceSpec())
}

func SyncVendoredSources(root, harnessDir string, dryRun bool) (*VendoredSourceSyncResult, error) {
	headers := make(map[string]string, len(VendoredSources))
	for _, file := range VendoredSources {
		headers[file.VendoredPath] = file.HeaderTemplate
	}
	return syncVendoredFiles(root, harnessDir, vendoredSourceSpec(), func(harnessContent []byte, pair vendoredFilePair, commit string) []byte {
		return vendoredSourceCopy(harnessContent, pair, headers[pair.VendoredPath], commit)
	}, dryRun)
}
