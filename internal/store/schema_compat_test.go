package store

import (
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/kksty/saker/internal/model"
)

func rewriteLedgerVersion(t *testing.T, path string, version int) {
	t.Helper()
	db, err := sql.Open("sqlite", sqliteURL(path, false))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var raw []byte
	if err := db.QueryRow("SELECT payload FROM meta WHERE id=1").Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var meta sqliteMeta
	if err := json.Unmarshal(raw, &meta); err != nil {
		t.Fatal(err)
	}
	meta.Version = version
	out, err := json.Marshal(meta)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE meta SET payload=? WHERE id=1", out); err != nil {
		t.Fatal(err)
	}
}

func ledgerVersion(t *testing.T, path string) int {
	t.Helper()
	db, err := sql.Open("sqlite", sqliteURL(path, false))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var raw []byte
	if err := db.QueryRow("SELECT payload FROM meta WHERE id=1").Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var meta sqliteMeta
	if err := json.Unmarshal(raw, &meta); err != nil {
		t.Fatal(err)
	}
	return meta.Version
}

func TestLedgerSchema17IsRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger.sqlite")
	s, err := OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateIntent(model.Intent{Title: "旧项目里的意图"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	rewriteLedgerVersion(t, path, 17)

	if _, err := OpenSQLite(path); err == nil {
		t.Fatal("a schema 17 ledger was accepted")
	} else if !strings.Contains(err.Error(), "unsupported ledger schema 17") {
		t.Fatalf("refusal does not name the schema: %v", err)
	}
}

func TestLedgerFutureSchemaIsRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger.sqlite")
	s, err := OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	future := schemaVersion + 1
	rewriteLedgerVersion(t, path, future)
	if _, err := OpenSQLite(path); err == nil {
		t.Fatalf("a schema %d ledger was accepted", future)
	} else if !strings.Contains(err.Error(), "unsupported ledger schema "+strconv.Itoa(future)) {
		t.Fatalf("refusal does not name the schema: %v", err)
	}
}

func TestLedgerIsWrittenAtTheCurrentSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger.sqlite")
	s, err := OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	in, err := s.CreateIntent(model.Intent{Title: "意图"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if v := ledgerVersion(t, path); v != schemaVersion {
		t.Fatalf("the stamp after writing an intent is %d, want %d", v, schemaVersion)
	}
	reopened, err := OpenSQLite(path)
	if err != nil {
		t.Fatalf("the current-schema ledger does not open: %v", err)
	}
	defer func() { _ = reopened.Close() }()
	if got, ok := reopened.GetIntent(in.ID); !ok || got.Title != "意图" {
		t.Fatalf("the intent did not survive: %+v", got)
	}
}
