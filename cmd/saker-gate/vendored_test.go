package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/buildinfo"
)

func writeGateVendoredSourceFixture(t *testing.T, root, harnessDir string) {
	t.Helper()
	write := func(base, rel string, data []byte) {
		t.Helper()
		path := filepath.Join(base, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(harnessDir, "go.mod", []byte("module example.test/harness\n"))
	harness := []byte("// Package collaboration defines the fixture protocol.\npackage collaboration\n\nconst Version = 1\n")
	for _, file := range buildinfo.VendoredSources {
		write(harnessDir, file.HarnessPath, harness)
		write(root, file.VendoredPath, buildinfo.VendoredSourceContent(harness, file, "1836a0c1"))
	}
}

func TestRunVendoredSourceCheckOK(t *testing.T) {
	root, harnessDir := t.TempDir(), t.TempDir()
	writeGateVendoredSourceFixture(t, root, harnessDir)

	info, err := runVendoredSourceCheck(root, buildinfo.HarnessSource{Dir: harnessDir, Found: true, Origin: "test"})
	if err != nil {
		t.Fatalf("consistent tree failed: %v", err)
	}
	if info.Status != buildinfo.VendoredStatusOK {
		t.Fatalf("status = %q", info.Status)
	}
	if info.SHA256 == "" {
		t.Fatal("empty fingerprint")
	}
}

func TestRunVendoredSourceCheckMismatchFailsWithFixHint(t *testing.T) {
	root, harnessDir := t.TempDir(), t.TempDir()
	writeGateVendoredSourceFixture(t, root, harnessDir)

	target := filepath.Join(root, filepath.FromSlash("internal/ioa/protocol/message.go"))
	data, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, append(data, []byte("var Drift = true\n")...), 0o644); err != nil {
		t.Fatal(err)
	}

	info, err := runVendoredSourceCheck(root, buildinfo.HarnessSource{Dir: harnessDir, Found: true})
	if err == nil {
		t.Fatal("drift did not fail the step")
	}
	if info.Status != buildinfo.VendoredStatusMismatch {
		t.Fatalf("status = %q", info.Status)
	}
	for _, want := range []string{"不一致", "internal/ioa/protocol/message.go", "core/collaboration/message.go", "-sync-vendored-sources"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error missing %q:\n%v", want, err)
		}
	}
}

func TestRunVendoredSourceCheckMissingHarnessSkips(t *testing.T) {
	root := t.TempDir()
	harnessDir := filepath.Join(root, ".build", "harness-src")

	info, err := runVendoredSourceCheck(root, buildinfo.HarnessSource{Dir: harnessDir, Origin: "test"})
	if info == nil || info.Status != buildinfo.VendoredStatusSkipped {
		t.Fatalf("info = %+v", info)
	}
	var skip skipStep
	if !errors.As(err, &skip) {
		t.Fatalf("missing harness returned %T %v, want skipStep", err, err)
	}
	if !strings.Contains(skip.reason, "harness 源码缺失") {
		t.Fatalf("skip reason = %q", skip.reason)
	}
}
