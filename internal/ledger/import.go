package ledger

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kksty/saker/internal/evidence"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

type Imported struct {
	IntentID   string
	EvidenceID string
	Path       string
}

func AttachImport(st *store.Store, caseRoot, srcPath, sub, title, description string) (Imported, error) {
	srcPath = strings.TrimSpace(srcPath)
	if srcPath == "" {
		return Imported{}, fmt.Errorf("没有文件路径")
	}
	if !filepath.IsAbs(srcPath) {
		srcPath = filepath.Join(caseRoot, filepath.FromSlash(srcPath))
	}
	st0, err := os.Stat(srcPath)
	if err != nil {
		return Imported{}, err
	}
	if st0.IsDir() {
		return Imported{}, fmt.Errorf("%s 是目录", srcPath)
	}

	in, err := st.CreateIntent(model.Intent{
		Title:       title,
		Description: description,
		Doc:         fmt.Sprintf("来源文件：%s（%d 字节）", filepath.Base(srcPath), st0.Size()),
	})
	if err != nil {
		return Imported{}, err
	}
	if _, err := st.UpdateIntent(in.ID, func(i *model.Intent) { i.Status = model.StatusDone }); err != nil {
		return Imported{}, err
	}

	dir := filepath.Join(caseRoot, in.ID, filepath.FromSlash(sub))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Imported{}, err
	}
	dst := filepath.Join(dir, filepath.Base(srcPath))
	if err := copyFile(srcPath, dst); err != nil {
		return Imported{}, err
	}
	rel, err := filepath.Rel(caseRoot, dst)
	if err != nil {
		return Imported{}, err
	}
	preserved, err := evidence.Preserve(caseRoot, dst)
	if err != nil {
		return Imported{}, fmt.Errorf("保全导入文件失败：%w", err)
	}
	ev, err := st.AddEvidence(model.Evidence{
		IntentID:  in.ID,
		Name:      filepath.Base(dst),
		Mime:      mimeByExt(dst),
		Size:      preserved.Size,
		URI:       preserved.URI,
		Digest:    preserved.Digest,
		SourceURI: evidence.OriginPath(caseRoot, srcPath),
		CreatedAt: time.Now(),
	})
	if err != nil {
		return Imported{}, err
	}
	return Imported{IntentID: in.ID, EvidenceID: ev.ID, Path: filepath.ToSlash(rel)}, nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, in)
	return err
}
