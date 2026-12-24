package host

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const recordRel = "host/local.json"

type Record struct {
	Version   int       `json:"version"`
	Endpoint  string    `json:"endpoint"`
	PID       int       `json:"pid"`
	NodePID   int       `json:"node_pid,omitempty"`
	NodeBin   string    `json:"node_bin,omitempty"`
	Agent     string    `json:"agent,omitempty"`
	DB        string    `json:"db,omitempty"`
	Dir       string    `json:"dir,omitempty"`
	Bin       string    `json:"bin,omitempty"`
	StartedAt time.Time `json:"started_at"`
	Restarts  int       `json:"restarts,omitempty"`
}

func recordPath(dataDir string) string { return filepath.Join(dataDir, recordRel) }

func ReadRecord(dataDir string) (rec Record, found bool, err error) {
	if strings.TrimSpace(dataDir) == "" {
		return Record{}, false, nil
	}
	data, readErr := os.ReadFile(recordPath(dataDir))
	if errors.Is(readErr, fs.ErrNotExist) {
		return Record{}, false, nil
	}
	if readErr != nil {
		return Record{}, false, fmt.Errorf("读宿主记录：%w", readErr)
	}
	if jsonErr := json.Unmarshal(data, &rec); jsonErr != nil {
		return Record{}, false, fmt.Errorf("宿主记录 %s 不是合法 JSON：%w", recordPath(dataDir), jsonErr)
	}
	if !IsLoopbackEndpoint(rec.Endpoint) {
		return Record{}, false, fmt.Errorf("宿主记录 endpoint %q 不是 loopback，已忽略", rec.Endpoint)
	}
	return rec, true, nil
}

func WriteRecord(dataDir string, rec Record) error {
	if strings.TrimSpace(dataDir) == "" {
		return nil
	}
	if rec.Version == 0 {
		rec.Version = 1
	}
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	path := recordPath(dataDir)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("建宿主记录目录：%w", err)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func RemoveRecord(dataDir string) error {
	if strings.TrimSpace(dataDir) == "" {
		return nil
	}
	if err := os.Remove(recordPath(dataDir)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func (h *Host) writeRecord() {
	if !h.cfg.Persist {
		return
	}
	h.mu.Lock()
	rec := Record{
		Version:   2,
		Endpoint:  h.addr,
		PID:       h.cmdPIDLocked(),
		Agent:     h.agent,
		NodeBin:   h.cfg.NodeBin,
		DB:        h.db,
		Dir:       h.cfg.Dir,
		Bin:       h.cfg.Bin,
		StartedAt: h.started,
		Restarts:  h.restarts,
	}
	if h.cmd != nil {
		rec.NodePID = h.cmd.nodePID
	}
	h.mu.Unlock()
	if err := WriteRecord(h.cfg.Dir, rec); err != nil {
		h.cfg.Logf("host_event=record_error err=%q", err.Error())
	}
}

func (h *Host) removeRecord() {
	if !h.cfg.Persist {
		return
	}
	if err := RemoveRecord(h.cfg.Dir); err != nil {
		h.cfg.Logf("host_event=record_error err=%q", err.Error())
	}
}

func IsLoopbackEndpoint(endpoint string) bool {
	endpoint = strings.TrimSpace(endpoint)
	if endpoint == "" {
		return false
	}
	u, err := url.Parse(endpoint)
	if err != nil {
		return false
	}
	host := strings.TrimSpace(u.Hostname())
	if host == "" {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
