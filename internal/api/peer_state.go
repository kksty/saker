package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/model"
)

// peerStateInterval bounds how long a peer status change can wait before it is
// offered to the Saker Store as a mechanical notice. Delivery still follows the
// normal IOA -> session inbox path, so a long tool call can delay reading it.
const peerStateInterval = 2 * time.Second

type peerStateEntry struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Status string `json:"status"`
	RunID  string `json:"run_id,omitempty"`
}

type peerStateFile struct {
	Entries map[string]peerStateEntry `json:"entries"`
	// Epoch increments on every successfully announced snapshot. The event ID
	// includes it so returning to a state seen earlier (A -> B -> A) produces a
	// new notice instead of hitting the outbound idempotency cache forever.
	Epoch uint64 `json:"epoch,omitempty"`
}

type peerStateChange struct {
	ID     string
	Title  string
	Before string
	After  string
	RunID  string
	Added  bool
	Kind   string
}

func (c peerStateChange) summary() string {
	title := clipRunes(singleLine(c.Title), 60)
	switch c.Kind {
	case "added":
		return "新增意图「" + title + "」（" + c.After + "）"
	case "removed":
		return "意图「" + title + "」已不存在（此前 " + c.Before + "）"
	case "title":
		return "意图「" + title + "」标题更新（状态 " + c.After + "）"
	case "run":
		return "意图「" + title + "」开始了新运行 " + c.RunID + "（状态 " + c.After + "）"
	default:
		return "意图「" + title + "」状态 " + c.Before + " → " + c.After
	}
}

func peerStateSnapshot(s *Server) map[string]peerStateEntry {
	out := map[string]peerStateEntry{}
	if s == nil || s.Store == nil {
		return out
	}
	for _, in := range s.Store.ListIntents() {
		out[in.ID] = peerStateEntry{ID: in.ID, Title: in.Title, Status: in.Status, RunID: in.RunID}
	}
	return out
}

func peerStateDigest(entries map[string]peerStateEntry) string {
	keys := make([]string, 0, len(entries))
	for id := range entries {
		keys = append(keys, id)
	}
	sort.Strings(keys)
	h := sha256.New()
	for _, id := range keys {
		e := entries[id]
		h.Write([]byte(id))
		h.Write([]byte{0})
		h.Write([]byte(e.Title))
		h.Write([]byte{0})
		h.Write([]byte(e.Status))
		h.Write([]byte{0})
		h.Write([]byte(e.RunID))
		h.Write([]byte{'\n'})
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

func diffPeerStates(known, current map[string]peerStateEntry) []peerStateChange {
	ids := make([]string, 0, len(current)+len(known))
	seen := make(map[string]bool, len(current))
	for id := range current {
		seen[id] = true
		ids = append(ids, id)
	}
	for id := range known {
		if !seen[id] {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	out := make([]peerStateChange, 0)
	for _, id := range ids {
		now, inNow := current[id]
		old, inOld := known[id]
		switch {
		case inNow && !inOld:
			out = append(out, peerStateChange{ID: id, Title: now.Title, After: now.Status, Added: true, Kind: "added"})
		case !inNow && inOld:
			out = append(out, peerStateChange{ID: id, Title: old.Title, Before: old.Status, After: "已不存在", Kind: "removed"})
		case inNow && inOld && now.Status != old.Status:
			out = append(out, peerStateChange{ID: id, Title: now.Title, Before: old.Status, After: now.Status, Kind: "status"})
		case inNow && inOld && now.Title != old.Title:
			out = append(out, peerStateChange{ID: id, Title: now.Title, Before: old.Title, After: now.Status, Kind: "title"})
		case inNow && inOld && now.RunID != old.RunID:
			out = append(out, peerStateChange{ID: id, Title: now.Title, After: now.Status, RunID: now.RunID, Kind: "run"})
		}
	}
	return out
}

func peerStateNoticeText(changes []peerStateChange) string {
	var b strings.Builder
	b.WriteString("同伴状态变化（机械通知，不是对话，不是事实）：\n")
	for _, c := range changes {
		b.WriteString("- " + c.summary() + "\n")
	}
	b.WriteString("任务书里的同伴清单是生成时的快照；以本通知、/participants 的当前状态和 board 为准。" +
		"地址是持久参与者地址，发去只等对方下一次运行读取；当前会话地址是 /participants 里的 session。" +
		"本通知只提示变化，不会重开、恢复或唤醒任何意图。\n")
	return b.String()
}

func (s *Server) peerStatePath() string {
	if s == nil || strings.TrimSpace(s.DataDir) == "" {
		return ""
	}
	return filepath.Join(s.DataDir, "peer-state.json")
}

func (s *Server) loadPeerStateLocked() {
	if s.peerStateKnown != nil || s.peerStateLoaded {
		s.peerStateLoaded = true
		return
	}
	s.peerStateLoaded = true
	path := s.peerStatePath()
	if path == "" {
		return
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var file peerStateFile
	if json.Unmarshal(raw, &file) != nil || file.Entries == nil {
		return
	}
	s.peerStateKnown = file.Entries
	s.peerStateEpoch = file.Epoch
}

func (s *Server) savePeerStateLocked() {
	path := s.peerStatePath()
	if path == "" || s.peerStateKnown == nil {
		return
	}
	data, err := json.Marshal(peerStateFile{Entries: s.peerStateKnown, Epoch: s.peerStateEpoch})
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		log.Printf("peer state: 创建目录失败：%v", err)
		return
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		log.Printf("peer state: 写入失败：%v", err)
		return
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		log.Printf("peer state: 落盘失败：%v", err)
	}
}

// notifyPeerStateChanges compares the persisted snapshot with the current
// intents and sends one mechanical IOA notice to every running executor whose
// view changed. A failed send keeps the old snapshot so the next tick retries;
// the event ID is derived from the new snapshot, so retries are idempotent.
func (s *Server) notifyPeerStateChanges(ctx context.Context) {
	if s == nil || s.Store == nil || s.PostMessage == nil {
		return
	}
	if s.paused.Load() || s.closing.Load() || s.deleting.Load() {
		return
	}
	s.peerStateMu.Lock()
	s.loadPeerStateLocked()
	current := peerStateSnapshot(s)
	if s.peerStateKnown == nil {
		s.peerStateKnown = current
		s.savePeerStateLocked()
		s.peerStateMu.Unlock()
		return
	}
	changes := diffPeerStates(s.peerStateKnown, current)
	if len(changes) == 0 {
		s.peerStateMu.Unlock()
		return
	}
	epoch := s.peerStateEpoch
	recipients := make([]string, 0)
	for _, in := range s.Store.ListIntents() {
		if in.Status == model.StatusRunning && in.RunID != "" {
			recipients = append(recipients, in.ID)
		}
	}
	s.peerStateMu.Unlock()
	if len(recipients) == 0 {
		s.peerStateMu.Lock()
		s.peerStateKnown = current
		s.peerStateEpoch++
		s.savePeerStateLocked()
		s.peerStateMu.Unlock()
		return
	}

	digest := peerStateDigest(current)
	allDelivered := true
	for _, recipient := range recipients {
		own := make([]peerStateChange, 0, len(changes))
		for _, change := range changes {
			if change.ID != recipient {
				own = append(own, change)
			}
		}
		if len(own) == 0 {
			continue
		}
		out := outgoingMessage{
			To: collab.ParticipantID(recipient), From: model.NoticeSenderID, Kind: "notice",
			Text:    peerStateNoticeText(own),
			EventID: "peerstate:" + strconv.FormatUint(epoch, 10) + ":" + recipient + ":" + digest,
		}
		sendCtx, cancel := context.WithTimeout(ctx, noticeDeliveryWait)
		_, err := s.sendOutgoing(sendCtx, out)
		cancel()
		if err != nil {
			log.Printf("peer state: 向 %s 发送状态变化通知失败（下次巡检重试）：%v", collab.ParticipantID(recipient), err)
			allDelivered = false
		}
	}
	if !allDelivered {
		return
	}
	s.peerStateMu.Lock()
	s.peerStateKnown = current
	s.peerStateEpoch++
	s.savePeerStateLocked()
	s.peerStateMu.Unlock()
}
