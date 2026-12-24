package buildinfo

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func vendoredSourceFixtureContent() []byte {
	var b strings.Builder
	b.WriteString("// Package collaboration defines the fixture application protocol.\n")
	b.WriteString("// IOA only transports its opaque metadata.\n")
	b.WriteString("package collaboration\n\n")
	b.WriteString("import (\n\t\"fmt\"\n)\n\n")
	b.WriteString("const Version = 1\n\n")
	b.WriteString("func Validate(event string) error {\n")
	b.WriteString("\tif event == \"\" {\n\t\treturn fmt.Errorf(\"missing event\")\n\t}\n\treturn nil\n}\n")
	return []byte(b.String())
}

func writeVendoredSourceFixture(t *testing.T, root, harnessDir string) {
	t.Helper()
	writeFixtureFile(t, harnessDir, "go.mod", "module example.test/harness\n")
	harness := vendoredSourceFixtureContent()
	for _, file := range VendoredSources {
		writeFixtureFile(t, harnessDir, file.HarnessPath, string(harness))
		writeFixtureFile(t, root, file.VendoredPath, string(VendoredSourceContent(harness, file, "1836a0c1")))
	}
}

func rewriteFixtureFile(t *testing.T, root, rel, content string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCheckVendoredSourcesConsistentAndDrift(t *testing.T) {
	root, harnessDir := t.TempDir(), t.TempDir()
	writeVendoredSourceFixture(t, root, harnessDir)

	info := CheckVendoredSources(root, harnessDir)
	if info.Status != VendoredStatusOK {
		t.Fatalf("status = %q, mismatches = %+v", info.Status, info.Mismatches)
	}
	if len(info.Files) != len(VendoredSources) {
		t.Fatalf("files = %d, want %d", len(info.Files), len(VendoredSources))
	}
	for _, file := range info.Files {
		if file.SHA256 == "" || file.SHA256 == "missing" || !file.Matched {
			t.Fatalf("file not fingerprinted/matched: %+v", file)
		}
		if file.Path != "internal/ioa/protocol/message.go" || file.HarnessPath != "core/collaboration/message.go" {
			t.Fatalf("file pair = %+v", file)
		}
	}
	before := info.SHA256
	if again := CheckVendoredSources(root, harnessDir); again.SHA256 != before {
		t.Fatal("fingerprint is not deterministic for an unchanged tree")
	}
	if summary := VendoredSourceSummary(info); !strings.Contains(summary, "一致") || !strings.Contains(summary, before) {
		t.Fatalf("summary = %q", summary)
	}

	for _, file := range VendoredSources {
		content := readFixtureFile(t, root, file.VendoredPath)
		noise := "// A different local header written by a later sync.\n\n" + content
		noise = strings.ReplaceAll(noise, "\n", "\r\n")
		rewriteFixtureFile(t, root, file.VendoredPath, noise)
	}
	if info := CheckVendoredSources(root, harnessDir); info.Status != VendoredStatusOK {
		t.Fatalf("vendoring noise reported as drift: %+v", info.Mismatches)
	}

	for _, file := range VendoredSources {
		drift := strings.Replace(readFixtureFile(t, root, file.VendoredPath),
			`return fmt.Errorf("missing event")`, `return fmt.Errorf("drifted event")`, 1)
		if !strings.Contains(drift, "drifted") {
			t.Fatalf("fixture replacement did not apply for %s", file.VendoredPath)
		}
		rewriteFixtureFile(t, root, file.VendoredPath, drift)
	}
	info = CheckVendoredSources(root, harnessDir)
	if info.Status != VendoredStatusMismatch || len(info.Mismatches) != 1 {
		t.Fatalf("status = %q, mismatches = %+v", info.Status, info.Mismatches)
	}
	mismatch := info.Mismatches[0]
	if mismatch.Path != "internal/ioa/protocol/message.go" || mismatch.HarnessPath != "core/collaboration/message.go" {
		t.Fatalf("mismatch names = %+v", mismatch)
	}
	if mismatch.SakerLine == 0 || mismatch.HarnessLine == 0 || !strings.Contains(mismatch.Detail, "missing event") {
		t.Fatalf("mismatch detail = %+v", mismatch)
	}
	if info.SHA256 == before {
		t.Fatal("drift did not change the vendored fingerprint")
	}
	message := VendoredSourceMismatchMessage(info)
	for _, want := range []string{"不一致", "internal/ioa/protocol/message.go", "core/collaboration/message.go", "-sync-vendored-sources"} {
		if !strings.Contains(message, want) {
			t.Fatalf("message missing %q:\n%s", want, message)
		}
	}
}

func TestCheckVendoredSourcesSkipsWithoutHarness(t *testing.T) {
	root := t.TempDir()
	for _, file := range VendoredSources {
		writeFixtureFile(t, root, file.VendoredPath, string(VendoredSourceContent(vendoredSourceFixtureContent(), file, "1836a0c1")))
	}
	info := CheckVendoredSources(root, "")
	if info.Status != VendoredStatusSkipped {
		t.Fatalf("status = %q", info.Status)
	}
	if info.Reason == nil || !strings.Contains(*info.Reason, "harness 源码") || !strings.Contains(*info.Reason, "vendored Go 源文件") {
		t.Fatalf("reason = %v", info.Reason)
	}
	if info.SHA256 == "" || len(info.Mismatches) != 0 {
		t.Fatalf("skip lost the fingerprint or reported mismatches: %+v", info)
	}
	missing := filepath.Join(root, ".build", "harness-src")
	info = CheckVendoredSources(root, missing)
	if info.Status != VendoredStatusSkipped || info.Reason == nil || !strings.Contains(*info.Reason, "harness 源码缺失") {
		t.Fatalf("missing dir = %+v reason = %v", info.Status, info.Reason)
	}
}

func TestSyncVendoredSourcesCopiesAndChecks(t *testing.T) {
	root, harnessDir := t.TempDir(), t.TempDir()
	writeFixtureFile(t, harnessDir, "go.mod", "module example.test/harness\n")
	harness := vendoredSourceFixtureContent()
	for _, file := range VendoredSources {
		writeFixtureFile(t, harnessDir, file.HarnessPath, string(harness))
	}

	dry, err := SyncVendoredSources(root, harnessDir, true)
	if err != nil {
		t.Fatal(err)
	}
	if !dry.DryRun || len(dry.Files) != len(VendoredSources) || !dry.Files[0].Written {
		t.Fatalf("dry run = %+v", dry)
	}
	if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(VendoredSources[0].VendoredPath))); err == nil {
		t.Fatal("dry run wrote files")
	}

	result, err := SyncVendoredSources(root, harnessDir, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Files) != len(VendoredSources) || !result.Files[0].Written {
		t.Fatalf("sync files = %+v", result.Files)
	}
	copied := readFixtureFile(t, root, VendoredSources[0].VendoredPath)
	if !strings.Contains(copied, "// Vendored from cyber-harness") ||
		!strings.Contains(copied, "Source: core/collaboration/message.go") ||
		!strings.Contains(copied, "package protocol\n") {
		t.Fatalf("vendored copy lost its header/package rename:\n%s", copied)
	}
	if !strings.Contains(copied, "@ unknown") {
		t.Fatalf("non-git fixture header did not record unknown commit:\n%s", copied)
	}
	if info := CheckVendoredSources(root, harnessDir); info.Status != VendoredStatusOK {
		t.Fatalf("synced tree not consistent: %+v", info.Mismatches)
	}

	again, err := SyncVendoredSources(root, harnessDir, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range again.Files {
		if file.Written {
			t.Fatalf("second sync rewrote %s", file.Path)
		}
	}
}

func TestSyncVendoredSourcesWithoutHarnessIsAnError(t *testing.T) {
	if _, err := SyncVendoredSources(t.TempDir(), "", false); err == nil || !strings.Contains(err.Error(), "harness") {
		t.Fatalf("err = %v", err)
	}
	if _, err := SyncVendoredSources(t.TempDir(), filepath.Join(t.TempDir(), "absent"), false); err == nil {
		t.Fatal("sync with a missing harness dir succeeded")
	}
}
