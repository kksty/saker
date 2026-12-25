package api

import (
	"path/filepath"
	"strings"

	"github.com/kksty/saker/internal/aopexec"
	"github.com/kksty/saker/internal/model"
)

func (s *Server) persistSessionPointer(runID, workDir string) {
	if s.Store == nil || strings.TrimSpace(runID) == "" {
		return
	}
	run, ok := s.Store.GetRun(runID)
	if !ok {
		return
	}
	boundRun, boundSession, bound := aopexec.ReadSessionBinding(workDir)
	if bound && boundRun != runID {
		return
	}
	info, ok := aopexec.ReadSession(workDir)
	if !ok || info.Session == "" {
		return
	}
	if bound {
		matchesBound := strings.TrimSpace(boundSession) == info.Session
		markerAt, markerOK := aopexec.MarkerModifiedAt(workDir)
		fresh := markerOK && !run.StartedAt.IsZero() && !markerAt.Before(run.StartedAt)
		if !matchesBound && !fresh {
			return
		}
	}
	_ = aopexec.BindSession(workDir, runID, info.Session)
	_, _ = s.Store.UpdateRun(runID, func(r *model.Run) {
		r.SessionID = info.Session
		r.SessionURL = info.URL
		r.SessionAgent = info.Agent
		r.SessionTurn = info.Turn
		r.SessionCursor = info.Cursor
	})
}

func (s *Server) readSession(workDir string) (aopexec.SessionInfo, bool) {
	if info, ok := aopexec.ReadSession(workDir); ok {
		return info, true
	}
	run, ok := s.latestSessionRun(workDir)
	if !ok {
		return aopexec.SessionInfo{}, false
	}
	return sessionInfoFromRun(run), true
}

func (s *Server) ensureSessionFile(run model.Run, workDir string) {
	if run.SessionID == "" || run.SessionURL == "" {
		return
	}
	if _, ok := aopexec.ReadSession(workDir); ok {
		return
	}
	_ = aopexec.WriteSession(workDir, sessionInfoFromRun(run))
}

func sessionInfoFromRun(run model.Run) aopexec.SessionInfo {
	return aopexec.SessionInfo{
		Node: run.Node, URL: run.SessionURL, Agent: run.SessionAgent,
		Session: run.SessionID, Turn: run.SessionTurn, Cursor: run.SessionCursor,
	}
}

func (s *Server) latestSessionRun(workDir string) (model.Run, bool) {
	if s.Store == nil || strings.TrimSpace(workDir) == "" {
		return model.Run{}, false
	}
	workDir = filepath.Clean(workDir)
	wantPurpose, wantIntent := "", ""
	if workDir == filepath.Clean(s.CommanderDir()) {
		wantPurpose = "commander"
	} else {
		rel, err := filepath.Rel(s.CaseRoot, workDir)
		if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) ||
			strings.ContainsAny(rel, string(filepath.Separator)) {
			return model.Run{}, false
		}
		wantIntent = rel
	}
	var best model.Run
	found := false
	for _, run := range s.Store.Runs() {
		if run.SessionID == "" || run.SessionURL == "" {
			continue
		}
		if wantPurpose == "commander" {
			if run.Purpose != "commander" {
				continue
			}
		} else if run.IntentID != wantIntent {
			continue
		}
		if !found || run.StartedAt.After(best.StartedAt) {
			best, found = run, true
		}
	}
	return best, found
}
