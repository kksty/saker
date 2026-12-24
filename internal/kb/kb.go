package kb

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

//go:embed assets/entries
var assets embed.FS

const (
	BuiltinDir     = "builtin"
	LocalDir       = "entries"
	OriginBuiltin  = "builtin"
	OriginInstance = "instance"
)

type Entry struct {
	ID            string     `json:"id"`
	Title         string     `json:"title"`
	Description   string     `json:"description"`
	Detail        string     `json:"detail"`
	Commands      []string   `json:"commands,omitempty"`
	Tags          []string   `json:"tags,omitempty"`
	Source        string     `json:"source,omitempty"`
	CreatedAt     time.Time  `json:"created_at,omitempty"`
	Applicability string     `json:"applicability,omitempty"`
	SourceRefs    []string   `json:"source_refs,omitempty"`
	UpdatedAt     *time.Time `json:"updated_at,omitempty"`
	Promotion     string     `json:"promotion,omitempty"`
	Deleted       bool       `json:"deleted,omitempty"`

	origin string
	covers bool
}

func (e Entry) Origin() string { return e.origin }

func (e Entry) CoversBuiltin() bool { return e.covers }

func (l *Library) hasBuiltin(id string) bool {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.builtin[id]
}

type Library struct {
	mu      sync.RWMutex
	editMu  sync.Mutex
	dir     string
	entries []Entry
	builtin map[string]bool
}

func (l *Library) Dir() string {
	if l == nil {
		return ""
	}
	return l.dir
}

func (l *Library) Entries() []Entry {
	entries := l.snapshotEntries()
	out := make([]Entry, 0, len(entries))
	for _, e := range entries {
		if !e.Deleted {
			out = append(out, e)
		}
	}
	return out
}

func (l *Library) snapshotEntries() []Entry {
	if l == nil {
		return nil
	}
	l.mu.RLock()
	defer l.mu.RUnlock()
	return cloneEntries(l.entries)
}

func Ensure(dir string) (int, error) {
	if err := os.MkdirAll(filepath.Join(dir, LocalDir), 0o755); err != nil {
		return 0, err
	}
	target := filepath.Join(dir, BuiltinDir)
	if err := os.MkdirAll(target, 0o755); err != nil {
		return 0, err
	}
	count := 0
	keep := map[string]bool{}
	err := fs.WalkDir(assets, "assets/entries", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if !strings.EqualFold(filepath.Ext(p), ".json") {
			return nil
		}
		data, err := assets.ReadFile(p)
		if err != nil {
			return err
		}
		name := filepath.Base(p)
		keep[name] = true
		dst := filepath.Join(target, name)
		if cur, err := os.ReadFile(dst); err == nil && string(cur) == string(data) {
			count++
			return nil
		}
		if err := os.WriteFile(dst, data, 0o644); err != nil {
			return err
		}
		count++
		return nil
	})
	if err != nil {
		return count, err
	}
	items, err := os.ReadDir(target)
	if err != nil {
		return count, err
	}
	for _, item := range items {
		if item.IsDir() || !strings.HasSuffix(strings.ToLower(item.Name()), ".json") || keep[item.Name()] {
			continue
		}
		if err := os.Remove(filepath.Join(target, item.Name())); err != nil {
			return count, err
		}
	}
	return count, nil
}

func CopyTo(srcDir, dstDir string) error {
	l, err := Open(srcDir)
	if err != nil {
		return err
	}
	return l.CopyTo(dstDir)
}

func (l *Library) CopyTo(dstDir string) error {
	entries := l.Entries()
	for _, e := range entries {
		if !validID(e.ID) {
			return fmt.Errorf("无效知识 ID：%s", e.ID)
		}
	}
	dst := filepath.Join(dstDir, LocalDir)
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	wanted := map[string]bool{}
	for _, e := range entries {
		name := e.ID + ".json"
		wanted[name] = true
		e.Promotion = ""
		if err := writeJSONAtomic(filepath.Join(dst, name), e); err != nil {
			return err
		}
	}
	files, err := os.ReadDir(dst)
	if err != nil {
		return err
	}
	for _, file := range files {
		if !file.IsDir() && strings.EqualFold(filepath.Ext(file.Name()), ".json") && !wanted[file.Name()] {
			if err := os.Remove(filepath.Join(dst, file.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

func Open(dir string) (*Library, error) {
	return open(dir, false)
}

func open(dir string, strict bool) (*Library, error) {
	l := &Library{dir: filepath.Join(dir, LocalDir)}
	for _, layer := range []struct{ sub, origin string }{
		{BuiltinDir, OriginBuiltin},
		{LocalDir, OriginInstance},
	} {
		if err := l.load(filepath.Join(dir, layer.sub), layer.origin, strict); err != nil {
			return nil, err
		}
	}
	builtin := make(map[string]bool, len(l.entries))
	for _, e := range l.entries {
		if e.origin == OriginBuiltin {
			builtin[e.ID] = true
		}
	}
	seen := make(map[string]int, len(l.entries))
	merged := l.entries[:0]
	for _, e := range l.entries {
		if i, ok := seen[e.ID]; ok {
			merged[i] = e
			continue
		}
		seen[e.ID] = len(merged)
		merged = append(merged, e)
	}
	for i := range merged {
		if merged[i].origin == OriginInstance {
			merged[i].covers = builtin[merged[i].ID]
		}
	}
	l.builtin = builtin
	l.entries = merged
	sort.SliceStable(l.entries, func(i, j int) bool { return l.entries[i].ID < l.entries[j].ID })
	return l, nil
}

func (l *Library) load(dir, origin string, strict bool) error {
	seen := map[string]bool{}
	items, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, item := range items {
		if item.IsDir() || !strings.HasSuffix(strings.ToLower(item.Name()), ".json") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, item.Name()))
		if err != nil {
			if strict {
				return err
			}
			continue
		}
		var e Entry
		if json.Unmarshal(b, &e) != nil || (!e.Deleted && strings.TrimSpace(e.Title) == "") {
			if strict {
				return fmt.Errorf("KB 文件无效：%s", filepath.Join(dir, item.Name()))
			}
			continue
		}
		if e.ID == "" {
			e.ID = strings.TrimSuffix(item.Name(), filepath.Ext(item.Name()))
		}
		if strict && (!validID(e.ID) || seen[e.ID]) {
			return fmt.Errorf("KB ID 无效或同层重复：%s", e.ID)
		}
		seen[e.ID] = true
		e.origin = origin
		l.entries = append(l.entries, e)
	}
	return nil
}

func (l *Library) Search(query string, tags []string, limit int) []Entry {
	if l == nil {
		return nil
	}
	if limit <= 0 {
		limit = 5
	}
	if limit > 20 {
		limit = 20
	}
	q := strings.ToLower(strings.TrimSpace(query))
	wantTags := make([]string, 0, len(tags))
	for _, t := range tags {
		if t = strings.ToLower(strings.TrimSpace(t)); t != "" {
			wantTags = append(wantTags, t)
		}
	}
	type hit struct {
		e     Entry
		score int
	}
	var hits []hit
	for _, e := range l.Entries() {
		if !hasTags(e, wantTags) {
			continue
		}
		score := 0
		if q != "" {
			if strings.Contains(strings.ToLower(e.Title), q) {
				score += 5
			}
			if strings.Contains(strings.ToLower(e.Description), q) {
				score += 3
			}
			if strings.Contains(strings.ToLower(e.Detail+" "+e.Applicability), q) {
				score++
			}
			for _, t := range e.Tags {
				if strings.Contains(strings.ToLower(t), q) {
					score += 4
				}
			}
			if score == 0 {
				continue
			}
		}
		score += 2 * len(wantTags)
		hits = append(hits, hit{e: e, score: score})
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].score != hits[j].score {
			return hits[i].score > hits[j].score
		}
		return hits[i].e.ID < hits[j].e.ID
	})
	if len(hits) > limit {
		hits = hits[:limit]
	}
	out := make([]Entry, 0, len(hits))
	for _, h := range hits {
		out = append(out, h.e)
	}
	return out
}

func hasTags(e Entry, want []string) bool {
	for _, w := range want {
		found := false
		for _, t := range e.Tags {
			if strings.EqualFold(t, w) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

type Brief struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Description string   `json:"description,omitempty"`
	Tags        []string `json:"tags,omitempty"`
	HasDetail   bool     `json:"has_detail"`
	NCommands   int      `json:"n_commands"`
}

type HitList struct {
	Entries   []Brief           `json:"entries"`
	Revisions map[string]string `json:"revisions"`
}

type Opened struct {
	Entry    Entry  `json:"entry"`
	Revision string `json:"revision"`
}

var ErrNotFound = errors.New("知识条目不存在")

func (l *Library) SearchBriefs(query string, tags []string, limit int) HitList {
	entries := l.Search(query, tags, limit)
	briefs := make([]Brief, 0, len(entries))
	for _, e := range entries {
		briefs = append(briefs, Brief{
			ID:          e.ID,
			Title:       e.Title,
			Description: e.Description,
			Tags:        e.Tags,
			HasDetail:   strings.TrimSpace(e.Detail) != "",
			NCommands:   len(e.Commands),
		})
	}
	return HitList{Entries: briefs, Revisions: Revisions(entries)}
}

func (l *Library) Lookup(id string) (Opened, error) {
	if l != nil {
		for _, e := range l.Entries() {
			if e.ID == id {
				return Opened{Entry: e, Revision: Revision(e)}, nil
			}
		}
	}
	return Opened{}, ErrNotFound
}
