package bundle

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/kksty/saker/internal/access"
	"github.com/kksty/saker/internal/evidence"
	"github.com/kksty/saker/internal/project"
	"github.com/kksty/saker/internal/store"
)

const ProjectFormat = "saker-project"

const ProjectVersion = 1

const (
	maxProjectArchiveFiles  = 1_000_000
	maxProjectArchiveBytes  = 64 << 30
	maxProjectManifestBytes = 32 << 20
	projectTransferDir      = ".transfer"
)

type ProjectRef struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	Created       time.Time `json:"created"`
	SchemaVersion int       `json:"schema_version"`
}

type ProjectCounts struct {
	Intents  int   `json:"intents"`
	Facts    int   `json:"facts"`
	Evidence int   `json:"evidence"`
	Runs     int   `json:"runs"`
	Files    int   `json:"files"`
	Bytes    int64 `json:"bytes"`
}

type ProjectManifest struct {
	Format        string        `json:"format"`
	Version       int           `json:"version"`
	ExportedAt    time.Time     `json:"exported_at"`
	SourceVersion string        `json:"source_version,omitempty"`
	Project       ProjectRef    `json:"project"`
	Counts        ProjectCounts `json:"counts"`
	Files         []File        `json:"files"`
	Missing       []string      `json:"missing,omitempty"`
}

func ExportProject(projectDir string, st *store.Store, out, sourceVersion string) (ProjectManifest, error) {
	if st == nil {
		return ProjectManifest{}, errors.New("项目账本未打开")
	}
	rawProject, err := os.ReadFile(filepath.Join(projectDir, "project.json"))
	if err != nil {
		return ProjectManifest{}, fmt.Errorf("读项目清单失败：%w", err)
	}
	doc, err := project.ParseManifest(rawProject)
	if err != nil {
		return ProjectManifest{}, fmt.Errorf("%s：%w", project.ManifestFile, err)
	}
	id := filepath.Base(filepath.Clean(projectDir))
	if err := safeProjectID(id); err != nil {
		return ProjectManifest{}, err
	}
	tmpDir, err := os.MkdirTemp("", "saker-project-ledger-")
	if err != nil {
		return ProjectManifest{}, err
	}
	defer os.RemoveAll(tmpDir)
	ledgerCopy := filepath.Join(tmpDir, "ledger.sqlite")
	if err := st.BackupTo(ledgerCopy); err != nil {
		return ProjectManifest{}, fmt.Errorf("导出项目账本：%w", err)
	}

	snap, err := store.ReadSnapshot(ledgerCopy)
	if err != nil {
		return ProjectManifest{}, fmt.Errorf("复核导出账本：%w", err)
	}
	m := ProjectManifest{
		Format:        ProjectFormat,
		Version:       ProjectVersion,
		ExportedAt:    time.Now(),
		SourceVersion: sourceVersion,
		Project: ProjectRef{
			ID:            id,
			Name:          strings.TrimSpace(doc.Name),
			Created:       doc.Created,
			SchemaVersion: snap.Version,
		},
		Counts: ProjectCounts{
			Intents:  len(snap.Intents),
			Facts:    len(snap.Facts),
			Evidence: len(snap.Evidence),
			Runs:     len(snap.Runs),
		},
	}
	if m.Project.Name == "" {
		m.Project.Name = id
	}

	caseRoot := filepath.Join(projectDir, "cases")
	projectCopy := filepath.Join(tmpDir, "project.json")
	if err := os.WriteFile(projectCopy, rawProject, 0o600); err != nil {
		return m, err
	}
	entries := []struct{ name, abs string }{
		{"project.json", projectCopy},
		{"ledger.sqlite", ledgerCopy},
	}
	for _, name := range []string{"state.md", "decisions.jsonl", "operator-actions.jsonl"} {
		p := filepath.Join(projectDir, name)
		info, err := os.Lstat(p)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return m, err
		}
		if !info.Mode().IsRegular() {
			return m, fmt.Errorf("项目文件 %s 不是普通文件", name)
		}
		entries = append(entries, struct{ name, abs string }{name, p})
	}

	if err := walkProjectEntries(filepath.Join(projectDir, "runs"), "runs", func(string) bool { return true }, &entries); err != nil {
		return m, err
	}
	hiddenAccess, err := hiddenHeaderAccessIDs(caseRoot)
	if err != nil {
		return m, err
	}
	if err := walkProjectEntries(caseRoot, "cases", func(rel string) bool {
		if parts := strings.Split(filepath.ToSlash(rel), "/"); len(parts) >= 2 && parts[0] == ".access" && hiddenAccess[parts[1]] {
			return false
		}
		return projectCaseFileWanted(rel)
	}, &entries); err != nil {
		return m, err
	}

	sort.Slice(entries, func(i, j int) bool { return entries[i].name < entries[j].name })
	if len(entries)+1 > maxProjectArchiveFiles {
		return m, fmt.Errorf("项目包条目过多：%d", len(entries)+1)
	}

	if err := os.MkdirAll(filepath.Dir(out), 0o700); err != nil {
		return m, err
	}
	partial := out + ".partial"
	_ = os.Remove(partial)
	f, err := os.OpenFile(partial, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return m, err
	}
	ok := false
	defer func() {
		if !ok {
			_ = os.Remove(partial)
		}
	}()
	zw := zip.NewWriter(f)
	for _, e := range entries {
		rec, addErr := addFile(zw, e.name, e.abs)
		if addErr != nil {
			_ = zw.Close()
			_ = f.Close()
			return m, addErr
		}
		m.Files = append(m.Files, rec)
		m.Counts.Files++
		m.Counts.Bytes += rec.Size
	}
	m.Missing, err = projectEvidenceGaps(caseRoot, snap, m.Files)
	if err != nil {
		_ = zw.Close()
		_ = f.Close()
		return m, err
	}
	mb, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		_ = zw.Close()
		_ = f.Close()
		return m, err
	}
	if len(mb) > maxProjectManifestBytes || len(rawProject) > maxProjectManifestBytes || m.Counts.Bytes > maxProjectArchiveBytes {
		_ = zw.Close()
		_ = f.Close()
		return m, errors.New("项目包或元数据超过导入大小限制")
	}
	w, err := zw.Create(ProjectManifestFile)
	if err != nil {
		_ = zw.Close()
		_ = f.Close()
		return m, err
	}
	if _, err := w.Write(mb); err != nil {
		_ = zw.Close()
		_ = f.Close()
		return m, err
	}
	if err := zw.Close(); err != nil {
		_ = f.Close()
		return m, err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return m, err
	}
	if err := f.Close(); err != nil {
		return m, err
	}
	if err := os.Rename(partial, out); err != nil {
		return m, err
	}
	ok = true
	return m, nil
}

const ProjectManifestFile = ManifestFile

func CreateProjectUpload(dataDir string) (*os.File, error) {
	root := filepath.Join(dataDir, projectTransferDir)
	if err := os.MkdirAll(root, 0o700); err != nil {
		return nil, err
	}
	return os.CreateTemp(root, "upload-*.sakerproj")
}

func CleanTransferRoot(dataDir string) error {
	root := filepath.Join(dataDir, projectTransferDir)
	entries, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		path := filepath.Join(root, name)
		switch {
		case entry.IsDir() && strings.HasPrefix(name, "project-"):
			if err := os.RemoveAll(path); err != nil {
				return err
			}
		case entry.Type().IsRegular() && strings.HasPrefix(name, "upload-") && (strings.HasSuffix(name, ".sakerproj")):
			if err := os.Remove(path); err != nil {
				return err
			}
		}
	}
	return nil
}

func ImportProject(zipPath, dataDir string) (ProjectManifest, error) {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return ProjectManifest{}, fmt.Errorf("打开项目包失败：%w", err)
	}
	defer zr.Close()
	if len(zr.File) > maxProjectArchiveFiles {
		return ProjectManifest{}, fmt.Errorf("项目包条目过多：%d", len(zr.File))
	}

	m, rawProject, err := readProjectManifest(zr)
	if err != nil {
		return ProjectManifest{}, err
	}
	id := strings.TrimSpace(m.Project.ID)
	if err := safeProjectID(id); err != nil {
		return ProjectManifest{}, err
	}

	if len(zr.File) == 0 || zr.File[len(zr.File)-1].Name != ProjectManifestFile {
		return ProjectManifest{}, errors.New("项目包的 manifest.json 不是最后一个条目")
	}

	if len(m.Files) > maxProjectArchiveFiles {
		return ProjectManifest{}, fmt.Errorf("项目包条目过多：%d", len(m.Files))
	}
	want := make(map[string]File, len(m.Files))
	for _, f := range m.Files {
		if f.Size < 0 {
			return ProjectManifest{}, fmt.Errorf("项目包条目大小不合法：%s", f.Path)
		}
		if _, err := safeName(f.Path); err != nil {
			return ProjectManifest{}, err
		}
		if _, dup := want[f.Path]; dup {
			return ProjectManifest{}, fmt.Errorf("项目包清单重复条目：%s", f.Path)
		}
		want[f.Path] = f
	}
	if _, ok := want["project.json"]; !ok {
		return ProjectManifest{}, errors.New("项目包缺少 project.json")
	}
	if _, ok := want["ledger.sqlite"]; !ok {
		return ProjectManifest{}, errors.New("项目包缺少 ledger.sqlite")
	}

	seen := make(map[string]bool, len(m.Files))
	var total uint64
	for _, zf := range zr.File {
		if zf.Name == ProjectManifestFile {
			continue
		}
		if zf.UncompressedSize64 > maxProjectArchiveBytes || total > maxProjectArchiveBytes-zf.UncompressedSize64 {
			return ProjectManifest{}, fmt.Errorf("项目包解压后过大：超过 %d 字节", int64(maxProjectArchiveBytes))
		}
		total += zf.UncompressedSize64
		if zf.FileInfo().IsDir() {
			return ProjectManifest{}, fmt.Errorf("项目包不支持目录条目：%s", zf.Name)
		}
		if zf.Mode()&os.ModeSymlink != 0 {
			return ProjectManifest{}, fmt.Errorf("项目包不支持符号链接：%s", zf.Name)
		}
		if _, err := safeName(zf.Name); err != nil {
			return ProjectManifest{}, err
		}
		if seen[zf.Name] {
			return ProjectManifest{}, fmt.Errorf("项目包重复条目：%s", zf.Name)
		}
		w, ok := want[zf.Name]
		if !ok {
			return ProjectManifest{}, fmt.Errorf("项目包里有清单外的条目：%s", zf.Name)
		}
		if err := verifyEntry(zf, w); err != nil {
			return ProjectManifest{}, err
		}
		seen[zf.Name] = true
	}
	for name := range want {
		if !seen[name] {
			return ProjectManifest{}, fmt.Errorf("项目清单里的文件不在包里：%s", name)
		}
	}

	doc, err := project.ParseManifest(rawProject)
	if err != nil {
		return ProjectManifest{}, fmt.Errorf("%s：%w", project.ManifestFile, err)
	}
	transferRoot := filepath.Join(dataDir, projectTransferDir)
	if err := os.MkdirAll(transferRoot, 0o700); err != nil {
		return ProjectManifest{}, err
	}
	staging, err := os.MkdirTemp(transferRoot, "project-*")
	if err != nil {
		return ProjectManifest{}, err
	}
	published := false
	defer func() {
		if !published {
			_ = os.RemoveAll(staging)
		}
	}()

	for _, zf := range zr.File {
		if zf.Name == ProjectManifestFile {
			continue
		}
		rel, err := safeName(zf.Name)
		if err != nil {
			return ProjectManifest{}, err
		}
		dst := filepath.Join(staging, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			return ProjectManifest{}, err
		}
		if err := extractEntry(zf, dst); err != nil {
			return ProjectManifest{}, err
		}
	}
	if err := resetImportedHeaderSharing(filepath.Join(staging, "cases")); err != nil {
		return ProjectManifest{}, err
	}

	db, err := store.ReadSnapshot(filepath.Join(staging, "ledger.sqlite"))
	if err != nil {
		return ProjectManifest{}, fmt.Errorf("项目账本不可用：%w", err)
	}
	if m.Project.SchemaVersion != 0 && m.Project.SchemaVersion != db.Version {
		return ProjectManifest{}, fmt.Errorf("项目包清单的账本版本 %d 与实际 %d 不一致", m.Project.SchemaVersion, db.Version)
	}
	gaps, err := projectEvidenceGaps(filepath.Join(staging, "cases"), db, nil)
	if err != nil {
		return ProjectManifest{}, err
	}
	recorded := make(map[string]bool, len(m.Missing))
	for _, uri := range m.Missing {
		recorded[uri] = true
	}
	for _, gap := range gaps {
		if !recorded[gap] {
			return ProjectManifest{}, fmt.Errorf("证据 %s 缺失，但导出清单没有记录", gap)
		}
	}

	if len(m.Missing) != len(gaps) {
		return ProjectManifest{}, errors.New("项目包缺失清单含重复项或与实际缺失不符")
	}
	actual := ProjectCounts{
		Intents: len(db.Intents), Facts: len(db.Facts), Evidence: len(db.Evidence),
		Runs: len(db.Runs), Files: len(seen), Bytes: int64(total),
	}
	if m.Counts != actual {
		return ProjectManifest{}, fmt.Errorf("项目包清单统计与实际内容不一致：清单 %+v，实际 %+v", m.Counts, actual)
	}

	doc.Paused, doc.PauseKind, doc.ID = true, project.PauseKindManualPause, id
	rewritten, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return ProjectManifest{}, err
	}
	if err := os.WriteFile(filepath.Join(staging, "project.json"), append(rewritten, '\n'), 0o600); err != nil {
		return ProjectManifest{}, err
	}

	projectsRoot := filepath.Join(dataDir, "projects")
	if err := os.MkdirAll(projectsRoot, 0o755); err != nil {
		return ProjectManifest{}, err
	}
	target := filepath.Join(projectsRoot, id)
	if _, err := os.Stat(target); err == nil {
		return ProjectManifest{}, fmt.Errorf("项目 %s 已经存在；导入不会覆盖现有项目", id)
	} else if !os.IsNotExist(err) {
		return ProjectManifest{}, err
	}
	if err := os.Rename(staging, target); err != nil {
		return ProjectManifest{}, err
	}
	published = true
	m.Project.ID = id
	return m, nil
}

func walkProjectEntries(root, prefix string, wanted func(rel string) bool, entries *[]struct{ name, abs string }) error {
	if _, err := os.Stat(root); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	return filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == ".verify" || d.Name() == ".cyber" {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		rel, relErr := filepath.Rel(root, p)
		if relErr != nil {
			return relErr
		}
		rel = filepath.ToSlash(rel)
		if !wanted(rel) {
			return nil
		}
		*entries = append(*entries, struct{ name, abs string }{prefix + "/" + rel, p})
		return nil
	})
}

func projectCaseFileWanted(rel string) bool {
	parts := strings.Split(filepath.ToSlash(rel), "/")
	if len(parts) == 0 {
		return false
	}
	for _, part := range parts {
		if part == ".verify" || part == ".cyber" {
			return false
		}
	}
	base := parts[len(parts)-1]
	hasHandoff, hasAccess := false, false
	for _, part := range parts {
		switch part {
		case ".saker":
			hasHandoff = true
		case ".access":
			hasAccess = true
		}
	}
	if hasHandoff {
		return base == "worker-note.md" || base == "facts.jsonl" || base == "facts.offset" || strings.HasPrefix(base, "cursor-repair-") && strings.HasSuffix(base, ".json")
	}
	if hasAccess {
		switch base {
		case "entry.json", "material.json", "account.json":
			return true
		}
		return false
	}
	return true
}

func hiddenHeaderAccessIDs(caseRoot string) (map[string]bool, error) {
	rows, err := os.ReadDir(filepath.Join(caseRoot, ".access"))
	if os.IsNotExist(err) {
		return map[string]bool{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("读取登录材料目录失败：%w", err)
	}
	hidden := map[string]bool{}
	for _, row := range rows {
		if !row.IsDir() {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(caseRoot, ".access", row.Name(), "entry.json"))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("读取登录材料登记失败：%w", err)
		}
		var meta struct {
			Kind string `json:"kind"`
		}
		if json.Unmarshal(raw, &meta) != nil || meta.Kind == access.HeadersKind {
			hidden[row.Name()] = true
		}
	}
	return hidden, nil
}

func resetImportedHeaderSharing(caseRoot string) error {
	rows, err := os.ReadDir(filepath.Join(caseRoot, ".access"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("读取导入的登录材料失败：%w", err)
	}
	operatorOnly, err := json.Marshal(access.SharingPolicy{Mode: access.SharingOperator})
	if err != nil {
		return err
	}
	for _, row := range rows {
		if !row.IsDir() {
			continue
		}
		path := filepath.Join(caseRoot, ".access", row.Name(), "entry.json")
		raw, err := os.ReadFile(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return fmt.Errorf("读取导入的登录材料登记失败：%w", err)
		}
		var doc map[string]json.RawMessage
		if json.Unmarshal(raw, &doc) != nil {
			continue
		}
		var kind string
		if json.Unmarshal(doc["kind"], &kind) != nil || kind != access.HeadersKind {
			continue
		}
		doc["sharing"] = operatorOnly
		rewritten, err := json.MarshalIndent(doc, "", "  ")
		if err != nil {
			return err
		}
		if err := os.WriteFile(path, append(rewritten, '\n'), 0o600); err != nil {
			return fmt.Errorf("重置导入凭据共享策略失败：%w", err)
		}
	}
	return nil
}

func projectEvidenceGaps(caseRoot string, db store.DB, archived []File) ([]string, error) {
	var digests map[string]string
	if archived != nil {
		digests = make(map[string]string, len(archived))
		for _, f := range archived {
			if rel, ok := strings.CutPrefix(f.Path, "cases/"); ok {
				digests[rel] = f.SHA256
			}
		}
	}
	var missing []string
	seen := map[string]bool{}
	for _, e := range db.Evidence {
		var err error
		if digests != nil {
			err = evidence.VerifyArchived(caseRoot, e, digests)
		} else {
			err = evidence.Verify(caseRoot, e)
		}
		switch {
		case err == nil:
		case errors.Is(err, evidence.ErrMissing), errors.Is(err, evidence.ErrOutside):
			key := strings.TrimSpace(e.URI)
			if key == "" {
				key = e.ID
			}
			if !seen[key] {
				seen[key] = true
				missing = append(missing, key)
			}
		case errors.Is(err, evidence.ErrDigestMismatch):
			return nil, fmt.Errorf("%w：证据 %s（%s）的字节与登记摘要不符，项目包不能导出或导入", evidence.ErrDigestMismatch, e.ID, e.URI)
		default:
			return nil, fmt.Errorf("检查证据 %s（%s）：%w", e.ID, e.URI, err)
		}
	}
	return missing, nil
}

func readProjectManifest(zr *zip.ReadCloser) (ProjectManifest, []byte, error) {
	var m ProjectManifest
	var rawProject []byte
	found := false
	for _, zf := range zr.File {
		switch zf.Name {
		case ProjectManifestFile:
			if found {
				return m, nil, fmt.Errorf("项目包重复条目：%s", ProjectManifestFile)
			}
			body, err := readLimited(zf, maxProjectManifestBytes)
			if err != nil {
				return m, nil, err
			}
			if err := json.Unmarshal(body, &m); err != nil {
				return m, nil, fmt.Errorf("%s 不是合法 JSON", ProjectManifestFile)
			}
			found = true
		case "project.json":
			body, err := readLimited(zf, maxProjectManifestBytes)
			if err != nil {
				return m, nil, err
			}
			rawProject = body
		}
	}
	if !found {
		return m, nil, fmt.Errorf("项目包里没有 %s", ProjectManifestFile)
	}
	if m.Format != ProjectFormat {
		return m, nil, fmt.Errorf("不是Saker项目包（format=%q）", m.Format)
	}
	if m.Version != ProjectVersion {
		return m, nil, fmt.Errorf("项目包版本 %d 不受支持（当前 %d）", m.Version, ProjectVersion)
	}
	if len(rawProject) == 0 {
		return m, nil, errors.New("项目包缺少 project.json")
	}
	return m, rawProject, nil
}

func readLimited(zf *zip.File, limit int64) ([]byte, error) {
	rc, err := zf.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	body, err := io.ReadAll(io.LimitReader(rc, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > limit {
		return nil, fmt.Errorf("项目包元数据过大：%s", zf.Name)
	}
	return body, nil
}

func safeProjectID(id string) error {
	if id == "" || id == "." || id == ".." || id == "import" || len(id) > 64 {
		return fmt.Errorf("项目 id 不合法：%q", id)
	}
	if strings.HasPrefix(id, ".") || strings.HasSuffix(id, ".") || strings.HasSuffix(id, " ") || reservedWindowsName(id) {
		return fmt.Errorf("项目 id 在目标系统不可用：%q", id)
	}
	for _, r := range id {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			continue
		}
		return fmt.Errorf("项目 id 含有不允许的字符：%q", id)
	}
	return nil
}
