package pocs

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
)

type ImportResult struct {
	Imported int      `json:"imported"`
	Updated  int      `json:"updated"`
	Skipped  int      `json:"skipped"`
	IDs      []string `json:"ids,omitempty"`
	Errors   []string `json:"errors,omitempty"`
}

func (s *Store) catalogPath() string { return filepath.Clean(s.Dir) + "-catalog.json" }

func (s *Store) readCatalog() (map[string]Poc, error) {
	rows := make(map[string]Poc)
	body, err := os.ReadFile(s.catalogPath())
	if errors.Is(err, os.ErrNotExist) {
		return rows, nil
	}
	if err != nil {
		return nil, fmt.Errorf("读取 PoC 目录索引：%w", err)
	}
	if err := json.Unmarshal(body, &rows); err != nil {
		return nil, fmt.Errorf("解析 PoC 目录索引：%w", err)
	}
	if rows == nil {
		return nil, errors.New("PoC 目录索引需要 JSON 对象")
	}
	return rows, nil
}

func (s *Store) Catalog() ([]Poc, error) {
	s.importMu.Lock()
	records, err := s.readCatalog()
	s.importMu.Unlock()
	if err != nil {
		return nil, err
	}
	rows := s.List()
	for _, row := range records {
		row.MetadataOnly = true
		rows = append(rows, row)
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].ID == rows[j].ID {
			return !rows[i].MetadataOnly && rows[j].MetadataOnly
		}
		return rows[i].ID < rows[j].ID
	})
	return rows, nil
}

type catalogImport struct {
	result ImportResult
	rows   map[string]Poc
}

func (batch *catalogImport) skip(source string, err error) {
	batch.result.Skipped++
	batch.result.Errors = append(batch.result.Errors, source+"："+err.Error())
}

var templateID = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*$`)

func (batch *catalogImport) add(source string, r io.Reader) {
	if !isYAML(source) {
		batch.skip(source, errors.New("请选择 .yaml 或 .yml 文件"))
		return
	}
	row, err := parseMetadata(filepath.Base(source), r)
	if err != nil {
		batch.skip(source, err)
		return
	}
	switch {
	case row.ID == "":
		err = errors.New("缺少 id 字段")
	case !templateID.MatchString(row.ID):
		err = errors.New("id 含非法字符")
	case row.Name == "":
		err = errors.New("缺少 info.name 字段")
	}
	if err != nil {
		batch.skip(source, err)
		return
	}
	if _, exists := batch.rows[row.ID]; exists {
		batch.skip(source, fmt.Errorf("本次导入已有 ID %q", row.ID))
		return
	}
	batch.rows[row.ID] = row
	batch.result.IDs = append(batch.result.IDs, row.ID)
}

func (s *Store) Import(path string) (ImportResult, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return ImportResult{}, err
	}
	batch := catalogImport{rows: make(map[string]Poc)}
	if !info.IsDir() {
		batch.addFile(path, filepath.Base(path), info.Mode())
		return s.saveImport(batch)
	}
	err = filepath.WalkDir(path, func(file string, entry os.DirEntry, walkErr error) error {
		rel, err := filepath.Rel(path, file)
		if err != nil {
			return err
		}
		if walkErr != nil {
			if rel == "." {
				return walkErr
			}
			batch.skip(rel, walkErr)
		} else if !entry.IsDir() && isYAML(entry.Name()) {
			batch.addFile(file, rel, entry.Type())
		}
		return nil
	})
	if err != nil {
		return ImportResult{}, err
	}
	return s.saveImport(batch)
}

func (batch *catalogImport) addFile(path, source string, mode os.FileMode) {
	if !mode.IsRegular() {
		batch.skip(source, errors.New("需要普通文件"))
		return
	}
	f, err := os.Open(path)
	if err != nil {
		batch.skip(source, err)
		return
	}
	defer f.Close()
	batch.add(source, f)
}

func (s *Store) saveImport(batch catalogImport) (ImportResult, error) {
	if s == nil || s.Dir == "" {
		return ImportResult{}, errors.New("PoC 库未配置")
	}
	if len(batch.rows) == 0 {
		return batch.result, nil
	}
	s.importMu.Lock()
	defer s.importMu.Unlock()
	records, err := s.readCatalog()
	if err != nil {
		return ImportResult{}, err
	}
	for id, row := range batch.rows {
		if _, exists := records[id]; exists {
			batch.result.Updated++
		}
		records[id] = row
	}
	if err := writeCatalog(s.catalogPath(), records); err != nil {
		return ImportResult{}, err
	}
	batch.result.Imported = len(batch.rows)
	return batch.result, nil
}

func writeCatalog(path string, rows map[string]Poc) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".pocs-catalog-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	writeErr := json.NewEncoder(f).Encode(rows)
	if err := f.Close(); writeErr != nil || err != nil {
		return errors.Join(writeErr, err)
	}
	return os.Rename(f.Name(), path)
}
