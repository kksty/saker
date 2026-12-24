package api

import (
	"encoding/json"
	"os"
	"path"
	"path/filepath"
	"strconv"

	"github.com/kksty/saker/internal/retrieval"
	"github.com/kksty/saker/internal/store"
)

const (
	focusFile = ".saker/focus.json"
	focusDir  = ".saker/focus"

	focusMaxPages = 16
)

type focusManifest struct {
	IntentID      string                  `json:"intent_id"`
	Snapshot      *store.ReadVersion      `json:"snapshot,omitempty"`
	Hot           int                     `json:"hot"`
	Warm          int                     `json:"warm"`
	Cold          int                     `json:"cold"`
	Indexed       int                     `json:"indexed"`
	Pages         []string                `json:"pages"`
	Truncated     bool                    `json:"truncated"`
	Omitted       int                     `json:"omitted"`
	IndexQuery    string                  `json:"index_query"`
	HotQuery      string                  `json:"hot_query"`
	WarmQuery     string                  `json:"warm_query"`
	ColdQuery     string                  `json:"cold_query"`
	FactQuery     string                  `json:"fact_query"`
	Premises      string                  `json:"premises"`
	PremisesQuery string                  `json:"premises_query"`
	Experience    string                  `json:"experience_query"`
	ReasonCounts  map[string]int          `json:"reason_counts"`
	Contract      retrieval.FocusContract `json:"contract"`
}

type focusPageFile struct {
	IntentID string                `json:"intent_id"`
	Page     int                   `json:"page"`
	Snapshot *store.ReadVersion    `json:"snapshot,omitempty"`
	Facts    []retrieval.FocusFact `json:"facts"`
}

func writeFocus(workDir string, db store.DB, intentID string) bool {
	return writeFocusFiles(workDir, db, intentID) == nil
}

func writeFocusFiles(workDir string, db store.DB, intentID string) error {
	return writeFocusFilesAt(workDir, "", db, intentID)
}

func writeFocusFilesAt(workDir, prefix string, db store.DB, intentID string) error {
	items, err := retrieval.FocusItems(db, intentID, focusVersions(db))
	if err != nil {
		return err
	}
	redactFocusProse(items)
	snapshot := focusSnapshot(db)
	dir := filepath.Join(workDir, filepath.FromSlash(focusDir))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(workDir, filepath.FromSlash(focusFile))); err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := pruneStalePages(dir, "page-*.json*", nil); err != nil {
		return err
	}

	manifest := focusManifest{
		IntentID:      intentID,
		Snapshot:      snapshot,
		Pages:         []string{},
		IndexQuery:    retrieval.FocusLayerQuery(intentID, "focus"),
		HotQuery:      retrieval.FocusLayerQuery(intentID, retrieval.FocusHot),
		WarmQuery:     retrieval.FocusLayerQuery(intentID, retrieval.FocusWarm),
		ColdQuery:     retrieval.FocusLayerQuery(intentID, retrieval.FocusCold),
		FactQuery:     "/api/facts?intent=" + intentID,
		Premises:      path.Join(prefix, ".saker/context.json"),
		PremisesQuery: retrieval.FocusPremisesQuery(intentID),
		Experience:    "/api/experience?intent=" + intentID + "&projection=index",
		ReasonCounts:  retrieval.FocusReasonCounts(items),
		Contract:      retrieval.FocusContractValue(),
	}
	paged := make([]retrieval.FocusFact, 0, len(items))
	for _, item := range items {
		switch item.Temperature {
		case retrieval.FocusHot:
			manifest.Hot++
		case retrieval.FocusWarm:
			manifest.Warm++
		default:
			manifest.Cold++
			continue
		}
		paged = append(paged, item)
	}
	batch := make([]retrieval.FocusFact, 0, 64)
	used := 0
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		page := focusPageFile{
			IntentID: intentID,
			Page:     len(manifest.Pages) + 1,
			Snapshot: snapshot,
			Facts:    batch,
		}
		name := "page-" + strconv.Itoa(page.Page) + ".json"
		if err := writeJSONFileAtomic(filepath.Join(dir, name), page); err != nil {
			return err
		}
		manifest.Pages = append(manifest.Pages, path.Join(prefix, focusDir, name))
		manifest.Indexed += len(batch)
		batch = make([]retrieval.FocusFact, 0, 64)
		used = 0
		return nil
	}
	for _, item := range paged {
		raw, err := json.Marshal(item)
		if err != nil {
			return err
		}
		if len(batch) > 0 && used+len(raw) > retrieval.FocusPageBytes {
			if len(manifest.Pages) >= focusMaxPages {
				manifest.Truncated = true
				manifest.Omitted = len(paged) - manifest.Indexed
				batch = nil
				break
			}
			if err := flush(); err != nil {
				return err
			}
		}
		batch = append(batch, item)
		used += len(raw)
	}
	if len(batch) > 0 {
		if len(manifest.Pages) >= focusMaxPages {
			manifest.Truncated = true
			manifest.Omitted = len(paged) - manifest.Indexed
		} else if err := flush(); err != nil {
			return err
		}
	}
	return writeJSONFileAtomic(filepath.Join(workDir, filepath.FromSlash(focusFile)), manifest)
}

func focusSnapshot(db store.DB) *store.ReadVersion {
	if db.Memory == nil {
		return nil
	}
	return &store.ReadVersion{Epoch: db.Memory.Epoch, Seq: db.Memory.Seq}
}

func focusVersions(db store.DB) map[string]uint64 {
	out := map[string]uint64{}
	if db.Memory == nil {
		return out
	}
	for _, c := range db.Memory.History {
		if c.Kind != "fact" || c.Operation == "move" {
			continue
		}
		if c.Operation == "delete" {
			delete(out, c.ID)
			continue
		}
		out[c.ID] = c.Version
	}
	return out
}

func pruneStalePages(dir, pattern string, keep map[string]bool) error {
	matches, err := filepath.Glob(filepath.Join(dir, pattern))
	if err != nil {
		return err
	}
	for _, path := range matches {
		if keep[filepath.Base(path)] {
			continue
		}
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

func writeJSONFileAtomic(target string, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(target), ".input-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(raw)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), target)
}
