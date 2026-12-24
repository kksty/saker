package evidence

import (
	"errors"
	"fmt"
	"mime"
	"os"
	"path/filepath"
	"strings"

	"github.com/kksty/saker/internal/model"
)

var (
	ErrOutside        = errors.New("证据路径越界")
	ErrMissing        = errors.New("证据文件已不存在")
	ErrDigestMismatch = errors.New("证据内容与登记摘要不符")
	ErrCorrupt        = errors.New("证据保全副本已损坏")
	ErrNoDigest       = errors.New("证据没有登记摘要，无法证明内容")
)

func Path(caseRoot string, row model.Evidence) (string, error) {
	rel, err := relativePath(caseRoot, row)
	if err != nil {
		return "", err
	}
	abs := filepath.Join(caseRoot, rel)
	st, err := os.Stat(abs)
	if err != nil || st.IsDir() {
		return "", ErrMissing
	}
	return abs, nil
}

func VerifyArchived(caseRoot string, row model.Evidence, digests map[string]string) error {
	rel, err := relativePath(caseRoot, row)
	if err != nil {
		return err
	}
	got, ok := digests[filepath.ToSlash(rel)]
	if !ok {
		return ErrMissing
	}
	if strings.TrimSpace(row.Digest) == "" {
		return fmt.Errorf("%w：证据 %s", ErrNoDigest, evidenceLabel(row))
	}
	return compareDigest(row, got)
}

func relativePath(caseRoot string, row model.Evidence) (string, error) {
	uri := strings.TrimSpace(row.URI)
	if uri == "" {
		return "", ErrMissing
	}
	native := filepath.FromSlash(strings.ReplaceAll(uri, "\\", "/"))
	if filepath.IsAbs(native) {
		return "", ErrOutside
	}
	abs := filepath.Join(caseRoot, native)
	rel, err := filepath.Rel(caseRoot, abs)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", ErrOutside
	}
	return rel, nil
}

func Read(caseRoot string, row model.Evidence) ([]byte, error) {
	path, err := Path(caseRoot, row)
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, ErrMissing
		}
		return nil, err
	}
	if err := checkDigest(row, b); err != nil {
		return nil, err
	}
	return b, nil
}

var documentTypes = map[string]string{
	"text/html":             "text/html",
	"application/xhtml+xml": "application/xhtml+xml",
	"image/svg+xml":         "image/svg+xml",
	"text/xml":              "text/xml",
	"application/xml":       "application/xml",
}

func DocumentType(mediaType, filename string) (string, bool) {
	if parsed, _, err := mime.ParseMediaType(strings.TrimSpace(mediaType)); err == nil {
		if ct, ok := documentTypes[strings.ToLower(parsed)]; ok {
			return ct, true
		}
	}
	switch strings.ToLower(filepath.Ext(filename)) {
	case ".html", ".htm":
		return "text/html", true
	case ".xhtml":
		return "application/xhtml+xml", true
	case ".svg":
		return "image/svg+xml", true
	case ".xml":
		return "application/xml", true
	}
	return "", false
}
