package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/kksty/saker/internal/model"
	_ "modernc.org/sqlite"
)

const (
	relationSourceIndex = "CREATE INDEX IF NOT EXISTS relations_source_cover ON relations(source,target,relation)"
	relationTargetIndex = "CREATE INDEX IF NOT EXISTS relations_target_cover ON relations(target,source,relation)"
)

type sqliteBackend struct{ db *sql.DB }
type sqliteMeta struct {
	Version    int     `json:"version"`
	MessageSeq uint64  `json:"message_seq"`
	Memory     *Memory `json:"memory"`
}

func OpenSQLite(path string) (*Store, error) { return openSQLite(path, false) }

func OpenSQLitePooled(path string) (*Store, error) { return openSQLite(path, true) }

func openSQLite(path string, pooled bool) (*Store, error) {
	info, statErr := os.Stat(path)
	fresh := os.IsNotExist(statErr)
	if statErr != nil && !fresh {
		return nil, statErr
	}
	if !fresh && info.Size() == 0 {
		return nil, fmt.Errorf("empty SQLite ledger: %s", path)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", sqliteURL(path, false))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if pooled {
		db.SetMaxIdleConns(1)
	} else {
		db.SetMaxIdleConns(0)
	}
	fail := func(e error) (*Store, error) { _ = db.Close(); return nil, e }
	if fresh {
		if err = initializeSQLite(db); err != nil {
			return fail(err)
		}
	}
	var format int
	if err = db.QueryRow("PRAGMA user_version").Scan(&format); err != nil || format != 1 {
		return fail(fmt.Errorf("unsupported SQLite ledger format %d: %v", format, err))
	}
	s := &Store{path: path, sqlite: &sqliteBackend{db: db}}
	if err = s.loadSQLite(); err != nil {
		return fail(err)
	}
	return s, nil
}

func initializeSQLite(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, stmt := range []string{
		`CREATE TABLE meta (id INTEGER PRIMARY KEY CHECK(id=1), payload BLOB NOT NULL)`,
		`CREATE TABLE objects (kind TEXT NOT NULL,id TEXT NOT NULL,position INTEGER NOT NULL,version INTEGER NOT NULL,seq INTEGER NOT NULL,payload BLOB NOT NULL,PRIMARY KEY(kind,id))`,
		`CREATE INDEX objects_order ON objects(kind,position,id)`,
		`CREATE TABLE versions (seq INTEGER PRIMARY KEY,kind TEXT NOT NULL,id TEXT NOT NULL,version INTEGER NOT NULL,payload BLOB NOT NULL)`,
		`CREATE INDEX versions_object ON versions(kind,id,seq)`,
		`CREATE VIRTUAL TABLE fact_search USING fts5(id UNINDEXED,title,summary,doc,tokenize='trigram')`,
		`CREATE TABLE vectors (seq INTEGER PRIMARY KEY AUTOINCREMENT,model TEXT NOT NULL,hash TEXT NOT NULL,vector BLOB NOT NULL,UNIQUE(model,hash))`,
		`CREATE TABLE relations (owner TEXT NOT NULL,source TEXT NOT NULL,target TEXT NOT NULL,relation TEXT NOT NULL,PRIMARY KEY(owner,source,target,relation))`,
		relationSourceIndex, relationTargetIndex,
		`PRAGMA user_version=1`,
	} {
		if _, err = tx.Exec(stmt); err != nil {
			return err
		}
	}
	mem := &Memory{Epoch: NewID("ledger"), Checkpoints: map[string]Checkpoint{}}
	mem.ContentHash = contentHash(nil)
	raw, err := json.Marshal(sqliteMeta{schemaVersion, 0, mem})
	if err != nil {
		return err
	}
	if _, err := tx.Exec("INSERT INTO meta VALUES(1,?)", raw); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) loadSQLite() error {
	db, err := readSQLiteDB(s.sqlite.db)
	if err != nil {
		return err
	}
	s.db = db
	s.readEpoch = db.Memory.Epoch
	s.readCacheMu.Lock()
	s.readCache, s.readCacheOrder, s.readCacheBytes = nil, nil, 0
	s.readCacheMu.Unlock()
	s.initRecords()
	if err := s.validateMemory(); err != nil {
		return err
	}
	s.committedMeta = sqliteMeta{db.Version, db.MessageSeq, db.Memory}
	return nil
}

func readSQLiteDB(sqlDB *sql.DB) (DB, error) {
	tx, err := sqlDB.Begin()
	if err != nil {
		return DB{}, err
	}
	defer tx.Rollback()
	var raw []byte
	if err := tx.QueryRow("SELECT payload FROM meta WHERE id=1").Scan(&raw); err != nil {
		return DB{}, err
	}
	var meta sqliteMeta
	if err := json.Unmarshal(raw, &meta); err != nil {
		return DB{}, err
	}
	if meta.Version < schemaMinReadable || meta.Version > schemaVersion || meta.Memory == nil {
		return DB{}, fmt.Errorf("unsupported ledger schema %d (expected %d-%d; use a new data directory; migration is not supported)", meta.Version, schemaMinReadable, schemaVersion)
	}
	db := DB{Version: meta.Version, MessageSeq: meta.MessageSeq, Memory: meta.Memory}
	rows, err := tx.Query("SELECT kind,payload FROM objects ORDER BY kind,position,id")
	if err != nil {
		return DB{}, err
	}
	for rows.Next() {
		var kind string
		var value []byte
		if err = rows.Scan(&kind, &value); err != nil {
			break
		}
		if err = appendRow(&db, kind, value); err != nil {
			break
		}
	}
	rowErr := rows.Err()
	_ = rows.Close()
	if err != nil {
		return DB{}, err
	}
	if rowErr != nil {
		return DB{}, rowErr
	}
	rows, err = tx.Query("SELECT payload FROM versions ORDER BY seq")
	if err != nil {
		return DB{}, err
	}
	for rows.Next() {
		var value []byte
		if err = rows.Scan(&value); err != nil {
			break
		}
		var c Change
		if err = json.Unmarshal(value, &c); err != nil {
			break
		}
		db.Memory.History = append(db.Memory.History, c)
	}
	rowErr = rows.Err()
	_ = rows.Close()
	if err != nil {
		return DB{}, err
	}
	if rowErr != nil {
		return DB{}, rowErr
	}
	if err := tx.Commit(); err != nil {
		return DB{}, err
	}
	return db, nil
}

func ReadSnapshot(path string) (DB, error) {
	info, err := os.Stat(path)
	if err != nil {
		return DB{}, err
	}
	if info.IsDir() || info.Size() == 0 {
		return DB{}, fmt.Errorf("empty SQLite ledger: %s", path)
	}
	db, err := sql.Open("sqlite", sqliteURL(path, true))
	if err != nil {
		return DB{}, err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	var format int
	if err := db.QueryRow("PRAGMA user_version").Scan(&format); err != nil {
		return DB{}, err
	}
	if format != 1 {
		return DB{}, fmt.Errorf("unsupported SQLite ledger format %d", format)
	}
	snap, err := readSQLiteDB(db)
	if err != nil {
		return DB{}, err
	}
	probe := &Store{db: snap}
	probe.initRecords()
	if err := probe.validateMemory(); err != nil {
		return DB{}, err
	}
	return snap, nil
}

func (s *Store) BackupTo(path string) error {
	if s == nil || s.sqlite == nil {
		return fmt.Errorf("ledger is not open")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if _, err := s.sqlite.db.Exec("VACUUM INTO ?", path); err != nil {
		return fmt.Errorf("snapshot ledger: %w", err)
	}
	return os.Chmod(path, 0600)
}

func sqliteURL(path string, readOnly bool) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	p := filepath.ToSlash(abs)
	if filepath.VolumeName(abs) != "" {
		p = "/" + p
	}
	u := url.URL{Scheme: "file", Path: p}
	params := url.Values{}
	params.Add("_pragma", "busy_timeout(5000)")
	if readOnly {
		params.Set("mode", "ro")
	} else {
		params.Add("_pragma", "journal_mode(WAL)")
		params.Add("_pragma", "synchronous(FULL)")
	}
	u.RawQuery = params.Encode()
	return u.String()
}

func (s *Store) flushSQLite(kinds ...string) (err error) {
	if s.records == nil {
		s.initRecords()
	}
	previousRev := s.committedRev
	defer func() {
		if err != nil {
			s.rev = previousRev
			if restoreErr := s.restoreCommittedRows(); restoreErr != nil {
				err = fmt.Errorf("%w; restore committed ledger: %v", err, restoreErr)
			}
		}
	}()
	memory, next, changes := s.prepareMemory(kinds...)
	tx, err := s.sqlite.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, c := range changes {
		key := recordKey(c.Kind, c.ID)
		if c.Operation == "delete" {
			if err = updateSQLiteIndexes(tx, c.Kind, c.ID, s.records[key], record{}, c.Operation); err != nil {
				return err
			}
		}
		if err = writeSQLiteRow(tx, c); err != nil {
			return err
		}
		if c.Operation == "move" || c.Operation == "delete" {
			continue
		}
		row := next[key]
		if c.Operation == "baseline" && row.version != c.Version {
			row = s.records[key]
		}
		if err = updateSQLiteIndexes(tx, c.Kind, c.ID, s.records[key], row, c.Operation); err != nil {
			return err
		}
	}
	mem := *memory
	mem.History = nil
	raw, err := json.Marshal(sqliteMeta{s.db.Version, s.db.MessageSeq, &mem})
	if err != nil {
		return err
	}
	if _, err = tx.Exec("UPDATE meta SET payload=? WHERE id=1", raw); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	s.db.Memory = memory
	for _, r := range next {
		s.putRecord(r)
	}
	for _, c := range changes {
		if c.Operation == "delete" {
			key := recordKey(c.Kind, c.ID)
			delete(s.records, key)
			delete(s.recordKinds[c.Kind], key)
		}
	}
	s.committedRev = s.rev
	s.committedMeta = sqliteMeta{s.db.Version, s.db.MessageSeq, memory}
	return nil
}

func (s *Store) restoreCommittedRows() error {
	meta := s.committedMeta
	db := DB{Version: meta.Version, MessageSeq: meta.MessageSeq, Memory: meta.Memory}
	rows := make([]record, 0, len(s.records))
	for _, row := range s.records {
		rows = append(rows, row)
	}
	sort.Slice(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if a.kind != b.kind {
			return a.kind < b.kind
		}
		if a.position != b.position {
			return a.position < b.position
		}
		return a.id < b.id
	})
	for _, row := range rows {
		if err := appendRow(&db, row.kind, row.raw); err != nil {
			return err
		}
	}
	s.db = db
	return nil
}

func writeSQLiteRow(tx *sql.Tx, c Change) error {
	switch c.Operation {
	case "move":
		_, err := tx.Exec("UPDATE objects SET position=? WHERE kind=? AND id=?", c.Position, c.Kind, c.ID)
		return err
	case "delete":
		if _, err := tx.Exec("DELETE FROM objects WHERE kind=? AND id=?", c.Kind, c.ID); err != nil {
			return err
		}
	default:
		if _, err := tx.Exec(`INSERT INTO objects VALUES(?,?,?,?,?,?) ON CONFLICT(kind,id) DO UPDATE SET position=excluded.position,version=excluded.version,seq=excluded.seq,payload=excluded.payload`, c.Kind, c.ID, c.Position, c.Version, c.Seq, []byte(c.Value)); err != nil {
			return err
		}
	}
	if historyKind(c.Kind) {
		raw, err := json.Marshal(c)
		if err != nil {
			return err
		}
		_, err = tx.Exec("INSERT INTO versions VALUES(?,?,?,?,?)", c.Seq, c.Kind, c.ID, c.Version, raw)
		return err
	}
	return nil
}

func updateSQLiteIndexes(tx *sql.Tx, kind, id string, old, next record, operation string) error {
	rebuild := operation == "rebuild" || operation == "baseline"
	remove := operation == "delete"
	owner := recordKey(kind, id)
	var edges []Relation
	switch kind {
	case "fact":
		a, existed := old.value.(model.Fact)
		b, _ := next.value.(model.Fact)
		if remove || rebuild || !existed || a.Title != b.Title || a.Summary != b.Summary || a.Doc != b.Doc {
			if err := updateFactSearch(tx, id, b, remove); err != nil {
				return err
			}
		}
		if !rebuild && !remove && existed && a.IntentID == b.IntentID && slices.Equal(a.EvidenceIDs, b.EvidenceIDs) &&
			a.PremisesRecorded == b.PremisesRecorded && model.SamePremises(a.Premises, b.Premises) {
			return nil
		}
		if b.IntentID != "" {
			edges = append(edges, Relation{"intent:" + b.IntentID, owner, "produces"})
		}
		for _, id := range b.EvidenceIDs {
			edges = append(edges, Relation{owner, "evidence:" + id, "evidence"})
		}
		if b.PremisesRecorded {
			for _, p := range b.Premises {
				edges = append(edges, Relation{"fact:" + p.FactID, owner, "premise"})
			}
		}
	case "intent":
		in, _ := next.value.(model.Intent)
		for _, id := range in.FromFactIDs {
			edges = append(edges, Relation{"fact:" + id, owner, "premise"})
		}
		for _, id := range in.ContextFactIDs {
			edges = append(edges, Relation{"fact:" + id, owner, "reference"})
		}
		for _, id := range in.PinnedFactIDs {
			edges = append(edges, Relation{"fact:" + id, owner, "pin"})
		}
	case "goal":
		a, existed := old.value.(model.Goal)
		b, _ := next.value.(model.Goal)
		if !rebuild && !remove && existed && slices.Equal(a.From, b.From) {
			return nil
		}
		for _, id := range b.From {
			edges = append(edges, Relation{"fact:" + id, owner, "supports"})
		}
	default:
		return nil
	}
	if operation != "rebuild" {
		if _, err := tx.Exec("DELETE FROM relations WHERE owner=?", owner); err != nil {
			return err
		}
	}
	for _, edge := range edges {
		if _, err := tx.Exec("INSERT OR IGNORE INTO relations VALUES(?,?,?,?)", owner, edge.Source, edge.Target, edge.Kind); err != nil {
			return err
		}
	}
	return nil
}

func updateFactSearch(tx *sql.Tx, id string, f model.Fact, remove bool) error {
	var rowID int64
	if err := tx.QueryRow("SELECT rowid FROM objects WHERE kind='fact' AND id=?", id).Scan(&rowID); err != nil {
		return err
	}
	if _, err := tx.Exec("DELETE FROM fact_search WHERE rowid=?", rowID); err != nil {
		return err
	}
	if remove {
		return nil
	}
	_, err := tx.Exec("INSERT INTO fact_search(rowid,id,title,summary,doc) VALUES(?,?,?,?,?)", rowID, f.ID, f.Title, f.Summary, f.Doc)
	return err
}

func (s *Store) Close() error {
	if s.sqlite != nil {
		return s.sqlite.db.Close()
	}
	return nil
}

func (s *Store) FullTextCandidates(q string) (map[string]float64, bool, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.fullTextCandidates(q, true)
}
func (s *Store) fullTextCandidates(q string, ranked bool) (map[string]float64, bool, error) {
	if s.sqlite == nil {
		return nil, false, nil
	}
	terms := strings.Fields(q)
	quoted := []string{}
	for _, t := range terms {
		if len([]rune(t)) < 3 {
			return nil, false, nil
		}
		quoted = append(quoted, "\""+strings.ReplaceAll(t, "\"", "\"\"")+"\"")
	}
	if len(quoted) == 0 {
		return nil, false, nil
	}
	query := "SELECT id,0 FROM fact_search WHERE fact_search MATCH ?"
	if ranked {
		query = "SELECT id,bm25(fact_search,0,8,3,1) FROM fact_search WHERE fact_search MATCH ?"
	}
	rows, err := s.sqlite.db.Query(query, strings.Join(quoted, " AND "))
	if err != nil {
		return nil, true, err
	}
	defer rows.Close()
	out := map[string]float64{}
	for rows.Next() {
		var id string
		var score float64
		if err = rows.Scan(&id, &score); err != nil {
			return nil, true, err
		}
		out[id] = score
	}
	return out, true, rows.Err()
}
