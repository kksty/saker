package vulnlib

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/kksty/saker/internal/evidence"
	"github.com/kksty/saker/internal/model"
)

const (
	FileName        = "vulns.json"
	EvidenceDir     = "evidence"
	MaxEvidenceCopy = 32 << 20
)

type Review struct {
	Verdict      string    `json:"verdict"`
	Notes        string    `json:"notes,omitempty"`
	VerifierRun  string    `json:"verifier_run,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
	ClaimVersion uint64    `json:"claim_version,omitempty"`
	ClaimHash    string    `json:"claim_hash,omitempty"`
}

const (
	ReviewBindingBound   = "bound"
	ReviewBindingStale   = "stale"
	ReviewBindingUnknown = "unknown"
	ReviewBindingNone    = "none"
)

type Entry struct {
	ID                 string    `json:"id"`
	ProjectID          string    `json:"project_id"`
	Project            string    `json:"project,omitempty"`
	SourceID           string    `json:"source_id"`
	IntentID           string    `json:"intent_id,omitempty"`
	Intent             string    `json:"intent,omitempty"`
	Title              string    `json:"title"`
	Summary            string    `json:"summary,omitempty"`
	Doc                string    `json:"doc,omitempty"`
	ClaimVersion       uint64    `json:"claim_version,omitempty"`
	ClaimHash          string    `json:"claim_hash,omitempty"`
	DeclaredConfidence string    `json:"declared_confidence,omitempty"`
	ConfidenceState    string    `json:"confidence_state,omitempty"`
	Severity           string    `json:"severity,omitempty"`
	SeverityBasis      string    `json:"severity_basis,omitempty"`
	Proof              string    `json:"proof,omitempty"`
	ProofState         string    `json:"proof_state,omitempty"`
	Withdrawn          bool      `json:"withdrawn,omitempty"`
	Label              string    `json:"label"`
	LabeledAt          time.Time `json:"labeled_at,omitzero"`
	Review             *Review   `json:"review,omitempty"`
	Evidence           []string  `json:"evidence,omitempty"`
	Dropped            []string  `json:"evidence_dropped,omitempty"`
	CreatedAt          time.Time `json:"created_at"`
	UpdatedAt          time.Time `json:"updated_at"`
	Orphaned           bool      `json:"orphaned,omitempty"`
}

func (e Entry) ReviewBinding() string {
	if e.Review == nil {
		return ReviewBindingNone
	}
	if e.ClaimVersion == 0 || e.ClaimHash == "" || e.Review.ClaimVersion == 0 || e.Review.ClaimHash == "" {
		return ReviewBindingUnknown
	}
	if e.ClaimVersion == e.Review.ClaimVersion && e.ClaimHash == e.Review.ClaimHash {
		return ReviewBindingBound
	}
	return ReviewBindingStale
}

type file struct {
	Version int     `json:"version"`
	Vulns   []Entry `json:"vulns"`
}

type Library struct {
	root string
	path string

	mu    sync.Mutex
	byKey map[string]*Entry
	byID  map[string]string
	order []string
}

var ErrCorrupt = errors.New("漏洞库索引无法解析")

func Open(dir string) (*Library, error) {
	if err := os.MkdirAll(filepath.Join(dir, EvidenceDir), 0o755); err != nil {
		return nil, err
	}
	l := &Library{
		root:  dir,
		path:  filepath.Join(dir, FileName),
		byKey: map[string]*Entry{},
		byID:  map[string]string{},
	}
	b, err := os.ReadFile(l.path)
	if err != nil {
		if os.IsNotExist(err) {
			return l, nil
		}
		return nil, err
	}
	var f file
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("%w: parse %s: %v", ErrCorrupt, l.path, err)
	}
	if f.Version < 1 {
		return nil, fmt.Errorf("%w: %s 不是有效索引（version=%d；应为 {\"version\":1,\"vulns\":[...]}）", ErrCorrupt, l.path, f.Version)
	}
	dupID := map[string]bool{}
	for i := range f.Vulns {
		e := f.Vulns[i]
		if e.Label == "" {
			e.Label = LabelPending
		}
		key := keyOf(e.ProjectID, e.SourceID)
		l.byKey[key] = &e
		if e.ID != "" && !dupID[e.ID] {
			if _, exists := l.byID[e.ID]; exists {
				delete(l.byID, e.ID)
				dupID[e.ID] = true
			} else {
				l.byID[e.ID] = key
			}
		}
		l.order = append(l.order, key)
	}
	return l, nil
}

func keyOf(projectID, sourceID string) string { return projectID + "\x00" + sourceID }

func QuarantineCorruptIndex(dir string) (string, error) {
	path := filepath.Join(dir, FileName)
	base := path + ".corrupt-" + time.Now().Format("20060102-150405")
	for i := 1; i <= 100; i++ {
		dst := base
		if i > 1 {
			dst = fmt.Sprintf("%s-%d", base, i)
		}
		if _, err := os.Stat(dst); err == nil {
			continue
		} else if !os.IsNotExist(err) {
			return "", err
		}
		if err := os.Rename(path, dst); err != nil {
			return "", err
		}
		return dst, nil
	}
	return "", fmt.Errorf("%s.corrupt-* 已有 100 个同名备份，未覆盖任何一个", path)
}

func (l *Library) Upsert(e Entry) (Entry, error) {
	if e.ProjectID == "" || e.SourceID == "" || e.Title == "" {
		return Entry{}, fmt.Errorf("漏洞条目缺 project_id / source_id / title")
	}
	l.mu.Lock()
	defer l.mu.Unlock()

	key := keyOf(e.ProjectID, e.SourceID)
	now := time.Now()
	if e.UpdatedAt.IsZero() {
		e.UpdatedAt = now
	}
	if old, ok := l.byKey[key]; ok {
		e.ID = old.ID
		e.CreatedAt = old.CreatedAt
		e.Orphaned = old.Orphaned
		e.Label = old.Label
		e.LabeledAt = old.LabeledAt
		if e.CreatedAt.IsZero() {
			e.CreatedAt = now
		}
		*old = e
	} else {
		e.ID = newID()
		e.Label = LabelPending
		e.LabeledAt = time.Time{}
		if e.CreatedAt.IsZero() {
			e.CreatedAt = now
		}
		cp := e
		l.byKey[key] = &cp
		l.byID[e.ID] = key
		l.order = append(l.order, key)
	}
	if err := l.flush(); err != nil {
		return e, err
	}
	return e, nil
}

func (l *Library) KeepEvidence(projectID, caseRoot string, uris []string) (kept, dropped []string) {
	for _, uri := range uris {
		if strings.TrimSpace(uri) == "" {
			continue
		}
		digest, preserved := evidence.ObjectDigest(uri)
		if !preserved {
			dropped = append(dropped, uri)
			continue
		}
		src := filepath.Join(caseRoot, filepath.FromSlash(uri))
		info, err := os.Stat(src)
		if err != nil || info.IsDir() {
			dropped = append(dropped, uri)
			continue
		}
		if info.Size() > MaxEvidenceCopy {
			dropped = append(dropped, uri)
			continue
		}
		rel := filepath.ToSlash(filepath.Join(EvidenceDir, projectID, filepath.FromSlash(uri)))
		dst := filepath.Join(l.root, filepath.FromSlash(rel))
		if got, err := fileDigest(dst); err != nil || got != digest {
			if err := evidence.CopyTo(caseRoot, model.Evidence{URI: uri, Digest: digest}, dst); err != nil {
				_ = os.Remove(dst)
				dropped = append(dropped, uri)
				continue
			}
		}
		kept = append(kept, rel)
	}
	return kept, dropped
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

func (l *Library) RemoveProject(projectID string) (int, error) {
	if projectID == "" || projectID == "." || projectID == ".." ||
		strings.ContainsAny(projectID, `/\`) {
		return 0, fmt.Errorf("无效的项目 id：%q", projectID)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	removed := 0
	order := make([]string, 0, len(l.order))
	byKey := make(map[string]*Entry, len(l.byKey))
	byID := make(map[string]string, len(l.byID))
	seenIDs := make(map[string]bool, len(l.byID))
	for _, key := range l.order {
		e := l.byKey[key]
		if e.ProjectID == projectID {
			removed++
			continue
		}
		order = append(order, key)
		byKey[key] = e
		if e.ID != "" && !seenIDs[e.ID] {
			seenIDs[e.ID] = true
			byID[e.ID] = key
		}
	}
	evidenceDir := filepath.Join(l.root, EvidenceDir, projectID)
	if removed == 0 {
		return 0, os.RemoveAll(evidenceDir)
	}
	l.order, l.byKey, l.byID = order, byKey, byID
	if err := l.flush(); err != nil {
		return removed, err
	}
	if err := os.RemoveAll(evidenceDir); err != nil {
		return removed, fmt.Errorf("删除项目漏洞证据副本失败：%w", err)
	}
	return removed, nil
}

func (l *Library) List(projectID, q string, limit int) []Entry {
	_, _, _, out := l.matchAll(Filter{Project: projectID, Q: q, Sort: SortTime})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

func (l *Library) Entry(projectID, sourceID string) (Entry, bool) {
	if l == nil || projectID == "" || sourceID == "" {
		return Entry{}, false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	e := l.byKey[keyOf(projectID, sourceID)]
	if e == nil {
		return Entry{}, false
	}
	return *e, true
}

func (l *Library) Count(projectID, q string) int {
	_, _, _, out := l.matchAll(Filter{Project: projectID, Q: q, Sort: SortTime})
	return len(out)
}

func keep(e Entry, projectID, q string) bool {
	if projectID != "" && e.ProjectID != projectID {
		return false
	}
	if q != "" && !match(e, q) {
		return false
	}
	return true
}

func match(e Entry, q string) bool {
	q = strings.ToLower(q)
	return strings.Contains(strings.ToLower(e.Title), q) ||
		strings.Contains(strings.ToLower(e.Summary), q) ||
		strings.Contains(strings.ToLower(e.Doc), q)
}

func (l *Library) Len() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.order)
}

func (l *Library) EvidencePath(rel string) (string, bool) {
	base := filepath.Join(l.root, EvidenceDir)
	abs := filepath.Join(l.root, filepath.FromSlash(rel))
	if !strings.HasPrefix(abs, base+string(os.PathSeparator)) {
		return "", false
	}
	if _, err := os.Stat(abs); err != nil {
		return "", false
	}
	return abs, true
}

func (l *Library) flush() error {
	entries := make([]Entry, 0, len(l.order))
	for _, key := range l.order {
		entries = append(entries, *l.byKey[key])
	}
	b, err := json.MarshalIndent(file{Version: 1, Vulns: entries}, "", "  ")
	if err != nil {
		return err
	}
	tmp := l.path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, l.path)
}

func newID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return "gv_" + hex.EncodeToString(b[:])
}
