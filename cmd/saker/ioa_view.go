package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/kksty/saker/internal/aopexec"
	"github.com/kksty/saker/internal/api"
	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/ioa"
	"github.com/kksty/saker/internal/model"
)

var errNoIOAObserver = errors.New("IOA observer 未启动")

func (h *hub) observeNativeHost(profile string, endpoint, token, agent string) {
	h.ioaMu.Lock()
	defer h.ioaMu.Unlock()
	if h.ioaSources == nil {
		h.ioaSources = make(map[string]*ioa.Observer)
	}
	digest := sha256.Sum256([]byte(profile + "\x00" + endpoint + "\x00" + token))
	key := fmt.Sprintf("%x", digest[:16])
	if h.ioaSources[key] != nil {
		return
	}
	dir := filepath.Join(h.cfg.DataDir, "ioa", "hosts", key)
	o, err := ioa.NewObserver(ioa.New(endpoint, token, agent), dir)
	if err != nil {
		log.Printf("ioa profile observer: %v", err)
		return
	}
	h.ioaSources[key] = o
	o.OnRecord = h.onNativeIOA
	go func() {
		o.Run(h.ctx, 5*time.Second, func(err error) { log.Printf("ioa profile observer: %v", err) })
	}()
}

func (h *hub) nativeIOARecords() ([]ioa.Record, error) {
	h.ioaMu.Lock()
	observers := make([]*ioa.Observer, 0, len(h.ioaSources)+1)
	dirs := make(map[string]bool)
	if h.cfg.IOA != nil {
		observers = append(observers, h.cfg.IOA)
	}
	for key, source := range h.ioaSources {
		observers = append(observers, source)
		dirs[filepath.Join(h.cfg.DataDir, "ioa", "hosts", key)] = true
	}
	h.ioaMu.Unlock()
	records := make([]ioa.Record, 0)
	seen := make(map[string]bool)
	for _, observer := range observers {
		rows, err := observer.Records()
		if err != nil {
			return nil, err
		}
		for _, rec := range rows {
			if !seen[rec.Key()] {
				records = append(records, rec)
				seen[rec.Key()] = true
			}
		}
	}
	archived := false
	if h.cfg.DataDir != "" {
		root := filepath.Join(h.cfg.DataDir, "ioa", "hosts")
		entries, err := os.ReadDir(root)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			archived = true
			dir := filepath.Join(root, entry.Name())
			if dirs[dir] {
				continue
			}
			rows, err := ioa.ReadRecords(dir)
			if err != nil {
				return nil, err
			}
			for _, rec := range rows {
				if !seen[rec.Key()] {
					records = append(records, rec)
					seen[rec.Key()] = true
				}
			}
		}
	}
	if len(observers) == 0 && !archived {
		return nil, errNoIOAObserver
	}
	sort.SliceStable(records, func(i, j int) bool {
		a, ae := time.Parse(time.RFC3339Nano, records[i].CreatedAt)
		b, be := time.Parse(time.RFC3339Nano, records[j].CreatedAt)
		if ae != nil {
			a = records[i].ObservedAt
		}
		if be != nil {
			b = records[j].ObservedAt
		}
		if a.Equal(b) {
			return records[i].Key() < records[j].Key()
		}
		return a.Before(b)
	})
	return records, nil
}

func (h *hub) onNativeIOA(rec ioa.Record) error {
	if rec.Error == "" && rec.Envelope != nil &&
		(rec.Envelope.Event == ioa.EventMessage || rec.Envelope.Event == ioa.EventTaskResult) {
		h.ioaChanges.notify()
	}
	if rec.Error != "" || rec.Envelope == nil || rec.Envelope.Event != ioa.EventMessage {
		return nil
	}
	h.mu.RLock()
	kits := make([]*kit, 0, len(h.kits))
	for _, k := range h.kits {
		kits = append(kits, k)
	}
	h.mu.RUnlock()
	var failures []error
	for _, k := range kits {
		if k.srv == nil || k.dec == nil {
			continue
		}
		if !commanderMailTarget(k, rec.Envelope.Target) {
			continue
		}
		if nativeCommanderMailIsMechanical(rec) {
			continue
		}
		if err := k.proj.Store.NoteCommanderNativeMailAt(rec.Key(), rec.ObserverID, rec.Seq); err != nil {
			failures = append(failures, fmt.Errorf("native commander scheduling: %w", err))
			continue
		}
		k.dec.Wake("message")
	}
	h.bounceUndeliverableNative(rec)
	return errors.Join(failures...)
}

type nativeScope struct {
	kit       *kit
	projectID string
	bySession map[string]projectedParticipant
	byID      map[string]projectedParticipant
}

type nativeScopeSet struct {
	scopes    []nativeScope
	localNode string
	hasNodes  bool
}

func (h *hub) snapshotNativeScopes() nativeScopeSet {
	h.nativeScopeBuilds.Add(1)
	h.mu.RLock()
	kits := make([]*kit, 0, len(h.kits))
	for _, k := range h.kits {
		kits = append(kits, k)
	}
	h.mu.RUnlock()
	set := nativeScopeSet{hasNodes: h.cfg.Nodes != nil}
	if set.hasNodes {
		set.localNode = h.localNodeID()
	}
	for _, k := range kits {
		if k == nil || k.proj == nil || k.srv == nil {
			continue
		}
		bySession := projectParticipants(k)
		set.scopes = append(set.scopes, nativeScope{
			kit:       k,
			projectID: k.proj.ID,
			bySession: bySession,
			byID:      projectParticipantIDs(k, bySession),
		})
	}
	return set
}

func (h *hub) undeliveredNativeSender(rec ioa.Record) (nativeScope, projectedParticipant, bool) {
	return undeliveredNativeIn(h.snapshotNativeScopes(), rec)
}

func undeliveredNativeIn(set nativeScopeSet, rec ioa.Record) (nativeScope, projectedParticipant, bool) {
	if rec.Error != "" || rec.Envelope == nil || rec.Envelope.Event != ioa.EventMessage {
		return nativeScope{}, projectedParticipant{}, false
	}
	target := strings.TrimSpace(rec.Envelope.Target.SessionID)
	if target == "" {
		return nativeScope{}, projectedParticipant{}, false
	}
	if node := strings.TrimSpace(rec.Envelope.Target.NodeID); node != "" && set.hasNodes && node != set.localNode {
		return nativeScope{}, projectedParticipant{}, false
	}
	var (
		owner  nativeScope
		sender projectedParticipant
		owned  bool
	)
	undeliverable := true
	for _, sc := range set.scopes {
		if !owned {
			if from, ok := projectSource(sc.bySession, sc.byID, sc.projectID, rec); ok {
				owner, sender, owned = sc, from, true
			}
		}
		if _, resolved, _ := projectTarget(sc.bySession, sc.byID, sc.projectID, rec.Envelope.Target); resolved {
			undeliverable = false
		}
	}
	if !owned || !undeliverable {
		return nativeScope{}, projectedParticipant{}, false
	}
	return owner, sender, true
}

func (h *hub) undeliveredNativeKeys(records []ioa.Record) map[string]bool {
	set := h.snapshotNativeScopes()
	out := make(map[string]bool)
	for _, rec := range records {
		if _, _, ok := undeliveredNativeIn(set, rec); ok {
			out[rec.Key()] = true
		}
	}
	return out
}

const nativeBounceWait = 2 * time.Second

func (h *hub) bounceUndeliverableNative(rec ioa.Record) {
	scope, sender, ok := h.undeliveredNativeSender(rec)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), nativeBounceWait)
	defer cancel()
	if _, err := h.postMessage(ctx, scope.kit, api.PostMessageRequest{
		ToParticipantID: sender.ID,
		From:            model.NoticeSenderID,
		Kind:            "notice",
		EventID:         "native-undelivered:" + rec.Key(),
		ReplyTo:         rec.IOAMessageID,
		Text:            nativeBounceText(scope, rec),
	}); err != nil {
		log.Printf("ioa %s：无法投递的退回提示发送失败（不重试，控制台仍显示未送达）：%v", rec.Key(), err)
	}
}

func nativeBounceText(scope nativeScope, rec ioa.Record) string {
	var b strings.Builder
	b.WriteString("平台提示（不需要回复）：你的消息 " + rec.IOAMessageID)
	if body := strings.TrimSpace(messageText(rec.Content)); body != "" {
		b.WriteString("（" + truncateRunes(body, 60) + "）")
	}
	b.WriteString(" 发往地址 " + strings.TrimSpace(rec.Envelope.Target.SessionID) +
		"，没有进入任何同伴、指挥官或操作员的收件箱：这个地址不是本项目可投递的地址。" +
		"可投递的地址只有 /participants 给出的 `address`（参与者 id，pt_in_x）和对方 run 在跑时才有的 `session`；" +
		"需要对方读到的内容请换用这些地址重发。")
	if address, title := nativeAddressSuggestion(scope.kit, rec.Envelope.Target.SessionID); address != "" {
		b.WriteString(" 这个值对应同伴「" + truncateRunes(strings.Join(strings.Fields(title), " "), 40) + "」的参与者，可投递地址是 `" + address +
			"`；本次没有自动改收件人或重发，确认后用该地址重发。")
	}
	return b.String()
}

func nativeAddressSuggestion(k *kit, raw string) (address, title string) {
	if k == nil || k.proj == nil || k.proj.Store == nil {
		return "", ""
	}
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, intentSentinelPrefix) {
		raw = strings.TrimPrefix(raw, intentSentinelPrefix)
	}
	if raw == "" {
		return "", ""
	}
	for _, in := range k.proj.Store.ListIntents() {
		if raw == in.ID || raw == collab.ParticipantID(in.ID) {
			return collab.ParticipantID(in.ID), in.Title
		}
	}
	return "", ""
}

func truncateRunes(s string, n int) string {
	runes := []rune(strings.TrimSpace(s))
	if len(runes) <= n {
		return strings.TrimSpace(s)
	}
	clean := strings.TrimSpace(string(runes[:n]))
	if clean == "" {
		return clean
	}
	return clean + "…"
}

func commanderMailTarget(k *kit, target ioa.Address) bool {
	if k == nil || k.srv == nil || k.proj == nil {
		return false
	}
	if run, live := liveCommanderRun(k); live {
		if sess, ok := aopexec.ReadSessionForRun(k.srv.CommanderDir(), run.ID); ok && sess.Session != "" &&
			target.SessionID == sess.Session {
			return true
		}
	}
	return strings.TrimSpace(target.SessionID) == commanderSentinel(k.proj.ID)
}

func nativeCommanderMailIsMechanical(rec ioa.Record) bool {
	if senderAttribution(rec.Content) == model.NoticeSenderID {
		return true
	}
	kind, _ := rec.Content["kind"].(string)
	return strings.TrimSpace(kind) == "instruction"
}

func sessionLabels(k *kit) map[string]string {
	sessions := make(map[string]string)
	if k == nil || k.srv == nil {
		return sessions
	}
	for _, run := range k.srv.Store.Runs() {
		if run.SessionID == "" {
			continue
		}
		label := run.IntentID
		if run.Purpose != "" {
			label = run.Purpose
			if run.Purpose == "commander" {
				label = "指挥官"
			}
		} else if in, ok := k.srv.Store.GetIntent(run.IntentID); ok {
			label = in.Title
		}
		sessions[run.SessionID] = label
	}
	if run, live := liveCommanderRun(k); live {
		if sess, ok := aopexec.ReadSessionForRun(k.srv.CommanderDir(), run.ID); ok {
			sessions[sess.Session] = "指挥官"
		}
	}
	for _, in := range k.srv.Store.ListIntents() {
		run, ok := k.srv.Store.GetRun(in.RunID)
		if !ok {
			continue
		}
		if sess, ok := aopexec.ReadSessionForRun(filepath.Join(k.srv.CaseRoot, in.ID), run.ID); ok {
			sessions[sess.Session] = in.Title
		}
	}
	return sessions
}

func (h *hub) serveProjectIOA(w http.ResponseWriter, r *http.Request, k *kit) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "只支持 GET"})
		return
	}
	records, err := h.nativeIOARecords()
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, errNoIOAObserver) {
			status = http.StatusServiceUnavailable
		}
		writeJSON(w, status, map[string]any{"error": err.Error()})
		return
	}
	projection := h.projectIOAConversation(k, records)
	sessions := sessionLabels(k)
	filtered := make([]ioa.Record, 0)
	for _, rec := range records {
		if rec.Envelope == nil {
			continue
		}
		_, source := sessions[rec.Envelope.Source.SessionID]
		_, target := sessions[rec.Envelope.Target.SessionID]
		if source || target {
			filtered = append(filtered, rec)
		}
	}
	if len(filtered) > 500 {
		filtered = filtered[len(filtered)-500:]
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"records":      filtered,
		"sessions":     sessions,
		"participants": projection.Participants,
		"messages":     projection.Messages,
	})
}

type ioaConversation struct {
	Participants map[string]projectedParticipant `json:"participants"`
	Messages     []projectedMessage              `json:"messages"`
}

func (h *hub) projectIOAConversation(k *kit, records []ioa.Record) ioaConversation {
	participants := projectParticipants(k)
	all := projectMessagesScoped(k, records, h.undeliveredNativeKeys(records))
	messages := all
	if len(messages) > 500 {
		messages = messages[len(messages)-500:]
	}
	messages = annotateMessageInputs(k, messages, all)
	sessionIDs := make([]string, 0, len(participants))
	for session := range participants {
		sessionIDs = append(sessionIDs, session)
	}
	sort.Strings(sessionIDs)
	byID := make(map[string]projectedParticipant, len(participants))
	for _, session := range sessionIDs {
		p := participants[session]
		if _, exists := byID[p.ID]; !exists {
			byID[p.ID] = p
		}
	}
	return ioaConversation{Participants: byID, Messages: messages}
}
