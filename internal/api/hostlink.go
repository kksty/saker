package api

import (
	"errors"
	"strings"
	"time"

	"github.com/kksty/saker/internal/executor"
	"github.com/kksty/saker/internal/model"
)

const hostReadTimeout = 5 * time.Second

var errNoHostLink = errors.New("本机没有可拨号的 AOP 宿主")

func (s *Server) hostForNode(node string) (base, token, agent string, ok bool) {
	tn, isTerminal := s.Exec.(executor.TerminalNode)
	if !isTerminal {
		return "", "", "", false
	}
	node = strings.TrimSpace(node)
	if node == "" {
		node = s.localNode()
	}
	if node == "" {
		return "", "", "", false
	}
	return tn.TerminalEndpoint(node)
}

func (s *Server) runForSession(sessionID string) (model.Run, bool) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" || s.Store == nil {
		return model.Run{}, false
	}
	var fallback model.Run
	found := false
	for _, run := range s.Store.Runs() {
		if run.SessionID != sessionID {
			continue
		}
		if run.Status == model.RunRunning {
			return run, true
		}
		if !found || run.StartedAt.After(fallback.StartedAt) {
			fallback, found = run, true
		}
	}
	return fallback, found
}

func (s *Server) liveSessions() []string {
	if s.Store == nil {
		return nil
	}
	runs := s.Store.Runs()
	out := make([]string, 0, len(runs))
	seen := make(map[string]bool, len(runs))
	for i := len(runs) - 1; i >= 0; i-- {
		run := runs[i]
		if run.Status != model.RunRunning || run.SessionID == "" || seen[run.SessionID] {
			continue
		}
		seen[run.SessionID] = true
		out = append(out, run.SessionID)
	}
	return out
}
