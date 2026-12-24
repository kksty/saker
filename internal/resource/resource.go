package resource

import (
	"errors"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/kksty/saker/internal/access"
	"github.com/kksty/saker/internal/model"
)

var ErrInvalidID = errors.New("资源 id 无效")

var ErrUnknownKind = errors.New("资源类型无效")

type Ledger interface {
	Runs() []model.Run
	GetRun(id string) (model.Run, bool)
	ListIntents() []model.Intent
	GetIntent(id string) (model.Intent, bool)
	Actions(intentID string) []model.ExternalAction
	GetAction(id string) (model.ExternalAction, bool)
}

type Runtime interface {
	BrowserCommandActive(accessID string) bool
	BrowserControlPending(accessID string) (bool, error)
}

type Service struct {
	Cases   string
	Ledger  Ledger
	Runtime Runtime
}

func (s *Service) List(intentID, kind string) ([]model.Resource, error) {
	if kind != "" && !model.IsResourceKind(kind) {
		return nil, fmt.Errorf("%w: %q", ErrUnknownKind, kind)
	}
	if s.Ledger == nil {
		return nil, fmt.Errorf("资源投影缺少账本读数")
	}
	intents := s.intentsFor(intentID)
	rows := []model.Resource{}

	if s.Cases != "" {
		entries, err := access.List(s.Cases)
		if err != nil {
			return nil, fmt.Errorf("读取项目资源目录失败：%w", err)
		}
		for _, entry := range entries {
			row, err := s.resourceForEntry(entry)
			if err != nil {
				return nil, err
			}
			if kind != "" && row.Kind != kind {
				continue
			}
			if intentID != "" && row.IntentID != intentID {
				continue
			}
			rows = append(rows, row)
		}
	}

	if kind == "" || kind == model.ResourceKindWait {
		for _, in := range intents {
			if row, ok := s.resourceForWait(in); ok {
				rows = append(rows, row)
			}
		}
	}

	if kind == "" || kind == model.ResourceKindAction {
		for _, action := range s.Ledger.Actions(intentID) {
			rows = append(rows, s.resourceForAction(action))
		}
	}

	if kind == "" || kind == model.ResourceKindSession {
		for _, in := range intents {
			if row, ok := s.resourceForSession(in); ok {
				rows = append(rows, row)
			}
		}
	}

	sortResources(rows)
	return rows, nil
}

func (s *Service) Get(id string) (model.Resource, bool, error) {
	kind, ownerID, err := SplitID(id)
	if err != nil {
		return model.Resource{}, false, err
	}
	if s.Ledger == nil {
		return model.Resource{}, false, fmt.Errorf("资源投影缺少账本读数")
	}
	switch kind {
	case model.ResourceKindBrowser, model.ResourceKindMaterial:
		if s.Cases == "" {
			return model.Resource{}, false, nil
		}
		entry, err := access.Get(s.Cases, ownerID)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return model.Resource{}, false, nil
			}
			return model.Resource{}, false, err
		}
		if (kind == model.ResourceKindBrowser) != (entry.Kind == "browser") {
			return model.Resource{}, false, nil
		}
		row, err := s.resourceForEntry(entry)
		return row, err == nil, err
	case model.ResourceKindWait:
		for _, in := range s.Ledger.ListIntents() {
			if in.Wait == nil || in.Wait.Operator == nil || in.Wait.Operator.ID != ownerID {
				continue
			}
			row, ok := s.resourceForWait(in)
			return row, ok, nil
		}
		return model.Resource{}, false, nil
	case model.ResourceKindAction:
		action, ok := s.Ledger.GetAction(ownerID)
		if !ok {
			return model.Resource{}, false, nil
		}
		return s.resourceForAction(action), true, nil
	case model.ResourceKindSession:
		run, ok := s.Ledger.GetRun(ownerID)
		if !ok {
			return model.Resource{}, false, nil
		}
		if run.Purpose != "" {
			return model.Resource{}, false, nil
		}
		return s.resourceForRun(run), true, nil
	}
	return model.Resource{}, false, fmt.Errorf("%w: %q", ErrUnknownKind, kind)
}

func ID(kind, ownerID string) string {
	return kind + ":" + ownerID
}

func SplitID(id string) (kind, ownerID string, err error) {
	kind, ownerID, ok := strings.Cut(id, ":")
	if !ok || !model.IsResourceKind(kind) || ownerID == "" || len(ownerID) > 80 {
		return "", "", fmt.Errorf("%w: %q", ErrInvalidID, id)
	}
	for _, r := range ownerID {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_', r == '-':
		default:
			return "", "", fmt.Errorf("%w: %q", ErrInvalidID, id)
		}
	}
	return kind, ownerID, nil
}

func (s *Service) intentsFor(intentID string) []model.Intent {
	if intentID != "" {
		if in, ok := s.Ledger.GetIntent(intentID); ok {
			return []model.Intent{in}
		}
		return nil
	}
	return s.Ledger.ListIntents()
}

func sortResources(rows []model.Resource) {
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].Kind != rows[j].Kind {
			return rows[i].Kind < rows[j].Kind
		}
		return rows[i].ID < rows[j].ID
	})
}

func boundedDetail(value string) string {
	value = strings.TrimSpace(value)
	value = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, value)
	const limit = 160
	if len([]rune(value)) <= limit {
		return value
	}
	return string([]rune(value)[:limit]) + "…"
}

func number(n int) string { return strconv.Itoa(n) }

func setDetail(detail map[string]string, key, value string) {
	if value = boundedDetail(value); value != "" {
		detail[key] = value
	}
}

func timestamp(explicit *time.Time, fallback time.Time) time.Time {
	if explicit != nil {
		return *explicit
	}
	return fallback
}
