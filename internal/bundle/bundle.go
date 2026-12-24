package bundle

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/kksty/saker/internal/evidence"
	"github.com/kksty/saker/internal/model"
)

const Version = 1

const ManifestFile = "manifest.json"

type File struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

type Counts struct {
	Facts    int `json:"facts"`
	Evidence int `json:"evidence"`
	Reports  int `json:"reports"`
}

type Manifest struct {
	Version    int       `json:"version"`
	ExportedAt time.Time `json:"exported_at"`
	Source     string    `json:"source"`
	Counts     Counts    `json:"counts"`
	Files      []File    `json:"files"`
	Missing    []string  `json:"missing,omitempty"`
}

var skipDirs = map[string]bool{".saker": true, ".verify": true, ".cyber": true, ".access": true, ".native": true}

type ledgerFacts struct {
	Facts    []json.RawMessage `json:"facts"`
	Evidence []struct {
		ID     string `json:"id"`
		URI    string `json:"uri"`
		Digest string `json:"digest"`
	} `json:"evidence"`
}

func Export(caseRoot, ledgerPath, out string) (Manifest, error) {
	m := Manifest{Version: Version, ExportedAt: time.Now(), Source: filepath.Base(caseRoot)}

	var entries []struct{ name, abs string }
	if ledgerPath != "" {
		b, err := os.ReadFile(ledgerPath)
		if err != nil {
			return m, fmt.Errorf("读取导出账本：%w", err)
		}
		var lf *ledgerFacts
		if err := json.Unmarshal(b, &lf); err != nil {
			return m, fmt.Errorf("解析导出账本：%w", err)
		}
		if lf == nil {
			return m, errors.New("导出账本必须是 JSON 对象")
		}
		entries = append(entries, struct{ name, abs string }{"ledger.json", ledgerPath})
		m.Counts.Facts = len(lf.Facts)
		m.Counts.Evidence = len(lf.Evidence)
		for _, e := range lf.Evidence {
			err := evidence.Verify(caseRoot, model.Evidence{ID: e.ID, URI: e.URI, Digest: e.Digest})
			switch {
			case err == nil:
			case errors.Is(err, evidence.ErrDigestMismatch):
				return m, fmt.Errorf("%w：证据 %s（%s）的字节与登记摘要不符，bundle 不能导出", evidence.ErrDigestMismatch, e.ID, e.URI)
			case errors.Is(err, evidence.ErrMissing), errors.Is(err, evidence.ErrOutside):
				m.Missing = append(m.Missing, e.URI)
			default:
				return m, err
			}
		}
	}

	walkErr := filepath.WalkDir(caseRoot, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, rerr := filepath.Rel(caseRoot, p)
		if rerr != nil || rel == "." {
			return nil
		}
		if d.IsDir() {
			if skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		name := filepath.ToSlash(filepath.Join(caseDirName, rel))
		entries = append(entries, struct{ name, abs string }{name, p})
		if strings.HasSuffix(rel, "report.json") && strings.Contains(rel, "reports") {
			m.Counts.Reports++
		}
		return nil
	})
	if walkErr != nil {
		return m, walkErr
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].name < entries[j].name })

	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return m, err
	}
	f, err := os.CreateTemp(filepath.Dir(out), ".case-export-*")
	if err != nil {
		return m, err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	zw := zip.NewWriter(f)

	for _, e := range entries {
		rec, err := addFile(zw, e.name, e.abs)
		if err != nil {
			return m, err
		}
		m.Files = append(m.Files, rec)
	}
	mb, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return m, err
	}
	w, err := zw.Create(ManifestFile)
	if err != nil {
		return m, err
	}
	if _, err := w.Write(mb); err != nil {
		return m, err
	}
	if err := zw.Close(); err != nil {
		return m, err
	}
	if err := f.Close(); err != nil {
		return m, err
	}
	if err := os.Rename(f.Name(), out); err != nil {
		return m, err
	}
	return m, nil
}

func addFile(zw *zip.Writer, name, abs string) (File, error) {
	src, err := os.Open(abs)
	if err != nil {
		return File{}, err
	}
	defer src.Close()
	info, err := src.Stat()
	if err != nil {
		return File{}, err
	}
	hdr := &zip.FileHeader{Name: name, Method: zip.Deflate}
	hdr.SetMode(info.Mode().Perm())
	w, err := zw.CreateHeader(hdr)
	if err != nil {
		return File{}, err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(w, h), src)
	if err != nil {
		return File{}, err
	}
	return File{Path: name, Size: n, SHA256: hex.EncodeToString(h.Sum(nil))}, nil
}

func Import(zipPath, destDir string) (Manifest, error) {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return Manifest{}, fmt.Errorf("打开 bundle 失败：%w", err)
	}
	defer zr.Close()

	m, err := readManifest(zr)
	if err != nil {
		return Manifest{}, err
	}
	if m.Version != Version {
		return Manifest{}, fmt.Errorf("bundle 版本 %d 不受支持（当前 %d）", m.Version, Version)
	}

	want := make(map[string]File, len(m.Files))
	for _, f := range m.Files {
		want[f.Path] = f
	}

	seen := make(map[string]bool, len(m.Files))
	for _, zf := range zr.File {
		if zf.Name == ManifestFile {
			continue
		}
		if _, err := safeName(zf.Name); err != nil {
			return Manifest{}, err
		}
		w, ok := want[zf.Name]
		if !ok {
			return Manifest{}, fmt.Errorf("bundle 里有清单外的条目：%s", zf.Name)
		}
		if err := verifyEntry(zf, w); err != nil {
			return Manifest{}, err
		}
		seen[zf.Name] = true
	}
	for name := range want {
		if !seen[name] {
			return Manifest{}, fmt.Errorf("清单里的文件不在包里：%s", name)
		}
	}

	if _, err := os.Lstat(destDir); err == nil {
		return Manifest{}, fmt.Errorf("导入目录已存在：%w", os.ErrExist)
	} else if !os.IsNotExist(err) {
		return Manifest{}, err
	}
	parent := filepath.Dir(destDir)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return Manifest{}, err
	}
	tmp, err := os.MkdirTemp(parent, ".case-import-*")
	if err != nil {
		return Manifest{}, err
	}
	defer os.RemoveAll(tmp)
	for _, zf := range zr.File {
		if zf.Name == ManifestFile {
			continue
		}
		rel, err := safeName(zf.Name)
		if err != nil {
			return Manifest{}, err
		}
		dst := filepath.Join(tmp, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return Manifest{}, err
		}
		if err := extractEntry(zf, dst); err != nil {
			return Manifest{}, err
		}
	}
	if err := verifyImportedEvidence(tmp); err != nil {
		return Manifest{}, err
	}
	if err := os.Rename(tmp, destDir); err != nil {
		return Manifest{}, err
	}
	return m, nil
}

const caseDirName = "case"

func verifyImportedEvidence(tmp string) error {
	b, err := os.ReadFile(filepath.Join(tmp, "ledger.json"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var lf ledgerFacts
	if err := json.Unmarshal(b, &lf); err != nil {
		return fmt.Errorf("ledger.json 不是合法 JSON")
	}
	caseRoot := filepath.Join(tmp, caseDirName)
	for _, e := range lf.Evidence {
		err := evidence.Verify(caseRoot, model.Evidence{ID: e.ID, URI: e.URI, Digest: e.Digest})
		switch {
		case err == nil:
		case errors.Is(err, evidence.ErrMissing), errors.Is(err, evidence.ErrOutside):
		case errors.Is(err, evidence.ErrDigestMismatch):
			return fmt.Errorf("%w：bundle 里证据 %s（%s）的字节与登记摘要不符，拒绝导入", evidence.ErrDigestMismatch, e.ID, e.URI)
		default:
			return err
		}
	}
	return nil
}

func readManifest(zr *zip.ReadCloser) (Manifest, error) {
	for _, zf := range zr.File {
		if zf.Name != ManifestFile {
			continue
		}
		rc, err := zf.Open()
		if err != nil {
			return Manifest{}, err
		}
		defer rc.Close()
		var m Manifest
		if err := json.NewDecoder(rc).Decode(&m); err != nil {
			return Manifest{}, fmt.Errorf("%s 不是合法 JSON", ManifestFile)
		}
		return m, nil
	}
	return Manifest{}, fmt.Errorf("bundle 里没有 %s", ManifestFile)
}

func verifyEntry(zf *zip.File, want File) error {
	rc, err := zf.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	h := sha256.New()
	n, err := io.Copy(h, rc)
	if err != nil {
		return err
	}
	if n != want.Size {
		return fmt.Errorf("%s 大小不符：清单 %d，实际 %d", zf.Name, want.Size, n)
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != want.SHA256 {
		return fmt.Errorf("%s 校验和不符：清单 %s，实际 %s", zf.Name, want.SHA256, got)
	}
	return nil
}

func extractEntry(zf *zip.File, dst string) error {
	rc, err := zf.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	perm := os.FileMode(0o600)
	if zf.Mode().Perm()&0o111 != 0 {
		perm = 0o700
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, rc)
	return err
}

func safeName(name string) (string, error) {
	trimmed := strings.TrimSpace(name)
	if trimmed != name {
		return "", fmt.Errorf("bundle 条目路径带首尾空白：%q", name)
	}
	n := filepath.ToSlash(trimmed)
	if n == "" || strings.HasPrefix(n, "/") || strings.Contains(n, "..") ||
		filepath.IsAbs(filepath.FromSlash(n)) || strings.Contains(n, ":") {
		return "", fmt.Errorf("bundle 条目路径不合法：%q", name)
	}
	for _, part := range strings.Split(n, "/") {
		if part == "" {
			return "", fmt.Errorf("bundle 条目路径不合法：%q", name)
		}
		if strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") || reservedWindowsName(part) {
			return "", fmt.Errorf("bundle 条目路径在目标系统不可用：%q", name)
		}
	}
	return n, nil
}

func reservedWindowsName(segment string) bool {
	base := strings.TrimSpace(segment)
	if i := strings.IndexByte(base, '.'); i >= 0 {
		base = base[:i]
	}
	base = strings.ToUpper(base)
	switch base {
	case "CON", "PRN", "AUX", "NUL":
		return true
	}
	if len(base) == 4 {
		prefix := base[:3]
		if (prefix == "COM" || prefix == "LPT") && base[3] >= '1' && base[3] <= '9' {
			return true
		}
	}
	return false
}
