package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

type immutableMeta struct {
	Version    int           `json:"version"`
	MessageSeq uint64        `json:"message_seq"`
	Memory     *store.Memory `json:"memory"`
}

func readLedgerImmutable(path string) (store.DB, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return store.DB{}, err
	}
	db, err := sql.Open("sqlite", immutableDSN(abs))
	if err != nil {
		return store.DB{}, err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)

	var raw []byte
	if err := db.QueryRow("SELECT payload FROM meta WHERE id=1").Scan(&raw); err != nil {
		return store.DB{}, fmt.Errorf("读取账本 meta：%w", err)
	}
	var meta immutableMeta
	if err := json.Unmarshal(raw, &meta); err != nil {
		return store.DB{}, fmt.Errorf("解析账本 meta：%w", err)
	}
	if meta.Version != store.CurrentSchemaVersion() {
		return store.DB{}, fmt.Errorf("不支持的账本 schema %d（当前 %d；不做迁移，请用匹配版本的工具读取）", meta.Version, store.CurrentSchemaVersion())
	}
	if meta.Memory == nil {
		return store.DB{}, fmt.Errorf("账本 meta 缺少 memory 控制状态")
	}
	out := store.DB{Version: meta.Version, MessageSeq: meta.MessageSeq, Memory: meta.Memory}

	rows, err := db.Query("SELECT kind,payload FROM objects ORDER BY kind,position,id")
	if err != nil {
		return store.DB{}, fmt.Errorf("读取账本对象：%w", err)
	}
	for rows.Next() {
		var kind string
		var payload []byte
		if err := rows.Scan(&kind, &payload); err != nil {
			_ = rows.Close()
			return store.DB{}, err
		}
		if err := appendImmutableRow(&out, kind, payload); err != nil {
			_ = rows.Close()
			return store.DB{}, err
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return store.DB{}, err
	}
	_ = rows.Close()

	rows, err = db.Query("SELECT payload FROM versions ORDER BY seq")
	if err != nil {
		return store.DB{}, fmt.Errorf("读取账本版本历史：%w", err)
	}
	for rows.Next() {
		var payload []byte
		if err := rows.Scan(&payload); err != nil {
			_ = rows.Close()
			return store.DB{}, err
		}
		var c store.Change
		if err := json.Unmarshal(payload, &c); err != nil {
			_ = rows.Close()
			return store.DB{}, fmt.Errorf("解析账本版本历史：%w", err)
		}
		out.Memory.History = append(out.Memory.History, c)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return store.DB{}, err
	}
	_ = rows.Close()
	return out, nil
}

func appendImmutableRow(db *store.DB, kind string, raw []byte) error {
	switch kind {
	case "notebook":
		var v model.Notebook
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		db.Notebooks = append(db.Notebooks, v)
	case "instruction":
		var v model.Instruction
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		db.Instructions = append(db.Instructions, v)
	case "fact":
		var v model.Fact
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		db.Facts = append(db.Facts, v)
	case "intent":
		var v model.Intent
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		db.Intents = append(db.Intents, v)
	case "run":
		var v model.Run
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		db.Runs = append(db.Runs, v)
	case "message":
		var v model.Message
		if err := json.Unmarshal(raw, &v); err != nil {
			return err
		}
		db.Messages = append(db.Messages, v)
	case "evidence", "goal", "review", "playbook", "operator_request", "route", "action":
		return nil
	default:
		return fmt.Errorf("未知的账本对象类型 %q：本工具不支持该 schema", kind)
	}
	return nil
}

func immutableDSN(path string) string {
	p := filepath.ToSlash(path)
	if filepath.VolumeName(path) != "" {
		p = "/" + p
	}
	u := url.URL{Scheme: "file", Path: p}
	q := url.Values{}
	q.Set("mode", "ro")
	q.Set("immutable", "1")
	q.Add("_pragma", "busy_timeout(5000)")
	u.RawQuery = q.Encode()
	return u.String()
}

func ledgerNeedsCopy(ledgerPath string) bool {
	info, err := os.Stat(ledgerPath + "-wal")
	return err == nil && info.Size() > 0
}
