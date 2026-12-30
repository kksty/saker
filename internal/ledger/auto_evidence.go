package ledger

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
)

const AutoEvidenceManifestSuffix = ".auto-evidence.jsonl"

func AutoEvidenceManifestRel(runID string) string {
	return "runs/" + runID + AutoEvidenceManifestSuffix
}

func AutoEvidenceManifestPath(runsDir, runID string) string {
	return filepath.Join(runsDir, runID+AutoEvidenceManifestSuffix)
}

func ReadAutoEvidenceManifest(path string) (model.AutoEvidenceHeader, []model.AutoEvidenceEntry, error) {
	f, err := os.Open(path)
	if err != nil {
		return model.AutoEvidenceHeader{}, nil, err
	}
	defer f.Close()
	return readAutoEvidenceManifest(f)
}

func readAutoEvidenceManifest(r io.Reader) (model.AutoEvidenceHeader, []model.AutoEvidenceEntry, error) {
	var header model.AutoEvidenceHeader
	entries := []model.AutoEvidenceEntry{}
	scan := bufio.NewScanner(r)
	scan.Buffer(make([]byte, 0, 64<<10), 4<<20)
	line := 0
	for scan.Scan() {
		text := strings.TrimSpace(scan.Text())
		if text == "" {
			continue
		}
		line++
		if line == 1 {
			if err := json.Unmarshal([]byte(text), &header); err != nil {
				return model.AutoEvidenceHeader{}, nil, fmt.Errorf("自动证据清单头行无法解析：%w", err)
			}
			if header.Kind != "header" {
				return model.AutoEvidenceHeader{}, nil, errors.New("自动证据清单首行不是头行")
			}
			continue
		}
		var entry model.AutoEvidenceEntry
		if err := json.Unmarshal([]byte(text), &entry); err != nil {
			return model.AutoEvidenceHeader{}, nil, fmt.Errorf("自动证据清单第 %d 行无法解析：%w", line, err)
		}
		if entry.Path == "" || entry.Disposition == "" {
			return model.AutoEvidenceHeader{}, nil, fmt.Errorf("自动证据清单第 %d 行缺少 path 或 disposition", line)
		}
		entries = append(entries, entry)
	}
	if err := scan.Err(); err != nil {
		return model.AutoEvidenceHeader{}, nil, fmt.Errorf("读取自动证据清单失败：%w", err)
	}
	if line == 0 {
		return model.AutoEvidenceHeader{}, nil, errors.New("自动证据清单为空")
	}
	return header, entries, nil
}

func plainRunFileID(runID string) bool {
	if runID == "" || runID == "." || runID == ".." {
		return false
	}
	for _, r := range runID {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-':
		default:
			return false
		}
	}
	return true
}

func (g *Ingestor) runsDir(caseRoot string) string {
	if dir := strings.TrimSpace(g.RunsDir); dir != "" {
		return dir
	}
	clean := filepath.Clean(caseRoot)
	if clean == "" || clean == "." || clean == string(filepath.Separator) {
		return ""
	}
	if filepath.Base(clean) == "cases" {
		return filepath.Join(filepath.Dir(clean), "runs")
	}
	return filepath.Join(clean, "runs")
}

func (g *Ingestor) limitSource() string {
	if source := strings.TrimSpace(g.EvidenceLimitSource); source != "" {
		return source
	}
	return model.EvidenceLimitSourceInstance
}

func writeAutoEvidenceManifest(runsDir, runID, intentID string, since time.Time, limit int, source string, entries []model.AutoEvidenceEntry) (model.AutoEvidenceHeader, error) {
	if !plainRunFileID(runID) {
		return model.AutoEvidenceHeader{}, fmt.Errorf("run ID %q 不能用作清单文件名", runID)
	}
	if strings.TrimSpace(runsDir) == "" {
		return model.AutoEvidenceHeader{}, errors.New("无法定位项目 runs 目录")
	}
	counts := model.AutoEvidenceCounts{}
	for _, entry := range entries {
		counts.Add(entry.Disposition)
	}
	at := time.Now()
	header := model.AutoEvidenceHeader{
		Kind:           "header",
		Run:            runID,
		Intent:         intentID,
		EffectiveLimit: limit,
		LimitSource:    source,
		At:             at,
		Total:          counts.Total,
		Counts:         counts,
	}
	if !since.IsZero() {
		t := since
		header.Since = &t
	}
	if err := os.MkdirAll(runsDir, 0o755); err != nil {
		return header, err
	}
	path := AutoEvidenceManifestPath(runsDir, runID)
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644)
	if err != nil {
		return header, err
	}
	cleanup := func() {
		_ = f.Close()
		_ = os.Remove(tmp)
	}
	enc := json.NewEncoder(f)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(header); err != nil {
		cleanup()
		return header, err
	}
	for _, entry := range entries {
		if err := enc.Encode(entry); err != nil {
			cleanup()
			return header, err
		}
	}
	if err := f.Sync(); err != nil {
		cleanup()
		return header, err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return header, err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return header, err
	}
	return header, nil
}

type harvestOutcome struct {
	Registered    int
	Omitted       int
	Warnings      []string
	StorageFailed bool
	Entries       []model.AutoEvidenceEntry
}

type priorAutoEntry struct {
	Digest     string
	EvidenceID string
}

func evidenceWorkRel(caseRoot, workDir, sourceURI string) string {
	sourceURI = strings.TrimSpace(sourceURI)
	if sourceURI == "" || caseRoot == "" || workDir == "" {
		return ""
	}
	abs := filepath.Join(caseRoot, filepath.FromSlash(sourceURI))
	rel, err := filepath.Rel(workDir, abs)
	if err != nil || rel == "." || filepath.IsAbs(rel) {
		return ""
	}
	rel = filepath.ToSlash(rel)
	if rel == ".." || strings.HasPrefix(rel, "../") {
		return ""
	}
	return rel
}

func evidenceDeclaredRel(caseRoot, workDir, sourceURI string) string {
	sourceURI = strings.TrimSpace(sourceURI)
	if sourceURI == "" || caseRoot == "" || workDir == "" {
		return ""
	}
	abs := filepath.Join(caseRoot, filepath.FromSlash(sourceURI))
	rel, err := filepath.Rel(workDir, abs)
	if err != nil || rel == "." || filepath.IsAbs(rel) {
		return ""
	}
	return filepath.ToSlash(rel)
}

func evidenceByIDIndex(rows []model.Evidence) map[string]model.Evidence {
	out := make(map[string]model.Evidence, len(rows))
	for _, row := range rows {
		if row.ID != "" {
			out[row.ID] = row
		}
	}
	return out
}

func seenEvidenceDigests(rows []model.Evidence) map[string]bool {
	out := make(map[string]bool, len(rows))
	for _, row := range rows {
		if row.Digest != "" {
			out[row.Digest] = true
		}
	}
	return out
}

func runDeclaredEvidence(runID, intentID, caseRoot, workDir string, rows []model.Evidence, facts []model.Fact) map[string]string {
	referenced := map[string]bool{}
	for _, f := range facts {
		if intentID != "" && f.IntentID != intentID {
			continue
		}
		for _, id := range f.EvidenceIDs {
			referenced[id] = true
		}
		for _, id := range f.PendingEvidence {
			referenced[id] = true
		}
	}
	out := map[string]string{}
	for _, row := range rows {
		if row.RunID != runID || row.Digest == "" || !referenced[row.ID] {
			continue
		}
		rel := evidenceDeclaredRel(caseRoot, workDir, row.SourceURI)
		if rel == "" {
			continue
		}
		if _, ok := out[rel]; !ok {
			out[rel] = row.ID
		}
	}
	return out
}

func (g *Ingestor) priorAutoEvidence(runID, intentID, caseRoot, workDir, runsDir string, declared map[string]bool, rows []model.Evidence, facts []model.Fact, ledgerFallback bool) (map[string]priorAutoEntry, map[string]string) {
	out := map[string]priorAutoEntry{}
	declaredByLedger := runDeclaredEvidence(runID, intentID, caseRoot, workDir, rows, facts)
	if g.Store == nil || runID == "" {
		return out, declaredByLedger
	}
	byRelDigest := map[string]model.Evidence{}
	for _, row := range rows {
		if row.RunID != runID || row.Digest == "" {
			continue
		}
		rel := evidenceWorkRel(caseRoot, workDir, row.SourceURI)
		if rel == "" {
			continue
		}
		key := rel + "\x00" + row.Digest
		if _, ok := byRelDigest[key]; !ok {
			byRelDigest[key] = row
		}
	}
	manifestKnown := false
	manifestListed := map[string]bool{}
	if runsDir != "" && plainRunFileID(runID) {
		header, entries, err := ReadAutoEvidenceManifest(AutoEvidenceManifestPath(runsDir, runID))
		if err == nil && header.Run == runID {
			manifestKnown = true
			for _, entry := range entries {
				if entry.Path != "" {
					manifestListed[entry.Path] = true
				}
				if entry.Disposition != model.AutoEvidenceAutoRegistered || entry.Path == "" || declared[entry.Path] {
					continue
				}
				if declaredByLedger[entry.Path] != "" {
					continue
				}
				row, ok := byRelDigest[entry.Path+"\x00"+entry.Digest]
				if !ok {
					continue
				}
				out[entry.Path] = priorAutoEntry{Digest: row.Digest, EvidenceID: row.ID}
			}
		}
	}
	if !ledgerFallback {
		return out, declaredByLedger
	}
	for _, row := range rows {
		if row.RunID != runID || row.Digest == "" {
			continue
		}
		rel := evidenceWorkRel(caseRoot, workDir, row.SourceURI)
		if rel == "" || declared[rel] || declaredByLedger[rel] != "" {
			continue
		}
		if _, ok := out[rel]; ok {
			continue
		}
		if manifestKnown && manifestListed[rel] {
			continue
		}
		out[rel] = priorAutoEntry{Digest: row.Digest, EvidenceID: row.ID}
	}
	return out, declaredByLedger
}

func autoEvidenceExcludedDirName(name string) bool {
	switch name {
	case "__pycache__", ".cyber", ".git", "node_modules", HandoffDir, ".verify", ".evidence", executor.SessionDir:
		return true
	}
	return false
}

func autoEvidenceExcludedFileName(name string) bool {
	return name == executor.SessionFile || strings.HasSuffix(name, ".aop.jsonl")
}

func fileDigest(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (g *Ingestor) harvest(runID, intentID, caseRoot, workDir string, since time.Time, limit int, declared map[string]bool, prior map[string]priorAutoEntry, evidenceByID map[string]model.Evidence, seen map[string]bool) harvestOutcome {
	var out harvestOutcome
	if g.Store == nil || strings.TrimSpace(workDir) == "" || limit <= 0 {
		return out
	}
	if seen == nil {
		seen = map[string]bool{}
	}
	claimBudget := len(prior)
	newRegistered := 0
	add := func(entry model.AutoEvidenceEntry) {
		out.Entries = append(out.Entries, entry)
	}

	walkErr := filepath.WalkDir(workDir, func(p string, d os.DirEntry, walkErr error) error {
		rel, relErr := filepath.Rel(workDir, p)
		relSlash := ""
		if relErr == nil {
			relSlash = filepath.ToSlash(rel)
		}
		if walkErr != nil {
			add(model.AutoEvidenceEntry{
				Kind:        "entry",
				Path:        relSlash,
				Disposition: model.AutoEvidenceError,
				Error:       walkErr.Error(),
			})
			out.Warnings = append(out.Warnings, fmt.Sprintf("自动证据清单遍历「%s」失败：%v", clipRunes(relSlash, 120), walkErr))
			return nil
		}
		if relErr != nil {
			add(model.AutoEvidenceEntry{
				Kind:        "entry",
				Path:        relSlash,
				Disposition: model.AutoEvidenceError,
				Error:       relErr.Error(),
			})
			return nil
		}
		if d.IsDir() {
			if relSlash == "." {
				return nil
			}
			if autoEvidenceExcludedDirName(d.Name()) {
				add(model.AutoEvidenceEntry{Kind: "entry", Path: relSlash, Disposition: model.AutoEvidenceExcludedDir})
				return filepath.SkipDir
			}
			return nil
		}
		if declared[relSlash] {
			return nil
		}
		info, infoErr := d.Info()
		if infoErr != nil {
			add(model.AutoEvidenceEntry{
				Kind:        "entry",
				Path:        relSlash,
				Disposition: model.AutoEvidenceError,
				Error:       infoErr.Error(),
			})
			out.Warnings = append(out.Warnings, fmt.Sprintf("本轮产出文件「%s」无法登记：%v", clipRunes(relSlash, 120), infoErr))
			return nil
		}
		entry := model.AutoEvidenceEntry{Kind: "entry", Path: relSlash}
		if size := info.Size(); size >= 0 {
			entry.Size = &size
		}
		if !info.ModTime().IsZero() {
			t := info.ModTime()
			entry.ModTime = &t
		}
		if autoEvidenceExcludedFileName(d.Name()) {
			entry.Disposition = model.AutoEvidenceExcludedFile
			add(entry)
			return nil
		}
		if prev, ok := prior[relSlash]; ok && info.Mode().IsRegular() && info.Size() > 0 && prev.Digest != "" {
			if digest, err := fileDigest(p); err == nil && digest == prev.Digest {
				if row, ok := evidenceByID[prev.EvidenceID]; ok && row.RunID == runID && row.Digest == digest {
					entry.Disposition = model.AutoEvidenceAutoRegistered
					entry.Digest = digest
					entry.EvidenceID = row.ID
					seen[digest] = true
					add(entry)
					return nil
				}
			}
		}
		if !info.Mode().IsRegular() {
			entry.Disposition = model.AutoEvidenceNonRegular
			add(entry)
			return nil
		}
		if info.Size() == 0 {
			entry.Disposition = model.AutoEvidenceEmpty
			add(entry)
			return nil
		}
		if info.ModTime().Before(since) {
			entry.Disposition = model.AutoEvidenceNotNew
			add(entry)
			return nil
		}
		digest, digestErr := fileDigest(p)
		if digestErr != nil {
			entry.Disposition = model.AutoEvidenceError
			entry.Error = "读取文件摘要失败：" + digestErr.Error()
			add(entry)
			out.Warnings = append(out.Warnings, fmt.Sprintf("本轮产出文件「%s」无法登记：%v", clipRunes(relSlash, 120), digestErr))
			return nil
		}
		entry.Digest = digest
		if seen[digest] {
			entry.Disposition = model.AutoEvidenceDuplicateDigest
			add(entry)
			return nil
		}
		if claimBudget+newRegistered >= limit {
			entry.Disposition = model.AutoEvidenceOmittedLimit
			add(entry)
			out.Omitted++
			return nil
		}
		record, err := preserveEvidence(runID, intentID, caseRoot, workDir, relSlash, "", nil)
		if err == nil {
			var stored model.Evidence
			if stored, err = g.Store.AddEvidence(record); err == nil {
				seen[record.Digest] = true
				newRegistered++
				out.Registered++
				entry.Disposition = model.AutoEvidenceAutoRegistered
				entry.Digest = record.Digest
				entry.EvidenceID = stored.ID
				add(entry)
				return nil
			}
			err = fmt.Errorf("%w: %w", errEvidenceStorage, err)
		}
		out.StorageFailed = out.StorageFailed || errors.Is(err, errEvidenceStorage)
		entry.Disposition = model.AutoEvidenceError
		entry.Error = err.Error()
		add(entry)
		out.Warnings = append(out.Warnings, fmt.Sprintf("本轮产出文件「%s」无法登记：%v", clipRunes(relSlash, 120), err))
		return nil
	})
	if walkErr != nil {
		out.Warnings = append(out.Warnings, fmt.Sprintf("本轮产出文件遍历失败：%v", walkErr))
		if len(out.Entries) == 0 {
			add(model.AutoEvidenceEntry{
				Kind:        "entry",
				Path:        ".",
				Disposition: model.AutoEvidenceError,
				Error:       walkErr.Error(),
			})
		}
	}
	return out
}

func (g *Ingestor) autoEvidenceOutcome(runID, intentID, caseRoot, workDir, runsDir string, since time.Time, limit int, source string, declaredOrder []string, byRel map[string]string, declaredErrs map[string]string, evidenceByID map[string]model.Evidence, harvested []model.AutoEvidenceEntry) (model.AutoEvidenceOutcome, []string) {
	if limit <= 0 {
		return model.AutoEvidenceOutcome{EffectiveLimit: 0, LimitSource: source}, nil
	}
	entries := make([]model.AutoEvidenceEntry, 0, len(declaredOrder)+len(harvested))
	for _, rel := range declaredOrder {
		entry := model.AutoEvidenceEntry{Kind: "entry", Path: rel}
		abs := filepath.Join(workDir, filepath.FromSlash(rel))
		if info, err := os.Stat(abs); err == nil && info.Mode().IsRegular() {
			size := info.Size()
			entry.Size = &size
			if !info.ModTime().IsZero() {
				t := info.ModTime()
				entry.ModTime = &t
			}
		}
		if id, ok := byRel[rel]; ok {
			entry.Disposition = model.AutoEvidenceDeclared
			entry.EvidenceID = id
			if row, ok := evidenceByID[id]; ok {
				entry.Digest = row.Digest
			} else if g.Store != nil {
				if row, ok := g.Store.EvidenceByID(id); ok {
					entry.Digest = row.Digest
				}
			}
			entries = append(entries, entry)
			continue
		}
		reason := declaredErrs[rel]
		if reason == "" {
			reason = "证据未登记"
		}
		entry.Disposition = model.AutoEvidenceError
		entry.Error = reason
		entries = append(entries, entry)
	}
	entries = append(entries, harvested...)
	counts := model.AutoEvidenceCounts{}
	for _, entry := range entries {
		counts.Add(entry.Disposition)
	}
	out := model.AutoEvidenceOutcome{EffectiveLimit: limit, LimitSource: source, Counts: counts}
	rel := AutoEvidenceManifestRel(runID)
	if runsDir == "" {
		out.ManifestError = "无法定位项目 runs 目录"
		return out, []string{"本轮自动证据清单写入失败：" + out.ManifestError}
	}
	header, err := writeAutoEvidenceManifest(runsDir, runID, intentID, since, limit, source, entries)
	if err != nil {
		out.ManifestError = err.Error()
		return out, []string{"本轮自动证据清单写入失败：" + err.Error()}
	}
	out.Manifest = rel
	at := header.At
	out.ManifestAt = &at
	return out, nil
}
