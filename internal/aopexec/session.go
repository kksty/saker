package aopexec

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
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
	RunID       string `json:"run_id"`
	Session     string `json:"session,omitempty"`
	PendingTurn string `json:"pending_turn,omitempty"`
}

func bindingPath(workDir string) string {
	return filepath.Join(workDir, filepath.FromSlash(bindingFile))
}

func BindSession(workDir, runID, session string) error {
	if workDir == "" || strings.TrimSpace(runID) == "" {
		return errors.New("会话绑定缺少工作目录或 run id")
	}
	binding := sessionBinding{RunID: strings.TrimSpace(runID), Session: strings.TrimSpace(session)}
	if previous, ok := readSessionBinding(workDir); ok && previous.RunID == binding.RunID {
		binding.PendingTurn = previous.PendingTurn
	}
	return writeSessionBinding(workDir, binding)
}

func BindSessionForStart(workDir, runID, session string) error {
	if workDir == "" || strings.TrimSpace(runID) == "" {
		return errors.New("会话绑定缺少工作目录或 run id")
	}
	binding := sessionBinding{RunID: strings.TrimSpace(runID), Session: strings.TrimSpace(session)}
	if binding.Session != "" {
		if marker, ok := readMarker(workDir); ok && marker.Session == binding.Session {
			binding.PendingTurn = marker.Turn
		}
	}
	return writeSessionBinding(workDir, binding)
}

func writeSessionBinding(workDir string, binding sessionBinding) error {
	path := bindingPath(workDir)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	body, err := json.Marshal(binding)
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
	b, ok := readSessionBinding(workDir)
	if !ok {
		return "", "", false
	}
	return b.RunID, b.Session, true
}

func readSessionBinding(workDir string) (sessionBinding, bool) {
	if workDir == "" {
		return sessionBinding{}, false
	}
	body, err := os.ReadFile(bindingPath(workDir))
	if err != nil || len(body) == 0 {
		return sessionBinding{}, false
	}
	var b sessionBinding
	if json.Unmarshal(body, &b) != nil || strings.TrimSpace(b.RunID) == "" {
		return sessionBinding{}, false
	}
	b.RunID = strings.TrimSpace(b.RunID)
	b.Session = strings.TrimSpace(b.Session)
	return b, true
}

func ReadSessionForRun(workDir, runID string) (SessionInfo, bool) {
	runID = strings.TrimSpace(runID)
	if runID == "" {
		return SessionInfo{}, false
	}
	binding, ok := readSessionBinding(workDir)
	if !ok || binding.RunID != runID || strings.TrimSpace(binding.Session) == "" {
		return SessionInfo{}, false
	}
	info, ok := ReadSession(workDir)
	if !ok || info.Session != binding.Session {
		return SessionInfo{}, false
	}
	if binding.PendingTurn != "" && info.Turn == binding.PendingTurn {
		return SessionInfo{}, false
	}
	return info, true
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
