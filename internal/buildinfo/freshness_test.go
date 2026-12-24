package buildinfo

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckEmbeddedFreshness(t *testing.T) {
	dir := initRepo(t)
	writeStatic := func(name, body string) {
		t.Helper()
		path := filepath.Join(dir, filepath.FromSlash(EmbeddedDir), filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeStatic("index.html", "<html>v1</html>")
	writeStatic("assets/app.js", "app-v1\n")
	gitRun(t, dir, "add", "-A")
	gitRun(t, dir, "commit", "-q", "-m", "build static")

	artifacts, err := CheckEmbeddedFreshness(dir, func() error {
		writeStatic("index.html", "<html>v1</html>")
		writeStatic("assets/app.js", "app-v1\n")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(artifacts.Changed) != 0 {
		t.Fatalf("unchanged rebuild reported changes: %v", artifacts.Changed)
	}
	if artifacts.BeforeSHA256 != artifacts.AfterSHA256 {
		t.Fatalf("digests differ: %s vs %s", artifacts.BeforeSHA256, artifacts.AfterSHA256)
	}
	if artifacts.Dir != EmbeddedDir {
		t.Fatalf("dir = %q", artifacts.Dir)
	}

	artifacts, err = CheckEmbeddedFreshness(dir, func() error {
		writeStatic("assets/app.js", "app-v2\n")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(artifacts.Changed, ",") != "assets/app.js" {
		t.Fatalf("changed = %v", artifacts.Changed)
	}
	if artifacts.BeforeSHA256 == artifacts.AfterSHA256 {
		t.Fatal("aggregate digest did not change")
	}

	artifacts, err = CheckEmbeddedFreshness(dir, func() error {
		writeStatic("assets/app.js", "app-v2\n")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(artifacts.Changed) != 0 {
		t.Fatalf("pre-existing dirty tree reported as failure: %v", artifacts.Changed)
	}
	if len(artifacts.BeforeStatus) == 0 || len(artifacts.AfterStatus) == 0 {
		t.Fatalf("dirty tree status not recorded: %v %v", artifacts.BeforeStatus, artifacts.AfterStatus)
	}

	if _, err := CheckEmbeddedFreshness(dir, func() error { return errors.New("pnpm failed") }); err == nil || !strings.Contains(err.Error(), "pnpm failed") {
		t.Fatalf("build error = %v", err)
	}
}

func TestCheckEmbeddedFreshnessIgnoresLineEndings(t *testing.T) {
	dir := t.TempDir()
	writeText := func(body string) error {
		path := filepath.Join(dir, filepath.FromSlash(EmbeddedDir), "assets", "app.js")
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		return os.WriteFile(path, []byte(body), 0o644)
	}
	writeBin := func(body []byte) error {
		path := filepath.Join(dir, filepath.FromSlash(EmbeddedDir), "assets", "img.bin")
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		return os.WriteFile(path, body, 0o644)
	}
	if err := writeText("a\r\nb\r\nc\r\n"); err != nil {
		t.Fatal(err)
	}

	artifacts, err := CheckEmbeddedFreshness(dir, func() error { return writeText("a\nb\nc\n") })
	if err != nil {
		t.Fatal(err)
	}
	if len(artifacts.Changed) != 0 {
		t.Fatalf("CRLF checkout vs LF rebuild reported as stale: %v", artifacts.Changed)
	}
	if artifacts.BeforeSHA256 != artifacts.AfterSHA256 {
		t.Fatalf("aggregate digests differ across line endings: %s vs %s", artifacts.BeforeSHA256, artifacts.AfterSHA256)
	}

	artifacts, err = CheckEmbeddedFreshness(dir, func() error { return writeText("a\nb\nc\nd\n") })
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(artifacts.Changed, ",") != "assets/app.js" {
		t.Fatalf("real change not reported: %v", artifacts.Changed)
	}

	if err := writeBin([]byte("x\x00y\r\nz")); err != nil {
		t.Fatal(err)
	}
	artifacts, err = CheckEmbeddedFreshness(dir, func() error { return writeBin([]byte("x\x00y\nz")) })
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(artifacts.Changed, ",") != "assets/img.bin" {
		t.Fatalf("binary CRLF change not reported: %v", artifacts.Changed)
	}
}

func TestCheckEmbeddedFreshnessMissingDir(t *testing.T) {
	dir := t.TempDir()
	artifacts, err := CheckEmbeddedFreshness(dir, func() error {
		target := filepath.Join(dir, filepath.FromSlash(EmbeddedDir))
		if err := os.MkdirAll(target, 0o755); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(target, "index.html"), []byte("new"), 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(artifacts.Changed, ",") != "index.html" {
		t.Fatalf("changed = %v", artifacts.Changed)
	}
}
