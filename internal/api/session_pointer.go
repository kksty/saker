package api

// Durable session locator (docs/02 step 3, `.saker/aop-session.json`).
//
// The transport-local case marker is now a cache: each run records the same
// pointer on its ledger row (host URL, agent, native session, turn, committed
// AOP cursor) when it settles. A restart, a rotated session or a lost case file
// can therefore still locate the original host and replay from the committed
// cursor; the marker is rehydrated from the row only when a resume decision
// needs the port-local copy.

import (
	"path/filepath"
	"strings"

	"github.com/kksty/saker/internal/aopexec"
	"github.com/kksty/saker/internal/model"
)

// persistSessionPointer copies the case marker onto the run row after the
// executor returned. The marker has the AOP delivery cursor (updated by the
// executor's deferred write), which no event exposes.
func (s *Server) persistSessionPointer(runID, workDir string) {
	if s.Store == nil || strings.TrimSpace(runID) == "" {
		return
	}
	info, ok := aopexec.ReadSession(workDir)
	if !ok || info.Session == "" {
		return
	}
	_, _ = s.Store.UpdateRun(runID, func(r *model.Run) {
		r.SessionID = info.Session
		r.SessionURL = info.URL
		r.SessionAgent = info.Agent
		r.SessionTurn = info.Turn
		r.SessionCursor = info.Cursor
	})
}

// readSession resolves the trajectory pointer for a work directory: the file
// first (it is written live and carries the freshest cursor), then the latest
// settled run's ledger row (restart or lost case file).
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

// ensureSessionFile rebuilds the transport-local marker from the ledger row
// when the file is gone. A file that exists is never overwritten: it may carry
// a cursor newer than the last settled row.
func (s *Server) ensureSessionFile(run model.Run, workDir string) {
	if run.SessionID == "" || run.SessionURL == "" || run.SessionClosed {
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

// latestSessionRun finds the newest run that carries a locator for this work
// directory. The commander has no intent, so it is matched by purpose; an
// intent run is matched by the case directory's intent id, which keeps two
// sessions' cursors isolated.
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
		if run.SessionID == "" || run.SessionURL == "" || run.SessionClosed {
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
