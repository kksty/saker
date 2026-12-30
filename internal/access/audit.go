package access

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const auditFile = "audit.jsonl"

type AuditRecord struct {
	At             time.Time `json:"at"`
	Event          string    `json:"event"`
	UseID          string    `json:"use_id,omitempty"`
	AccessID       string    `json:"access_id"`
	MaterialSHA256 string    `json:"material_sha256,omitempty"`
	ParticipantID  string    `json:"participant_id,omitempty"`
	RunID          string    `json:"run_id,omitempty"`
	IntentID       string    `json:"intent_id,omitempty"`
	Generation     int       `json:"generation,omitempty"`
	TargetOrigin   string    `json:"target_origin,omitempty"`
	TargetPath     string    `json:"target_path,omitempty"`
	Sharing        string    `json:"sharing,omitempty"`
	Purpose        string    `json:"purpose,omitempty"`
	Reason         string    `json:"reason,omitempty"`
	DeletedBy      string    `json:"deleted_by,omitempty"`
}

func AuditPath(cases string) string {
	return filepath.Join(root(cases), auditFile)
}

var auditMu sync.Mutex

func AppendAudit(cases string, record AuditRecord) error {
	if record.At.IsZero() {
		record.At = time.Now()
	}
	line, err := json.Marshal(record)
	if err != nil {
		return err
	}
	line = append(line, '\n')
	dir := root(cases)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	auditMu.Lock()
	defer auditMu.Unlock()
	f, err := os.OpenFile(AuditPath(cases), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		return err
	}
	if _, err := f.Write(line); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func ReadAudit(cases string) ([]AuditRecord, error) {
	auditMu.Lock()
	defer auditMu.Unlock()
	raw, err := os.ReadFile(AuditPath(cases))
	if os.IsNotExist(err) {
		return []AuditRecord{}, nil
	}
	if err != nil {
		return nil, err
	}
	rows := []AuditRecord{}
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var record AuditRecord
		if err := json.Unmarshal(line, &record); err != nil {
			return nil, fmt.Errorf("凭据取用审计记录损坏：%w", err)
		}
		rows = append(rows, record)
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return rows, nil
}
