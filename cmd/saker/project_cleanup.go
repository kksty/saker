package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/kksty/saker/internal/aop"
	"github.com/kksty/saker/internal/aopexec"
	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/ioa"
	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/project"
)

type projectOwnershipSnapshot struct {
	projectID string
	bySession map[string]projectedParticipant
	byID      map[string]projectedParticipant
}

func snapshotProjectOwnership(p *project.Project) projectOwnershipSnapshot {
	s := projectOwnershipSnapshot{
		bySession: map[string]projectedParticipant{},
		byID:      map[string]projectedParticipant{},
	}
	if p == nil {
		return s
	}
	s.projectID = p.ID
	titles := map[string]string{}
	for _, in := range p.Store.ListIntents() {
		titles[in.ID] = in.Title
		id := collab.ParticipantID(in.ID)
		s.byID[id] = projectedParticipant{ID: id, Kind: "intent", IntentID: in.ID, Title: in.Title}
	}
	add := func(session string, participant projectedParticipant) {
		session = strings.TrimSpace(session)
		if session == "" {
			return
		}
		if _, exists := s.bySession[session]; !exists {
			participant.Session = session
			s.bySession[session] = participant
		}
	}
	for _, run := range p.Store.Runs() {
		if run.SessionID == "" {
			continue
		}
		switch {
		case run.Purpose == "commander":
			add(run.SessionID, projectedParticipant{ID: collab.CommanderID, Kind: "commander", Title: "指挥官"})
		case run.Purpose == "":
			add(run.SessionID, projectedParticipant{
				ID: collab.ParticipantID(run.IntentID), Kind: "intent", IntentID: run.IntentID,
				Title: titles[run.IntentID], RunID: run.ID,
			})
		default:
			add(run.SessionID, projectedParticipant{ID: "session:" + run.ID, Kind: "run", Title: run.Purpose})
		}
	}
	for _, in := range p.Store.ListIntents() {
		if sess, ok := aopexec.ReadSession(filepath.Join(p.CaseDir, in.ID)); ok {
			add(sess.Session, projectedParticipant{
				ID: collab.ParticipantID(in.ID), Kind: "intent", IntentID: in.ID, Title: in.Title,
			})
		}
	}
	if sess, ok := aopexec.ReadSession(filepath.Join(p.Dir, "commander")); ok {
		add(sess.Session, projectedParticipant{ID: collab.CommanderID, Kind: "commander", Title: "指挥官"})
	}
	for id, participant := range map[string]projectedParticipant{
		collab.CommanderID:   {ID: collab.CommanderID, Kind: "commander", Title: "指挥官"},
		collab.OperatorID:    {ID: collab.OperatorID, Kind: "operator", Title: "操作员"},
		model.NoticeSenderID: {ID: model.NoticeSenderID, Kind: "notice", Title: "账本机械通知"},
	} {
		if _, exists := s.byID[id]; !exists {
			s.byID[id] = participant
		}
	}
	return s
}

func (s projectOwnershipSnapshot) owns(rec ioa.Record) bool {
	if rec.Envelope == nil {
		return false
	}
	if _, owned := projectSource(s.bySession, s.byID, s.projectID, rec); owned {
		return true
	}
	_, _, owned := projectTarget(s.bySession, s.byID, s.projectID, rec.Envelope.Target)
	return owned
}

type projectHostSession struct {
	RequestID string
	SessionID string
	URL       string
	Token     string
}

func (h *hub) resolveProjectHostSession(url, node string) (string, string, bool) {
	if h.cfg.Nodes == nil {
		return "", "", false
	}
	url = strings.TrimRight(strings.TrimSpace(url), "/")
	node = strings.TrimSpace(node)
	if node == "" && url == "" {
		node = h.localNodeID()
	}
	resolve := func(id string) (string, string, bool) {
		spec, ok := h.cfg.Nodes.Spec(id)
		endpoint := strings.TrimRight(strings.TrimSpace(spec.AOP), "/")
		if !ok || endpoint == "" || strings.TrimSpace(spec.Token) == "" || (url != "" && url != endpoint) {
			return "", "", false
		}
		return endpoint, spec.Token, true
	}
	if node != "" {
		if endpoint, token, ok := resolve(node); ok {
			return endpoint, token, true
		}
	}
	if url != "" {
		for _, id := range h.cfg.Nodes.IDs() {
			if endpoint, token, ok := resolve(id); ok {
				return endpoint, token, true
			}
		}
	}
	return "", "", false
}

func (h *hub) projectHostSessions(p *project.Project) ([]projectHostSession, []string) {
	if p == nil {
		return nil, nil
	}
	var warnings []string
	seen := map[string]bool{}
	out := make([]projectHostSession, 0)
	add := func(sessionID, url, node string) {
		sessionID = strings.TrimSpace(sessionID)
		if sessionID == "" {
			return
		}
		url, token, ok := h.resolveProjectHostSession(url, node)
		if !ok {
			warnings = append(warnings, "无法确认会话 "+sessionID+" 的宿主地址和凭据，已跳过清理")
			return
		}
		key := url + "\x00" + sessionID
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, projectHostSession{
			RequestID: "saker-project-delete:" + p.ID + ":" + sessionID,
			SessionID: sessionID, URL: url, Token: token,
		})
	}
	for _, run := range p.Store.Runs() {
		add(run.SessionID, run.SessionURL, run.Node)
	}
	markers, _ := filepath.Glob(filepath.Join(p.CaseDir, "*", ".saker", "aop-session.json"))
	markers = append(markers, filepath.Join(p.Dir, "commander", ".saker", "aop-session.json"))
	for _, path := range markers {
		workDir := filepath.Dir(filepath.Dir(path))
		if sess, ok := aopexec.ReadSession(workDir); ok {
			add(sess.Session, sess.URL, "")
		}
	}
	controls, _ := filepath.Glob(filepath.Join(p.CaseDir, ".access", "*", "control-session.json"))
	for _, path := range controls {
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var control struct {
			Endpoint string `json:"endpoint"`
			Session  string `json:"session"`
		}
		if json.Unmarshal(raw, &control) == nil {
			add(control.Session, control.Endpoint, "")
		}
	}
	return out, warnings
}

const projectCleanupTimeout = 10 * time.Second

func pathWithinProject(projectDir, workDir string) bool {
	if strings.TrimSpace(projectDir) == "" || !filepath.IsAbs(workDir) {
		return false
	}
	root, err := filepath.Abs(projectDir)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(root, workDir)
	if err != nil {
		return false
	}
	return rel == "." || rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func (h *hub) discoverProjectHostSessions(projectID, projectDir string, known []projectHostSession) ([]projectHostSession, []string) {
	seen := make(map[string]bool, len(known))
	sessions := append([]projectHostSession(nil), known...)
	for _, session := range sessions {
		seen[session.URL+"\x00"+session.SessionID] = true
	}
	type endpoint struct{ url, token string }
	endpoints := make([]endpoint, 0, len(sessions))
	seenEndpoints := map[string]bool{}
	for _, session := range sessions {
		key := session.URL + "\x00" + session.Token
		if seenEndpoints[key] {
			continue
		}
		seenEndpoints[key] = true
		endpoints = append(endpoints, endpoint{url: session.URL, token: session.Token})
	}
	var warnings []string
	if len(endpoints) > 0 {
		ctx, cancel := context.WithTimeout(context.Background(), projectCleanupTimeout)
		defer cancel()
		for i, endpoint := range endpoints {
			if ctx.Err() != nil {
				warnings = append(warnings, "列举历史会话超时，尚有 "+strconv.Itoa(len(endpoints)-i)+" 个节点未检查")
				break
			}
			callCtx, callCancel := context.WithTimeout(ctx, 3*time.Second)
			listed, err := aop.New(endpoint.url, endpoint.token).ListSessions(callCtx, true)
			callCancel()
			if err != nil {
				if !aop.IsConnectCode(err, "unimplemented", "UNIMPLEMENTED") {
					warnings = append(warnings, "列举 "+endpoint.url+" 的历史会话失败："+err.Error())
				}
				continue
			}
			for _, hostSession := range listed {
				if hostSession.ID == "" || !pathWithinProject(projectDir, hostSession.WorkDir) {
					continue
				}
				key := endpoint.url + "\x00" + hostSession.ID
				if seen[key] {
					continue
				}
				seen[key] = true
				sessions = append(sessions, projectHostSession{
					RequestID: "saker-project-delete:" + projectID + ":" + hostSession.ID,
					SessionID: hostSession.ID, URL: endpoint.url, Token: endpoint.token,
				})
			}
		}
	}
	return sessions, warnings
}

func deleteProjectHostSessions(sessions []projectHostSession) (int, []string) {
	if len(sessions) == 0 {
		return 0, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), projectCleanupTimeout)
	defer cancel()
	removed := 0
	var warnings []string
	for i, session := range sessions {
		if ctx.Err() != nil {
			warnings = append(warnings, "会话清理总时限已到，尚有 "+strconv.Itoa(len(sessions)-i)+" 个会话未删除")
			break
		}
		callCtx, callCancel := context.WithTimeout(ctx, 2*time.Second)
		outcome, err := aop.New(session.URL, session.Token).DeleteSession(callCtx, session.RequestID, session.SessionID)
		callCancel()
		if err == nil && outcome.Accepted {
			removed++
			continue
		}
		if err != nil && (aop.IsConnectNotFound(err) || aop.IsConnectCode(err, "NOT_FOUND", "not_found")) {
			continue
		}
		if err == nil {
			err = errors.New(outcome.Code + " " + outcome.Message)
		}
		warnings = append(warnings, "删除会话 "+session.SessionID+" 失败："+err.Error())
	}
	return removed, warnings
}

func (h *hub) purgeDeletedProjectIOA(snapshot projectOwnershipSnapshot) (int, []string) {
	remove := snapshot.owns
	h.ioaMu.Lock()
	observers := make([]*ioa.Observer, 0, len(h.ioaSources)+1)
	if h.cfg.IOA != nil {
		observers = append(observers, h.cfg.IOA)
	}
	for _, observer := range h.ioaSources {
		if observer != nil {
			observers = append(observers, observer)
		}
	}
	h.ioaMu.Unlock()
	seen := map[string]bool{}
	removed := 0
	var warnings []string
	for _, observer := range observers {
		dir := filepath.Clean(observer.Dir())
		if seen[dir] {
			continue
		}
		seen[dir] = true
		n, err := observer.Forget(remove)
		removed += n
		if err != nil {
			warnings = append(warnings, "清理 IOA 观察 "+dir+" 失败："+err.Error())
		}
	}
	if h.cfg.DataDir == "" {
		return removed, warnings
	}
	dirs := []string{filepath.Join(h.cfg.DataDir, "ioa")}
	hostRoot := filepath.Join(h.cfg.DataDir, "ioa", "hosts")
	entries, err := os.ReadDir(hostRoot)
	if err != nil && !os.IsNotExist(err) {
		warnings = append(warnings, "读取 IOA 宿主观察目录失败："+err.Error())
	}
	for _, entry := range entries {
		if entry.IsDir() {
			dirs = append(dirs, filepath.Join(hostRoot, entry.Name()))
		}
	}
	for _, dir := range dirs {
		dir = filepath.Clean(dir)
		if seen[dir] {
			continue
		}
		seen[dir] = true
		n, err := ioa.ForgetRecords(dir, remove)
		removed += n
		if err != nil {
			warnings = append(warnings, "清理 IOA 观察 "+dir+" 失败："+err.Error())
		}
	}
	return removed, warnings
}
