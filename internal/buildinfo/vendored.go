package buildinfo

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"go/scanner"
	"go/token"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const (
	VendoredStatusOK       = "ok"
	VendoredStatusMismatch = "mismatch"
	VendoredStatusSkipped  = "skipped"
)

type vendoredFilePair struct {
	Name            string
	HarnessPath     string
	VendoredPath    string
	VendoredPackage string
	Rewrites        []AOPProtoRewrite
}

type vendoredRules struct {
	VendoredPackage string
	Rewrites        []AOPProtoRewrite
}

func (p vendoredFilePair) rules() vendoredRules {
	return vendoredRules{VendoredPackage: p.VendoredPackage, Rewrites: p.Rewrites}
}

type vendoredFileDigest struct {
	Path        string `json:"path"`
	HarnessPath string `json:"harness_path"`
	SHA256      string `json:"sha256"`
	Matched     bool   `json:"matched"`
}

type AOPProtoFileDigest = vendoredFileDigest

type vendoredMismatch struct {
	Path        string `json:"path"`
	HarnessPath string `json:"harness_path"`
	SakerLine   int    `json:"saker_line,omitempty"`
	HarnessLine int    `json:"harness_line,omitempty"`
	Detail      string `json:"detail"`
}

type AOPProtoMismatch = vendoredMismatch

type vendoredCheckInfo struct {
	Status        string               `json:"status"`
	Reason        *string              `json:"reason,omitempty"`
	HarnessDir    string               `json:"harness_dir,omitempty"`
	HarnessCommit *string              `json:"harness_commit,omitempty"`
	SHA256        string               `json:"sha256"`
	Files         []vendoredFileDigest `json:"files"`
	Mismatches    []vendoredMismatch   `json:"mismatches,omitempty"`
}

type AOPProtoInfo = vendoredCheckInfo

type vendoredCheckSpec struct {
	ShortName       string
	TableTitle      string
	MismatchTitle   string
	Noun            string
	FingerprintSeed string
	FixHint         string
	Pairs           []vendoredFilePair
}

type canonicalVendoredLine struct {
	text      string
	line      int
	inLiteral bool
}

func canonicalVendoredLines(content []byte, rules vendoredRules) []canonicalVendoredLine {
	text := strings.ReplaceAll(string(content), "\r\n", "\n")
	lines := strings.Split(text, "\n")
	literalLines := multilineStringLines(text, len(lines))
	out := make([]canonicalVendoredLine, 0, len(lines))
	inImports := false
	for i, raw := range lines {
		if literalLines[i] {
			out = append(out, canonicalVendoredLine{text: raw, line: i + 1, inLiteral: true})
			continue
		}
		line := strings.TrimRight(raw, " \t\r")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "//") {
			continue
		}
		if strings.HasPrefix(trimmed, "import (") {
			inImports = true
		}
		if inImports || strings.HasPrefix(trimmed, "import ") {
			for _, rewrite := range rules.Rewrites {
				line = strings.ReplaceAll(line, rewrite.Vendored, rewrite.Harness)
			}
			if inImports && trimmed == ")" {
				inImports = false
			}
		}
		if strings.HasPrefix(line, "package ") {
			line = "package <normalized>"
		}
		out = append(out, canonicalVendoredLine{text: line, line: i + 1})
	}
	sortVendoredImportBlocks(out)
	return out
}

func multilineStringLines(source string, lineCount int) []bool {
	literalLines := make([]bool, lineCount)
	file := token.NewFileSet().AddFile("vendored.go", -1, len(source))
	var lexer scanner.Scanner
	lexer.Init(file, []byte(source), nil, 0)
	for pos, tok, value := lexer.Scan(); tok != token.EOF; pos, tok, value = lexer.Scan() {
		if tok != token.STRING || !strings.Contains(value, "\n") {
			continue
		}
		first := file.PositionFor(pos, false).Line - 1
		last := first + strings.Count(value, "\n")
		for i := first; i <= last; i++ {
			literalLines[i] = true
		}
	}
	return literalLines
}

func sortVendoredImportBlocks(lines []canonicalVendoredLine) {
	for i := 0; i < len(lines); i++ {
		if lines[i].inLiteral || strings.TrimSpace(lines[i].text) != "import (" {
			continue
		}
		end := i + 1
		for end < len(lines) && (lines[end].inLiteral || strings.TrimSpace(lines[end].text) != ")") {
			end++
		}
		if end >= len(lines) {
			return
		}
		block := lines[i+1 : end]
		sort.SliceStable(block, func(a, b int) bool { return block[a].text < block[b].text })
		i = end
	}
}

func canonicalVendoredBytes(content []byte, rules vendoredRules) []byte {
	var b strings.Builder
	for _, line := range canonicalVendoredLines(content, rules) {
		b.WriteString(line.text)
		b.WriteByte('\n')
	}
	return []byte(b.String())
}

func vendoredFileSHA256(content []byte, rules vendoredRules) string {
	sum := sha256.Sum256(canonicalVendoredBytes(content, rules))
	return hex.EncodeToString(sum[:])
}

func compareVendoredFiles(vendored, harness []byte, pair vendoredFilePair) *vendoredMismatch {
	rules := pair.rules()
	vendoredLines := canonicalVendoredLines(vendored, rules)
	harnessLines := canonicalVendoredLines(harness, rules)
	mismatch := &vendoredMismatch{Path: pair.VendoredPath, HarnessPath: pair.HarnessPath}
	limit := len(vendoredLines)
	if len(harnessLines) < limit {
		limit = len(harnessLines)
	}
	for i := 0; i < limit; i++ {
		if vendoredLines[i].text == harnessLines[i].text {
			continue
		}
		mismatch.SakerLine = vendoredLines[i].line
		mismatch.HarnessLine = harnessLines[i].line
		mismatch.Detail = fmt.Sprintf("saker 第 %d 行 %s 与 harness 第 %d 行 %s 不同",
			vendoredLines[i].line, clipText(vendoredLines[i].text, 160),
			harnessLines[i].line, clipText(harnessLines[i].text, 160))
		return mismatch
	}
	switch {
	case len(vendoredLines) > len(harnessLines):
		mismatch.SakerLine = vendoredLines[limit].line
		mismatch.Detail = fmt.Sprintf("saker 从第 %d 行起多出 %d 行规范化代码",
			vendoredLines[limit].line, len(vendoredLines)-len(harnessLines))
	case len(harnessLines) > len(vendoredLines):
		mismatch.HarnessLine = harnessLines[limit].line
		mismatch.Detail = fmt.Sprintf("saker 缺少 %d 行规范化代码（harness 从第 %d 行起）",
			len(harnessLines)-len(vendoredLines), harnessLines[limit].line)
	default:
		return nil
	}
	return mismatch
}

func vendoredContent(harnessContent []byte, rules vendoredRules) []byte {
	text := strings.ReplaceAll(string(harnessContent), "\r\n", "\n")
	lines := strings.Split(text, "\n")
	inImports := false
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "import (") {
			inImports = true
		}
		if inImports || strings.HasPrefix(trimmed, "import ") {
			for _, rewrite := range rules.Rewrites {
				lines[i] = strings.ReplaceAll(lines[i], rewrite.Harness, rewrite.Vendored)
			}
			if inImports && trimmed == ")" {
				inImports = false
			}
		}
	}
	text = strings.Join(lines, "\n")
	if pkg := strings.TrimSpace(rules.VendoredPackage); pkg != "" {
		text = renameVendoredPackage(text, pkg)
	}
	return []byte(text)
}

func renameVendoredPackage(text, pkg string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		if !strings.HasPrefix(strings.TrimSpace(line), "package ") {
			continue
		}
		indent := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
		lines[i] = indent + "package " + pkg
		break
	}
	return strings.Join(lines, "\n")
}

func checkVendoredFiles(root, harnessDir string, spec vendoredCheckSpec) *vendoredCheckInfo {
	info := &vendoredCheckInfo{Status: VendoredStatusOK}

	fingerprint := sha256.New()
	_, _ = io.WriteString(fingerprint, spec.FingerprintSeed)
	vendored := make(map[string][]byte, len(spec.Pairs))
	for _, pair := range spec.Pairs {
		content, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(pair.VendoredPath)))
		digest := "missing"
		if err == nil {
			digest = vendoredFileSHA256(content, pair.rules())
			vendored[pair.VendoredPath] = content
		}
		fmt.Fprintf(fingerprint, "%s\x00%s\n", pair.VendoredPath, digest)
		info.Files = append(info.Files, vendoredFileDigest{
			Path:        pair.VendoredPath,
			HarnessPath: pair.HarnessPath,
			SHA256:      digest,
		})
	}
	info.SHA256 = hex.EncodeToString(fingerprint.Sum(nil))

	resolved := strings.TrimSpace(harnessDir)
	if resolved != "" {
		resolved = absFrom(root, resolved)
		info.HarnessDir = manifestPath(root, resolved)
	}
	if resolved == "" || !isHarnessDir(resolved) {
		info.Status = VendoredStatusSkipped
		info.Reason = ptr(vendoredSkipReason(root, resolved, spec.TableTitle))
		return info
	}
	if commit, err := harnessCommit(resolved); err == nil && commit != "" {
		info.HarnessCommit = ptr(commit)
	}

	for i, pair := range spec.Pairs {
		harnessContent, err := os.ReadFile(filepath.Join(resolved, filepath.FromSlash(pair.HarnessPath)))
		if err != nil {
			info.Mismatches = append(info.Mismatches, vendoredMismatch{
				Path:        pair.VendoredPath,
				HarnessPath: pair.HarnessPath,
				Detail:      "harness 源缺少该" + spec.Noun + "：" + pair.HarnessPath + "（先更新 harness checkout）",
			})
			continue
		}
		vendoredContent, ok := vendored[pair.VendoredPath]
		if !ok {
			info.Mismatches = append(info.Mismatches, vendoredMismatch{
				Path:        pair.VendoredPath,
				HarnessPath: pair.HarnessPath,
				Detail:      "saker 缺少 vendored " + spec.Noun + "：" + pair.VendoredPath,
			})
			continue
		}
		if mismatch := compareVendoredFiles(vendoredContent, harnessContent, pair); mismatch != nil {
			info.Mismatches = append(info.Mismatches, *mismatch)
			continue
		}
		info.Files[i].Matched = true
	}
	if len(info.Mismatches) > 0 {
		info.Status = VendoredStatusMismatch
	}
	return info
}

func vendoredSkipReason(root, harnessDir, tableTitle string) string {
	where := "未指定 harness 源码目录"
	if strings.TrimSpace(harnessDir) != "" {
		where = "harness 源码缺失（" + manifestPath(root, harnessDir) + "）"
	}
	return where + "：无法逐对比较 " + tableTitle + "；可用 -harness-dir、HARNESS_DIR、.build/harness-src 或同父目录 cyber-harness 指向 harness 源"
}

func vendoredMismatchMessage(info *vendoredCheckInfo, spec vendoredCheckSpec) string {
	if info == nil {
		return spec.MismatchTitle + "与 harness 源不一致"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s与 harness 源不一致（共 %d 对文件，%d 个不同）", spec.MismatchTitle, len(spec.Pairs), len(info.Mismatches))
	if info.HarnessDir != "" {
		fmt.Fprintf(&b, "；harness 源 %s", info.HarnessDir)
		if info.HarnessCommit != nil {
			fmt.Fprintf(&b, "@%s", *info.HarnessCommit)
		}
	}
	b.WriteString("：\n")
	const maxReported = 10
	for i, mismatch := range info.Mismatches {
		if i == maxReported {
			fmt.Fprintf(&b, "  …… 另有 %d 个文件不一致\n", len(info.Mismatches)-maxReported)
			break
		}
		fmt.Fprintf(&b, "  %s ≠ %s：%s\n", mismatch.Path, mismatch.HarnessPath, mismatch.Detail)
	}
	b.WriteString(spec.FixHint)
	return b.String()
}

func vendoredSummary(info *vendoredCheckInfo, spec vendoredCheckSpec) string {
	if info == nil {
		return spec.ShortName + "：未检查"
	}
	switch info.Status {
	case VendoredStatusSkipped:
		return fmt.Sprintf("%s：跳过（%s）", spec.ShortName, dashPtr(info.Reason))
	case VendoredStatusMismatch:
		return fmt.Sprintf("%s：%d/%d 个文件与 harness 源不一致", spec.ShortName, len(info.Mismatches), len(info.Files))
	default:
		return fmt.Sprintf("%s：%d 个文件一致，fingerprint=%s%s", spec.ShortName, len(info.Files), info.SHA256, vendoredCommitSuffix(info))
	}
}

func vendoredCommitSuffix(info *vendoredCheckInfo) string {
	if info.HarnessDir == "" {
		return ""
	}
	commit := ""
	if info.HarnessCommit != nil {
		commit = "@" + *info.HarnessCommit
	}
	return "（harness " + info.HarnessDir + commit + "）"
}

type vendoredSyncFile struct {
	Path        string `json:"path"`
	HarnessPath string `json:"harness_path"`
	Written     bool   `json:"written"`
}

type AOPProtoSyncFile = vendoredSyncFile

type vendoredSyncResult struct {
	HarnessDir    string             `json:"harness_dir"`
	HarnessCommit *string            `json:"harness_commit,omitempty"`
	DryRun        bool               `json:"dry_run"`
	Files         []vendoredSyncFile `json:"files"`
}

type AOPProtoSyncResult = vendoredSyncResult

type vendoredCopyFunc func(harnessContent []byte, pair vendoredFilePair, commit string) []byte

func syncVendoredFiles(root, harnessDir string, spec vendoredCheckSpec, copyFile vendoredCopyFunc, dryRun bool) (*vendoredSyncResult, error) {
	resolved := strings.TrimSpace(harnessDir)
	if resolved == "" {
		return nil, fmt.Errorf("缺少 harness 源码目录：%s", HarnessCloneHint(root))
	}
	resolved = absFrom(root, resolved)
	if !isHarnessDir(resolved) {
		return nil, fmt.Errorf("找不到 harness 源码（%s）：%s", manifestPath(root, resolved), HarnessCloneHint(root))
	}
	result := &vendoredSyncResult{HarnessDir: manifestPath(root, resolved), DryRun: dryRun}
	commit := ""
	if checkedOut, err := harnessCommit(resolved); err == nil && checkedOut != "" {
		result.HarnessCommit = ptr(checkedOut)
		commit = checkedOut
	}
	for _, pair := range spec.Pairs {
		content, err := os.ReadFile(filepath.Join(resolved, filepath.FromSlash(pair.HarnessPath)))
		if err != nil {
			return nil, fmt.Errorf("harness 源缺少%s %s（先更新 harness checkout）：%w", spec.Noun, pair.HarnessPath, err)
		}
		vendored := copyFile(content, pair, commit)
		dst := filepath.Join(root, filepath.FromSlash(pair.VendoredPath))
		existing, readErr := os.ReadFile(dst)
		written := readErr != nil || !bytes.Equal(existing, vendored)
		if written && !dryRun {
			if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
				return nil, fmt.Errorf("创建目录 %s：%w", filepath.Dir(dst), err)
			}
			if err := os.WriteFile(dst, vendored, 0o644); err != nil {
				return nil, fmt.Errorf("写入 %s：%w", pair.VendoredPath, err)
			}
		}
		result.Files = append(result.Files, vendoredSyncFile{
			Path:        pair.VendoredPath,
			HarnessPath: pair.HarnessPath,
			Written:     written,
		})
	}
	return result, nil
}

func copyVendoredProtocolFile(harnessContent []byte, pair vendoredFilePair, _ string) []byte {
	return vendoredContent(harnessContent, pair.rules())
}
