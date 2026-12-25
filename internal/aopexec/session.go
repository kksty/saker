package aopexec

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const markerFile = ".saker/aop-session.json"
const bindingFile = ".saker/session-binding.json"

type marker struct {
	Node    string `json:"node,omitempty"`
	URL     string `json:"url"`
	Agent   string `json:"agent,omitempty"`
	Session string `json:"session"`
	Turn    string `json:"turn,omitempty"`
	Cursor  string `json:"cursor,omitempty"`
}

func markerPath(workDir string) string {
	return filepath.Join(workDir, filepath.FromSlash(markerFile))
}

type SessionInfo struct {
	Node    string
	URL     string
	Agent   string
	Session string
	Turn    string
	Cursor  string
}

type sessionBinding struct {
	RunID   string `json:"run_id"`
	Session string `json:"session,omitempty"`
}

func bindingPath(workDir string) string {
	return filepath.Join(workDir, filepath.FromSlash(bindingFile))
}

func BindSession(workDir, runID, session string) error {
	if workDir == "" || strings.TrimSpace(runID) == "" {
		return errors.New("会话绑定缺少工作目录或 run id")
	}
	path := bindingPath(workDir)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	body, err := json.Marshal(sessionBinding{RunID: strings.TrimSpace(runID), Session: strings.TrimSpace(session)})
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, body, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func ReadSessionBinding(workDir string) (runID, session string, ok bool) {
	if workDir == "" {
		return "", "", false
	}
	body, err := os.ReadFile(bindingPath(workDir))
	if err != nil || len(body) == 0 {
		return "", "", false
	}
	var b sessionBinding
	if json.Unmarshal(body, &b) != nil || strings.TrimSpace(b.RunID) == "" {
		return "", "", false
	}
	return b.RunID, b.Session, true
}

func ReadSessionForRun(workDir, runID string) (SessionInfo, bool) {
	runID = strings.TrimSpace(runID)
	if runID == "" {
		return SessionInfo{}, false
	}
	boundRun, boundSession, ok := ReadSessionBinding(workDir)
	if !ok || boundRun != runID || strings.TrimSpace(boundSession) == "" {
		return SessionInfo{}, false
	}
	info, ok := ReadSession(workDir)
	if !ok || info.Session != boundSession {
		return SessionInfo{}, false
	}
	return info, true
}

func ReadSessionFreshSince(workDir string, since time.Time) (SessionInfo, bool) {
	if _, _, bound := ReadSessionBinding(workDir); bound {
		return SessionInfo{}, false
	}
	info, ok := ReadSession(workDir)
	if !ok {
		return SessionInfo{}, false
	}
	stat, err := os.Stat(markerPath(workDir))
	if err != nil || stat.ModTime().Before(since) {
		return SessionInfo{}, false
	}
	return info, true
}

func ReadSessionForRunLegacy(workDir, runID, sessionID string, since time.Time) (SessionInfo, bool) {
	if _, _, bound := ReadSessionBinding(workDir); bound {
		return ReadSessionForRun(workDir, runID)
	}
	if sessionID = strings.TrimSpace(sessionID); sessionID != "" {
		if info, ok := ReadSession(workDir); ok && info.Session == sessionID {
			return info, true
		}
	}
	if !since.IsZero() {
		return ReadSessionFreshSince(workDir, since)
	}
	return SessionInfo{}, false
}

func MarkerModifiedAt(workDir string) (time.Time, bool) {
	if workDir == "" {
		return time.Time{}, false
	}
	stat, err := os.Stat(markerPath(workDir))
	if err != nil {
		return time.Time{}, false
	}
	return stat.ModTime(), true
}

func ReadSession(workDir string) (SessionInfo, bool) {
	m, ok := readMarker(workDir)
	if !ok {
		return SessionInfo{}, false
	}
	return SessionInfo{Node: m.Node, URL: m.URL, Agent: m.Agent, Session: m.Session, Turn: m.Turn, Cursor: m.Cursor}, true
}

func WriteSession(workDir string, info SessionInfo) error {
	if strings.TrimSpace(info.Session) == "" {
		return errors.New("会话 id 为空")
	}
	return writeMarker(workDir, marker{
		Node: info.Node, URL: info.URL, Agent: info.Agent,
		Session: info.Session, Turn: info.Turn, Cursor: info.Cursor,
	})
}

func readMarker(workDir string) (marker, bool) {
	var m marker
	if workDir == "" {
		return m, false
	}
	data, err := os.ReadFile(markerPath(workDir))
	if err != nil || len(data) == 0 {
		return m, false
	}
	if err := json.Unmarshal(data, &m); err != nil || m.Session == "" {
		return m, false
	}
	return m, true
}

func writeMarker(workDir string, m marker) error {
	if workDir == "" {
		return nil
	}
	path := markerPath(workDir)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func updateMarkerCursor(workDir, cursor string) {
	if workDir == "" || cursor == "" {
		return
	}
	m, ok := readMarker(workDir)
	if !ok {
		return
	}
	m.Cursor = cursor
	_ = writeMarker(workDir, m)
}

func (e *Executor) CanResume(_ string, workDir string) bool {
	m, ok := readMarker(workDir)
	if !ok {
		return false
	}
	if e != nil && strings.TrimSpace(e.BaseURL) != "" &&
		strings.TrimRight(m.URL, "/") != strings.TrimRight(e.BaseURL, "/") {
		return false
	}
	return true
}

func CanResume(workDir string) bool {
	_, ok := readMarker(workDir)
	return ok
}
