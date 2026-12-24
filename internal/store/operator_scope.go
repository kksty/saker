package store

import (
	"bufio"
	"crypto/rand"
	"encoding/base32"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kksty/saker/internal/model"
)

const OperatorScopeFile = "operator-scope.jsonl"

const OperatorScopeVersion = 1

const (
	OperatorScopeKindAuthorization = "authorization"
	OperatorScopeKindStop          = "stop"
)

const (
	MaxOperatorScopeSummaryRunes = 2000
	MaxOperatorScopeNoteRunes    = 4000
	MaxOperatorScopeIntentIDs    = 64
	MaxOperatorScopeEntityRefs   = 64
	MaxOperatorScopeRefRunes     = 256
	MaxOperatorScopeIDRunes      = 80
)

var (
	ErrOperatorScopeInvalid  = errors.New("操作员范围条目无效")
	ErrOperatorScopeConflict = errors.New("同一个操作员范围条目 id 对应不同内容")
)

type OperatorScopeEntry struct {
	V          int       `json:"v"`
	ID         string    `json:"id"`
	Kind       string    `json:"kind"`
	At         time.Time `json:"at"`
	Actor      string    `json:"actor"`
	Summary    string    `json:"summary"`
	IntentIDs  []string  `json:"intent_ids"`
	EntityRefs []string  `json:"entity_refs"`
	Note       string    `json:"note"`
}

type OperatorScopeBadLine struct {
	Line  int    `json:"line"`
	Error string `json:"error"`
}

type OperatorScope struct {
	Entries       []OperatorScopeEntry   `json:"entries"`
	BadLines      []OperatorScopeBadLine `json:"bad_lines,omitempty"`
	TruncatedTail bool                   `json:"truncated_tail,omitempty"`
}

func (o OperatorScope) Stops() []OperatorScopeEntry {
	out := make([]OperatorScopeEntry, 0, len(o.Entries))
	for _, e := range o.Entries {
		if e.Kind == OperatorScopeKindStop {
			out = append(out, e)
		}
	}
	return out
}

func OperatorScopePath(projectDir string) string {
	return filepath.Join(projectDir, OperatorScopeFile)
}

func (e OperatorScopeEntry) MatchesLateFact(f model.Fact) bool {
	if e.Kind != OperatorScopeKindStop || f.EntityRef == "" || !f.CreatedAt.After(e.At) {
		return false
	}
	for _, ref := range e.EntityRefs {
		if ref == f.EntityRef {
			return true
		}
	}
	return false
}

var operatorScopeAppendMu sync.Mutex

func AppendOperatorScope(projectDir string, entry OperatorScopeEntry) (OperatorScopeEntry, bool, error) {
	operatorScopeAppendMu.Lock()
	defer operatorScopeAppendMu.Unlock()
	return appendOperatorScopeLocked(projectDir, entry)
}

func appendOperatorScopeLocked(projectDir string, entry OperatorScopeEntry) (OperatorScopeEntry, bool, error) {
	if strings.TrimSpace(projectDir) == "" {
		return OperatorScopeEntry{}, false, fmt.Errorf("%w：项目目录为空", ErrOperatorScopeInvalid)
	}
	normalized, err := normalizeOperatorScopeEntry(entry)
	if err != nil {
		return OperatorScopeEntry{}, false, err
	}
	existing, err := ReadOperatorScope(projectDir)
	if err != nil {
		return OperatorScopeEntry{}, false, err
	}
	for _, old := range existing.Entries {
		if old.ID != normalized.ID {
			continue
		}
		if sameOperatorScopePayload(old, normalized) {
			return old, false, nil
		}
		return OperatorScopeEntry{}, false, fmt.Errorf("%w：%s", ErrOperatorScopeConflict, normalized.ID)
	}
	if n := len(existing.Entries); n > 0 && !existing.Entries[n-1].At.Before(normalized.At) {
		normalized.At = existing.Entries[n-1].At.Add(time.Nanosecond)
	}
	line, err := json.Marshal(normalized)
	if err != nil {
		return OperatorScopeEntry{}, false, err
	}
	prefix := []byte{}
	if existing.TruncatedTail {
		prefix = []byte("\n")
	}
	line = append(line, '\n')
	path := OperatorScopePath(projectDir)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return OperatorScopeEntry{}, false, fmt.Errorf("打开操作员范围文件失败：%w", err)
	}
	if _, err := f.Write(append(prefix, line...)); err != nil {
		_ = f.Close()
		return OperatorScopeEntry{}, false, fmt.Errorf("写操作员范围文件失败：%w", err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return OperatorScopeEntry{}, false, fmt.Errorf("同步操作员范围文件失败：%w", err)
	}
	if err := f.Close(); err != nil {
		return OperatorScopeEntry{}, false, err
	}
	return normalized, true, nil
}

func ReadOperatorScope(projectDir string) (OperatorScope, error) {
	out := OperatorScope{Entries: []OperatorScopeEntry{}}
	path := OperatorScopePath(projectDir)
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return out, nil
		}
		return out, fmt.Errorf("读取操作员范围文件失败：%w", err)
	}
	defer f.Close()
	r := bufio.NewReader(f)
	lineNo := 0
	for {
		line, readErr := r.ReadString('\n')
		if len(line) > 0 {
			complete := strings.HasSuffix(line, "\n")
			lineNo++
			content := strings.TrimRight(line, "\r\n")
			switch {
			case strings.TrimSpace(content) == "":
			case !complete:
				out.TruncatedTail = true
			default:
				entry, perr := parseOperatorScopeLine(content)
				if perr != nil {
					out.BadLines = append(out.BadLines, OperatorScopeBadLine{Line: lineNo, Error: perr.Error()})
				} else {
					out.Entries = append(out.Entries, entry)
				}
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				break
			}
			return out, fmt.Errorf("读取操作员范围文件失败：%w", readErr)
		}
		if !strings.HasSuffix(line, "\n") {
			break
		}
	}
	return out, nil
}

func parseOperatorScopeLine(line string) (OperatorScopeEntry, error) {
	var entry OperatorScopeEntry
	dec := json.NewDecoder(strings.NewReader(line))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&entry); err != nil {
		return OperatorScopeEntry{}, fmt.Errorf("不是合法的范围条目 JSON：%v", err)
	}
	if err := validateOperatorScopeEntry(entry); err != nil {
		return OperatorScopeEntry{}, err
	}
	entry = normalizeOperatorScopeRefs(entry)
	return entry, nil
}

func normalizeOperatorScopeEntry(entry OperatorScopeEntry) (OperatorScopeEntry, error) {
	entry.Summary = strings.TrimSpace(entry.Summary)
	entry.Note = strings.TrimSpace(entry.Note)
	if entry.V == 0 {
		entry.V = OperatorScopeVersion
	}
	if entry.At.IsZero() {
		entry.At = time.Now()
	}
	if strings.TrimSpace(entry.Actor) == "" {
		entry.Actor = "operator"
	} else {
		entry.Actor = strings.TrimSpace(entry.Actor)
	}
	if entry.Actor != "operator" {
		return OperatorScopeEntry{}, fmt.Errorf("%w：actor 只能是 operator", ErrOperatorScopeInvalid)
	}
	if strings.TrimSpace(entry.ID) == "" {
		id, err := newOperatorScopeID()
		if err != nil {
			return OperatorScopeEntry{}, err
		}
		entry.ID = id
	}
	entry = normalizeOperatorScopeRefs(entry)
	if err := validateOperatorScopeEntry(entry); err != nil {
		return OperatorScopeEntry{}, err
	}
	return entry, nil
}

func normalizeOperatorScopeRefs(entry OperatorScopeEntry) OperatorScopeEntry {
	entry.IntentIDs = normalizeOperatorScopeList(entry.IntentIDs)
	entry.EntityRefs = normalizeOperatorScopeList(entry.EntityRefs)
	return entry
}

func normalizeOperatorScopeList(in []string) []string {
	out := make([]string, 0, len(in))
	seen := map[string]bool{}
	for _, v := range in {
		v = strings.TrimSpace(v)
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}

func validateOperatorScopeEntry(entry OperatorScopeEntry) error {
	if entry.V != OperatorScopeVersion {
		return fmt.Errorf("%w：v 只能是 %d", ErrOperatorScopeInvalid, OperatorScopeVersion)
	}
	if err := validateOperatorScopeID(entry.ID); err != nil {
		return err
	}
	switch entry.Kind {
	case OperatorScopeKindAuthorization, OperatorScopeKindStop:
	default:
		return fmt.Errorf("%w：kind 只能是 authorization 或 stop", ErrOperatorScopeInvalid)
	}
	if entry.At.IsZero() {
		return fmt.Errorf("%w：at 缺失", ErrOperatorScopeInvalid)
	}
	if entry.Actor == "" {
		return fmt.Errorf("%w：actor 缺失", ErrOperatorScopeInvalid)
	}
	if entry.Summary == "" {
		return fmt.Errorf("%w：summary 不能为空", ErrOperatorScopeInvalid)
	}
	if n := len([]rune(entry.Summary)); n > MaxOperatorScopeSummaryRunes {
		return fmt.Errorf("%w：summary 最多 %d 字（当前 %d）", ErrOperatorScopeInvalid, MaxOperatorScopeSummaryRunes, n)
	}
	if n := len([]rune(entry.Note)); n > MaxOperatorScopeNoteRunes {
		return fmt.Errorf("%w：note 最多 %d 字（当前 %d）", ErrOperatorScopeInvalid, MaxOperatorScopeNoteRunes, n)
	}
	if len(entry.IntentIDs) > MaxOperatorScopeIntentIDs {
		return fmt.Errorf("%w：intent_ids 最多 %d 项", ErrOperatorScopeInvalid, MaxOperatorScopeIntentIDs)
	}
	if len(entry.EntityRefs) > MaxOperatorScopeEntityRefs {
		return fmt.Errorf("%w：entity_refs 最多 %d 项", ErrOperatorScopeInvalid, MaxOperatorScopeEntityRefs)
	}
	for _, ref := range entry.IntentIDs {
		if ref == "" || len([]rune(ref)) > MaxOperatorScopeRefRunes {
			return fmt.Errorf("%w：intent_ids 项应为 1–%d 字", ErrOperatorScopeInvalid, MaxOperatorScopeRefRunes)
		}
	}
	for _, ref := range entry.EntityRefs {
		if ref == "" || len([]rune(ref)) > MaxOperatorScopeRefRunes {
			return fmt.Errorf("%w：entity_refs 项应为 1–%d 字", ErrOperatorScopeInvalid, MaxOperatorScopeRefRunes)
		}
	}
	return nil
}

func validateOperatorScopeID(id string) error {
	if !strings.HasPrefix(id, "os-") || len(id) <= len("os-") || len(id) > MaxOperatorScopeIDRunes {
		return fmt.Errorf("%w：id 必须是 os- 前缀的稳定标识", ErrOperatorScopeInvalid)
	}
	for _, r := range id[len("os-"):] {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			continue
		}
		return fmt.Errorf("%w：id 含非法字符", ErrOperatorScopeInvalid)
	}
	return nil
}

func sameOperatorScopePayload(a, b OperatorScopeEntry) bool {
	return a.Kind == b.Kind && a.Actor == b.Actor && a.Summary == b.Summary &&
		slices.Equal(a.IntentIDs, b.IntentIDs) && slices.Equal(a.EntityRefs, b.EntityRefs) && a.Note == b.Note
}

func newOperatorScopeID() (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("操作员范围条目 id 熵不可用：%w", err)
	}
	code := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b[:])[:10]
	return "os-" + strings.ToLower(code), nil
}
