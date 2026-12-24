package evidence

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/kksty/saker/internal/model"
)

const objectDir = ".evidence/objects"

type Preserved struct {
	URI    string
	Digest string
	Size   int64
}

func Preserve(caseRoot, src string) (Preserved, error) {
	if strings.TrimSpace(caseRoot) == "" {
		return Preserved{}, fmt.Errorf("证据保全需要 case 根目录")
	}
	st, err := os.Stat(src)
	if err != nil {
		return Preserved{}, fmt.Errorf("读取证据原件失败：%w", err)
	}
	if st.IsDir() {
		return Preserved{}, fmt.Errorf("证据原件是目录：%s", src)
	}

	dir := filepath.Join(caseRoot, filepath.FromSlash(objectDir))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Preserved{}, err
	}
	in, err := os.Open(src)
	if err != nil {
		return Preserved{}, fmt.Errorf("读取证据原件失败：%w", err)
	}
	defer in.Close()

	tmp, err := os.CreateTemp(dir, ".incoming-")
	if err != nil {
		return Preserved{}, err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}

	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(tmp, h), in)
	if err != nil {
		cleanup()
		return Preserved{}, fmt.Errorf("保全证据原件失败：%w", err)
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return Preserved{}, err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return Preserved{}, err
	}

	digest := hex.EncodeToString(h.Sum(nil))
	p := Preserved{URI: objectDir + "/" + digest, Digest: digest, Size: n}
	target := filepath.Join(dir, digest)

	if _, err := os.Stat(target); err == nil {
		_ = os.Remove(tmpName)
		if err := verifyFileDigest(target, digest); err != nil {
			return Preserved{}, err
		}
		return p, nil
	} else if !os.IsNotExist(err) {
		_ = os.Remove(tmpName)
		return Preserved{}, err
	}

	if err := os.Rename(tmpName, target); err != nil {
		if _, statErr := os.Stat(target); statErr == nil {
			_ = os.Remove(tmpName)
			if verifyErr := verifyFileDigest(target, digest); verifyErr != nil {
				return Preserved{}, verifyErr
			}
			return p, nil
		}
		_ = os.Remove(tmpName)
		return Preserved{}, err
	}
	return p, nil
}

func ObjectDigest(uri string) (string, bool) {
	u := strings.TrimSpace(strings.ReplaceAll(uri, "\\", "/"))
	prefix := objectDir + "/"
	if !strings.HasPrefix(u, prefix) {
		return "", false
	}
	name := strings.TrimPrefix(u, prefix)
	if len(name) != 64 || strings.Contains(name, "/") {
		return "", false
	}
	if _, err := hex.DecodeString(name); err != nil {
		return "", false
	}
	return strings.ToLower(name), true
}

func OriginPath(caseRoot, src string) string {
	src = strings.TrimSpace(src)
	if src == "" {
		return ""
	}
	if caseRoot != "" {
		if rel, err := filepath.Rel(caseRoot, src); err == nil &&
			rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel) {
			return filepath.ToSlash(rel)
		}
	}
	return filepath.ToSlash(src)
}

func Verify(caseRoot string, row model.Evidence) error {
	path, err := Path(caseRoot, row)
	if err != nil {
		return err
	}
	if strings.TrimSpace(row.Digest) == "" {
		return fmt.Errorf("%w：证据 %s", ErrNoDigest, evidenceLabel(row))
	}
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return ErrMissing
		}
		return err
	}
	defer f.Close()
	got, err := hashReader(f)
	if err != nil {
		return err
	}
	return compareDigest(row, got)
}

func CopyTo(caseRoot string, row model.Evidence, dst string) error {
	path, err := Path(caseRoot, row)
	if err != nil {
		return err
	}
	if strings.TrimSpace(row.Digest) == "" {
		return fmt.Errorf("%w：证据 %s", ErrNoDigest, evidenceLabel(row))
	}
	in, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return ErrMissing
		}
		return err
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	h := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(out, h), in)
	if copyErr == nil {
		copyErr = out.Sync()
	}
	if closeErr := out.Close(); copyErr == nil {
		copyErr = closeErr
	}
	if copyErr != nil {
		_ = os.Remove(dst)
		return copyErr
	}
	if n != st.Size() {
		_ = os.Remove(dst)
		return fmt.Errorf("证据复制不完整：%s 应为 %d 字节，实际 %d", filepath.Base(path), st.Size(), n)
	}
	if strings.TrimSpace(row.Digest) != "" {
		if err := compareDigest(row, hex.EncodeToString(h.Sum(nil))); err != nil {
			_ = os.Remove(dst)
			return err
		}
	}
	return nil
}

func checkDigest(row model.Evidence, b []byte) error {
	if strings.TrimSpace(row.Digest) == "" {
		return fmt.Errorf("%w：证据 %s", ErrNoDigest, evidenceLabel(row))
	}
	sum := sha256.Sum256(b)
	return compareDigest(row, hex.EncodeToString(sum[:]))
}

func compareDigest(row model.Evidence, got string) error {
	want := strings.ToLower(strings.TrimSpace(row.Digest))
	if strings.EqualFold(got, want) {
		return nil
	}
	return fmt.Errorf("%w：证据 %s 登记 %s，实际 %s", ErrDigestMismatch, evidenceLabel(row), want, got)
}

func verifyFileDigest(path, digest string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	got, err := hashReader(f)
	if err != nil {
		return err
	}
	if !strings.EqualFold(got, digest) {
		return fmt.Errorf("%w：保全副本 %s 实际摘要 %s，路径名登记 %s", ErrCorrupt, filepath.Base(path), got, digest)
	}
	return nil
}

func hashReader(r io.Reader) (string, error) {
	h := sha256.New()
	if _, err := io.Copy(h, r); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func evidenceLabel(row model.Evidence) string {
	switch {
	case row.ID != "" && row.URI != "":
		return row.ID + "（" + row.URI + "）"
	case row.ID != "":
		return row.ID
	case row.URI != "":
		return row.URI
	default:
		return "（无 id/uri）"
	}
}
