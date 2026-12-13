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
	"github.com/kksty/saker/internal/ioa"
	"github.com/kksty/saker/internal/model"
)

var errNoIOAObserver = errors.New("IOA observer 未启动")

// Every already-started model host has its own native IOA origin. Observing a
// profile must never materialize a host merely to inspect its messages.
func (h *hub) observeNativeHost(profile string, endpoint, token, agent string) {
	h.ioaMu.Lock()
	defer h.ioaMu.Unlock()
	if h.ioaSources == nil {
		h.ioaSources = make(map[string]*ioa.Observer)
	}
	// Retired hosts can still own live runs. They keep independent observers
	// and cursors; a replacement must not steal the old host's log ownership.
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

// Directed native mail stays in the harness mailbox. Only the control plane
// may schedule its next commander turn, so pause and tracked usage also apply
// to peer-triggered work. No text is interpreted or copied into facts/mail.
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
		if err := k.proj.Store.NoteCommanderNativeMailAt(rec.Key(), rec.ObserverID, rec.Seq); err != nil {
			failures = append(failures, fmt.Errorf("native commander scheduling: %w", err))
			continue
		}
		k.dec.Wake("message")
	}
	h.bounceUndeliverableNative(rec)
	return errors.Join(failures...)
}

// nativeScope is one project's participant maps plus its kit, snapshotted once
// so an instance-wide address judgment reads each project a single time.
type nativeScope struct {
	kit       *kit
	projectID string
	bySession map[string]projectedParticipant
	byID      map[string]projectedParticipant
}

// nativeScopeSet is one snapshot of every project's participant maps plus the
// node context the undeliverable judgment compares against. Building it reads
// every intent's session marker and copies every run, so a console projection
// takes it once per page and judges its records against it; only the observer
// path, which sees one record at a time, snapshots per record.
type nativeScopeSet struct {
	scopes    []nativeScope
	localNode string
	hasNodes  bool
}

// snapshotNativeScopes takes one nativeScopeSet under the hub lock. The build
// counter is observation for the projection-cost test: one page must pay one
// build, however many records it holds.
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

// undeliveredNativeSender judges one message record across the whole instance.
// The record is a dead letter when the target names an address that no project
// here resolves and the source belongs to one of them — the sender is then
// known and provably nobody's inbox received it. Records the projection cannot
// judge stay out:
//   - no named target (Target.SessionID empty): the harness routed it itself
//     (its main session or a session name), which the projection cannot see;
//   - a target on another node: that node's control plane resolves it;
//   - a target that resolves in any project here — possibly not the sender's,
//     which is why the judgment is instance-wide and not per project.
func (h *hub) undeliveredNativeSender(rec ioa.Record) (nativeScope, projectedParticipant, bool) {
	return undeliveredNativeIn(h.snapshotNativeScopes(), rec)
}

// undeliveredNativeIn is the judgment against a snapshot taken once for the
// whole pass (see undeliveredNativeSender for the rule).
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

// undeliveredNativeKeys is the same judgment for a whole observation page: the
// keys of the records the console marks 未送达 (projectIOAConversation). The
// participant maps are snapshotted once for the page — rebuilding them per
// record made every console snapshot re-read every project's session markers
// and run history once per record.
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

// nativeBounceWait bounds one bounce write. The observer callback runs under
// the ingestion lock, so like every other send it must stay bounded; losing a
// bounce to a timeout loses only the hint, never the record.
const nativeBounceWait = 2 * time.Second

// bounceUndeliverableNative returns an undeliverable native message to its
// sender: one mechanical ledger notice naming the address, the message and the
// addresses that do deliver. The console marks the same row 未送达 with the raw
// address (projectIOAConversation); the notice is what reaches the sender when
// it is not reading the console.
//
// A failed write is logged and not returned. OnRecord errors are retried from
// the head of the observer's pending queue, so one permanently failing bounce
// (the node list is gone, the sender's intent was deleted between the judgment
// and the write) would hold every later record's notification hostage. A
// transient failure loses this one hint; the row stays visible as 未送达 either
// way. The event id is derived from the original record's key, so a retried
// observation folds into the same IOA record instead of becoming a second
// bounce.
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
		Text:            nativeBounceText(rec),
	}); err != nil {
		log.Printf("ioa %s：无法投递的退回提示发送失败（不重试，控制台仍显示未送达）：%v", rec.Key(), err)
	}
}

// nativeBounceText states only what the projection can prove: the raw address,
// the message and the addresses that deliver. It does not claim why the record
// went nowhere (a session-name or child-session target is the harness's own
// routing and invisible here); it states the observable outcome — the record
// sits in IOA and nobody's inbox in this instance received it.
func nativeBounceText(rec ioa.Record) string {
	var b strings.Builder
	b.WriteString("平台提示（不需要回复）：你的消息 " + rec.IOAMessageID)
	if body := strings.TrimSpace(messageText(rec.Content)); body != "" {
		b.WriteString("（" + truncateRunes(body, 60) + "）")
	}
	b.WriteString(" 发往地址 " + strings.TrimSpace(rec.Envelope.Target.SessionID) +
		"，没有进入任何同伴、指挥官或操作员的收件箱：这个地址不是本项目可投递的地址。" +
		"可投递的地址只有 /participants 给出的 `address`（参与者 id，pt_in_x）和对方 run 在跑时才有的 `session`；" +
		"需要对方读到的内容请换用这些地址重发。")
	return b.String()
}

// truncateRunes cuts a string to at most n runes and marks the cut, so a long
// body is quoted as a snippet instead of carried whole into the notice.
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

// commanderMailTarget reports whether a v1 message record is addressed to this
// project's commander. Two addresses mean "commander mail": its live session
// (the harness delivery path) and the project-scoped saker:commander sentinel
// (a send-time write while the commander had no live round). An intent sentinel
// or another project's commander sentinel must not schedule this project's
// round: the sentinel is project-scoped for exactly this reason.
func commanderMailTarget(k *kit, target ioa.Address) bool {
	if k == nil || k.srv == nil || k.proj == nil {
		return false
	}
	if sess, ok := aopexec.ReadSession(k.srv.CommanderDir()); ok && sess.Session != "" &&
		target.SessionID == sess.Session {
		return true
	}
	return strings.TrimSpace(target.SessionID) == commanderSentinel(k.proj.ID)
}

// sessionLabels names the harness sessions one project can see: the commander,
// each intent's current session and every run's session. A session id is opaque
// on the wire, so an id outside this map can only be shown as unlabelled — and
// must not be guessed to be a person.
func sessionLabels(k *kit) map[string]string {
	sessions := make(map[string]string)
	if k == nil || k.srv == nil {
		return sessions
	}
	addMarker := func(dir, title string) {
		if sess, ok := aopexec.ReadSession(dir); ok {
			sessions[sess.Session] = title
		}
	}
	addMarker(k.srv.CommanderDir(), "指挥官")
	for _, in := range k.srv.Store.ListIntents() {
		addMarker(filepath.Join(k.srv.CaseRoot, in.ID), in.Title)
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
	return sessions
}

// A native IOA observation is not a ledger delivery. Project attribution uses
// actual harness identities, never message text, and does not send or ack mail.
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

// projectIOAConversation is the console's projection. Beyond the single-project
// walk it carries the one judgment the console can make and the project-scoped
// readers cannot: which records are dead letters. The observation log is shared
// by every project, so a target that does not resolve in THIS project may still
// resolve in another one; only an address that no project here resolves, sent
// from a session this instance owns, is provably undelivered — those rows are
// marked 未送达 and returned to their sender (bounceUndeliverableNative, on the
// observer path).
func (h *hub) projectIOAConversation(k *kit, records []ioa.Record) ioaConversation {
	participants := projectParticipants(k)
	// projectMessages is the scope boundary: every row it returns is labelled by
	// at least one address this project owns.
	all := projectMessagesScoped(k, records, h.undeliveredNativeKeys(records))
	messages := all
	if len(messages) > 500 {
		messages = messages[len(messages)-500:]
	}
	// The console detail shows the raw address, the resolved recipient, the
	// runs around the send and the input-record cross-check next to each other.
	// It is a read of existing records only; the native-inbox path keeps its own
	// cheaper projection and does not compute it.
	messages = annotateMessageInputs(k, messages, all)
	// One deterministic row per participant: a participant may own several
	// sessions (a rotated direction), and the answer must not depend on map
	// iteration order.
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
