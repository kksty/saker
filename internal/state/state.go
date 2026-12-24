package state

import (
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

const template = `# 目标与证据进度（还缺什么）
- （无）

# 判断与结论（事实只引用 id / 证据位置，不抄正文）
- （无）

# 待验证线索（为什么值得验、缺什么）
- （无）

# 已排除（理由）
- （无）

# 活跃意图与停放（id、卡点、下一步）
- （无）

# 下一个动作
- （无）
`

type File struct {
	mu     sync.Mutex
	path   string
	ledger *store.Store
}

func New(path string) *File { return &File{path: path} }

func NewLedger(path string, ledger *store.Store) *File { return &File{path: path, ledger: ledger} }

func (f *File) Bind(ledger *store.Store) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ledger = ledger
}

func (f *File) Snapshot() (model.Notebook, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.snapshotLocked()
}

func (f *File) snapshotLocked() (model.Notebook, error) {
	if f.ledger != nil {
		if n, ok := f.ledger.Notebook(); ok {
			return n, nil
		}
	}
	b, err := os.ReadFile(f.path)
	if os.IsNotExist(err) {
		b, err = []byte(template), nil
	}
	if err != nil {
		return model.Notebook{}, err
	}
	return model.Notebook{ID: "commander", State: string(b), NoteRef: model.NoteRef{SHA256: store.NoteHash(string(b))}}, nil
}

func (f *File) Replace(expected uint64, text, writer, runID string, refs map[string]uint64) (model.Notebook, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.ledger == nil {
		return model.Notebook{}, "", os.ErrInvalid
	}
	n, err := f.ledger.SaveNotebook(expected, text, writer, runID, refs)
	if err != nil {
		return model.Notebook{}, "", err
	}
	if err := f.saveLocked(text); err != nil {
		return n, err.Error(), nil
	}
	return n, "", nil
}

func (f *File) Path() string { return f.path }

func (f *File) Load() (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n, err := f.snapshotLocked()
	return n.State, err
}

func (f *File) Current() (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.currentLocked()
}

func (f *File) currentLocked() (string, error) {
	if f.ledger != nil {
		if n, ok := f.ledger.Notebook(); ok {
			return n.State, nil
		}
	}
	b, err := os.ReadFile(f.path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", err
	}
	return string(b), nil
}

func (f *File) Append(text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	cur, err := f.currentLocked()
	if err != nil {
		return err
	}
	if cur != "" && !strings.HasSuffix(cur, "\n") {
		cur += "\n"
	}
	return f.writeLocked(cur + text)
}

func (f *File) Clear() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.writeLocked("")
}

func (f *File) Save(text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.writeLocked(text)
}

func (f *File) writeLocked(text string) error {
	if f.ledger != nil {
		n, _ := f.ledger.Notebook()
		if _, err := f.ledger.SaveNotebook(n.Version, text, "operator", "", nil); err != nil {
			return err
		}
	}
	return f.saveLocked(text)
}

func (f *File) saveLocked(text string) error {
	if err := os.MkdirAll(filepath.Dir(f.path), 0o755); err != nil {
		return err
	}
	tmp := f.path + ".tmp"
	if err := os.WriteFile(tmp, []byte(text), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, f.path)
}
