package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/kksty/saker/internal/model"
	"github.com/kksty/saker/internal/store"
)

var ErrMessageTransportUnavailable = errors.New("消息传输未配置：当前实例没有可用的 IOA")

var ErrMessageDeliveryUncertain = errors.New("上次同幂等键的消息已发出但投递结果尚未确认；请稍后用同一幂等键重试，不要换 key 重发")

type outgoingMessage struct {
	To          string
	From        string
	Kind        string
	Text        string
	RequestText string
	EventID     string
	InReplyTo   string
	ReplyTo     string
	FactRefs    []string
	Interrupt   bool
	Chain       []string
	TaskResult  bool
}

const (
	outboundStatePending   = "pending"
	outboundStateDelivered = "delivered"
	outboundCacheVersion   = 1
	outboundCacheLimit     = 2000
)

var outboundPendingGrace = 2 * time.Minute

type outboundRecord struct {
	EventID      string    `json:"event_id"`
	State        string    `json:"state"`
	At           time.Time `json:"at"`
	IOAMessageID string    `json:"ioa_message_id,omitempty"`
	From         string    `json:"from"`
	To           string    `json:"to"`
	Kind         string    `json:"kind"`
	Text         string    `json:"text"`
	RequestText  string    `json:"request_text,omitempty"`
	ReplyTo      string    `json:"reply_to,omitempty"`
	InReplyTo    string    `json:"in_reply_to,omitempty"`
	FactRefs     []string  `json:"fact_refs,omitempty"`
	Interrupt    bool      `json:"interrupt,omitempty"`
	Chain        []string  `json:"chain,omitempty"`
	TaskResult   bool      `json:"task_result,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
}

type outboundCacheFile struct {
	Version int                       `json:"version"`
	Entries map[string]outboundRecord `json:"entries"`
}

type outboundEventLock struct {
	mu   sync.Mutex
	refs int
}

type outboundCache struct {
	mu      sync.Mutex
	entries map[string]outboundRecord
	slots   map[string]*outboundEventLock
	loaded  bool
	path    string
}

var outboundCaches sync.Map

func outboundCacheForServer(s *Server) *outboundCache {
	if cached, ok := outboundCaches.Load(s); ok {
		return cached.(*outboundCache)
	}
	c := &outboundCache{entries: map[string]outboundRecord{}, slots: map[string]*outboundEventLock{}}
	if s != nil && strings.TrimSpace(s.DataDir) != "" {
		c.path = filepath.Join(s.DataDir, "message-deliveries.json")
	}
	actual, _ := outboundCaches.LoadOrStore(s, c)
	return actual.(*outboundCache)
}

func (c *outboundCache) loadLocked() {
	if c.loaded {
		return
	}
	c.loaded = true
	if c.path == "" {
		return
	}
	raw, err := os.ReadFile(c.path)
	if err != nil {
		return
	}
	var file outboundCacheFile
	if json.Unmarshal(raw, &file) != nil || file.Version != outboundCacheVersion {
		return
	}
	for id, rec := range file.Entries {
		if strings.TrimSpace(rec.EventID) == "" {
			rec.EventID = id
		}
		if strings.TrimSpace(rec.EventID) == "" {
			continue
		}
		c.entries[rec.EventID] = rec
	}
}

func (c *outboundCache) persistLocked() {
	if c.path == "" {
		return
	}
	if len(c.entries) > outboundCacheLimit {
		rows := make([]outboundRecord, 0, len(c.entries))
		for _, rec := range c.entries {
			if rec.State != outboundStatePending {
				rows = append(rows, rec)
			}
		}
		sort.Slice(rows, func(i, j int) bool { return rows[i].At.Before(rows[j].At) })
		for i := 0; i < len(rows)-outboundCacheLimit; i++ {
			delete(c.entries, rows[i].EventID)
		}
	}
	data, err := json.Marshal(outboundCacheFile{Version: outboundCacheVersion, Entries: c.entries})
	if err != nil {
		log.Printf("消息投递缓存编码失败：%v", err)
		return
	}
	if err := os.MkdirAll(filepath.Dir(c.path), 0o755); err != nil {
		log.Printf("消息投递缓存目录创建失败：%v", err)
		return
	}
	tmp := c.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		log.Printf("消息投递缓存写入失败：%v", err)
		return
	}
	if err := os.Rename(tmp, c.path); err != nil {
		_ = os.Remove(tmp)
		log.Printf("消息投递缓存落盘失败：%v", err)
	}
}

func (c *outboundCache) lockEvent(eventID string) func() {
	c.mu.Lock()
	slot := c.slots[eventID]
	if slot == nil {
		slot = &outboundEventLock{}
		c.slots[eventID] = slot
	}
	slot.refs++
	c.mu.Unlock()
	slot.mu.Lock()
	return func() {
		slot.mu.Unlock()
		c.mu.Lock()
		slot.refs--
		if slot.refs == 0 {
			delete(c.slots, eventID)
		}
		c.mu.Unlock()
	}
}

func (c *outboundCache) get(eventID string) (outboundRecord, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.loadLocked()
	rec, ok := c.entries[eventID]
	return rec, ok
}

func (c *outboundCache) drop(eventID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.loadLocked()
	if _, ok := c.entries[eventID]; !ok {
		return
	}
	delete(c.entries, eventID)
	c.persistLocked()
}

func (c *outboundCache) putPending(out outgoingMessage, at time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.loadLocked()
	c.entries[out.EventID] = outboundRecordFromMessage(out, outboundStatePending, "", out.Text, at)
	c.persistLocked()
}

func (c *outboundCache) putDelivered(out outgoingMessage, ioaID, sentText string, at time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.loadLocked()
	if at.IsZero() {
		at = time.Now().UTC()
	}
	c.entries[out.EventID] = outboundRecordFromMessage(out, outboundStateDelivered, ioaID, sentText, at)
	c.persistLocked()
}

func outboundRecordFromMessage(out outgoingMessage, state, ioaID, sentText string, at time.Time) outboundRecord {
	if at.IsZero() {
		at = time.Now().UTC()
	}
	return outboundRecord{
		EventID: out.EventID, State: state, At: at, IOAMessageID: strings.TrimSpace(ioaID),
		From: out.From, To: out.To, Kind: out.Kind, Text: sentText, RequestText: out.RequestText,
		ReplyTo: out.ReplyTo, InReplyTo: out.InReplyTo,
		FactRefs: append([]string(nil), out.FactRefs...), Interrupt: out.Interrupt,
		Chain: append([]string(nil), out.Chain...), TaskResult: out.TaskResult, CreatedAt: at,
	}
}

func outboundMessageFromRecord(rec outboundRecord) model.Message {
	created := rec.CreatedAt
	if created.IsZero() {
		created = rec.At
	}
	return model.Message{
		ID: rec.EventID, EventID: rec.EventID, DeliveryID: rec.IOAMessageID,
		FromParticipantID: rec.From, ToParticipantID: rec.To, Kind: rec.Kind, Text: rec.Text,
		FactRefs: append([]string(nil), rec.FactRefs...), InReplyTo: rec.InReplyTo,
		Interrupt: rec.Interrupt, Chain: append([]string(nil), rec.Chain...),
		Status: model.MessageAccepted, DeliveryPath: "ioa", CreatedAt: created, UpdatedAt: time.Now().UTC(),
	}
}

func outboundMessage(out outgoingMessage, ioaID string, at time.Time) model.Message {
	return model.Message{
		ID: out.EventID, EventID: out.EventID, DeliveryID: strings.TrimSpace(ioaID),
		FromParticipantID: out.From, ToParticipantID: out.To, Kind: out.Kind, Text: out.Text,
		FactRefs: out.FactRefs, InReplyTo: out.InReplyTo, Interrupt: out.Interrupt,
		Chain: out.Chain, Status: model.MessageAccepted, DeliveryPath: "ioa", CreatedAt: at, UpdatedAt: at,
	}
}

func outboundRecordMatches(rec outboundRecord, out outgoingMessage) bool {
	if rec.From != out.From || rec.To != out.To || rec.Kind != out.Kind {
		return false
	}
	if out.RequestText != "" || rec.RequestText != "" {
		if rec.RequestText != out.RequestText {
			if rec.RequestText != "" || out.RequestText == "" {
				return false
			}
			if !sameAnnotatedRequestText(rec.Text, out.RequestText, out.FactRefs) {
				return false
			}
		}
	} else if rec.Text != out.Text {
		return false
	}
	if !sameStrings(rec.FactRefs, out.FactRefs) {
		return false
	}
	if strings.TrimSpace(rec.InReplyTo) != strings.TrimSpace(out.InReplyTo) ||
		strings.TrimSpace(rec.ReplyTo) != strings.TrimSpace(out.ReplyTo) {
		return false
	}
	if rec.Interrupt != out.Interrupt || rec.TaskResult != out.TaskResult || !sameStrings(rec.Chain, out.Chain) {
		return false
	}
	return true
}

const legacyFactSeparator = "\n\n引用事实（消息附带；按 ID 读取，不改变任务书，不是新的事实声明）：\n"

func sameAnnotatedRequestText(stored, request string, refs []string) bool {
	if stored == request {
		return true
	}
	if len(refs) == 0 {
		return stored == request+"\n\n（未附本目标证据）"
	}
	return strings.HasPrefix(stored, request+legacyFactSeparator)
}

func messageEventID(key string) string {
	key = strings.TrimSpace(key)
	if key == "" {
		return store.NewID("m")
	}
	sum := sha256.Sum256([]byte(key))
	return "m_" + hex.EncodeToString(sum[:10])
}

func conditionalMessageEventID(idempotencyKey, eventKey string) string {
	if strings.TrimSpace(idempotencyKey) == "" {
		return ""
	}
	return messageEventID(eventKey)
}

func (s *Server) sendOutgoing(ctx context.Context, out outgoingMessage) (model.Message, error) {
	msg, _, err := s.sendOutgoingWithStatus(ctx, out)
	return msg, err
}

func (s *Server) replayKeyedOutgoing(out outgoingMessage) (model.Message, bool, error) {
	out.To = strings.TrimSpace(out.To)
	out.From = strings.TrimSpace(out.From)
	out.Kind = strings.TrimSpace(out.Kind)
	out.Text = strings.TrimSpace(out.Text)
	out.InReplyTo = strings.TrimSpace(out.InReplyTo)
	out.ReplyTo = strings.TrimSpace(out.ReplyTo)
	out.EventID = strings.TrimSpace(out.EventID)
	if out.RequestText != "" {
		out.RequestText = strings.TrimSpace(out.RequestText)
	}
	if out.EventID == "" {
		return model.Message{}, false, nil
	}
	cache := outboundCacheForServer(s)
	unlock := cache.lockEvent(out.EventID)
	defer unlock()
	if rec, ok := cache.get(out.EventID); ok {
		if !outboundRecordMatches(rec, out) {
			return model.Message{}, false, store.ErrIdempotencyConflict
		}
		if rec.State == outboundStateDelivered {
			return outboundMessageFromRecord(rec), true, nil
		}
		old, replayed, err := s.replayOutgoing(out)
		if err != nil {
			return model.Message{}, false, err
		}
		if replayed {
			cache.putDelivered(out, old.DeliveryID, old.Text, old.CreatedAt)
			return old, true, nil
		}
		if time.Since(rec.At) <= outboundPendingGrace {
			return model.Message{}, false, ErrMessageDeliveryUncertain
		}
		cache.drop(out.EventID)
		return model.Message{}, false, nil
	}
	old, replayed, err := s.replayOutgoing(out)
	if err != nil {
		return model.Message{}, false, err
	}
	if !replayed {
		return model.Message{}, false, nil
	}
	cache.putDelivered(out, old.DeliveryID, old.Text, old.CreatedAt)
	return old, true, nil
}

func (s *Server) postRequest(out outgoingMessage) PostMessageRequest {
	return PostMessageRequest{
		ToParticipantID: out.To, From: out.From, Kind: out.Kind, EventID: out.EventID,
		ReplyTo: out.ReplyTo, InReplyTo: out.InReplyTo, FactRefs: out.FactRefs,
		Interrupt: out.Interrupt, Chain: out.Chain, Text: out.Text,
	}
}

func (s *Server) sendOutgoingWithStatus(ctx context.Context, out outgoingMessage) (model.Message, bool, error) {
	if s.PostMessage == nil {
		return model.Message{}, false, ErrMessageTransportUnavailable
	}
	out.To = strings.TrimSpace(out.To)
	out.From = strings.TrimSpace(out.From)
	out.Kind = strings.TrimSpace(out.Kind)
	out.Text = strings.TrimSpace(out.Text)
	out.InReplyTo = strings.TrimSpace(out.InReplyTo)
	out.ReplyTo = strings.TrimSpace(out.ReplyTo)
	if out.RequestText != "" {
		out.RequestText = strings.TrimSpace(out.RequestText)
	}
	if out.To == "" || out.From == "" || out.Text == "" {
		return model.Message{}, false, fmt.Errorf("消息缺少收件人、发件人或正文")
	}
	out.EventID = strings.TrimSpace(out.EventID)
	if out.EventID == "" {
		out.EventID = store.NewID("m")
		started := time.Now().UTC()
		ioaID, err := s.PostMessage(ctx, s.postRequest(out))
		if err != nil {
			return model.Message{}, false, err
		}
		s.Metrics.MessageStage("sent", "", []string{ioaID}, started)
		return outboundMessage(out, ioaID, time.Now().UTC()), true, nil
	}

	cache := outboundCacheForServer(s)
	unlock := cache.lockEvent(out.EventID)
	defer unlock()

	if rec, ok := cache.get(out.EventID); ok {
		if !outboundRecordMatches(rec, out) {
			return model.Message{}, false, store.ErrIdempotencyConflict
		}
		if rec.State == outboundStateDelivered {
			return outboundMessageFromRecord(rec), false, nil
		}
		old, replayed, err := s.replayOutgoing(out)
		if err != nil {
			return model.Message{}, false, err
		}
		if replayed {
			cache.putDelivered(out, old.DeliveryID, old.Text, old.CreatedAt)
			return old, false, nil
		}
		if time.Since(rec.At) <= outboundPendingGrace {
			return model.Message{}, false, ErrMessageDeliveryUncertain
		}
		cache.drop(out.EventID)
	} else {
		old, replayed, err := s.replayOutgoing(out)
		if err != nil {
			return model.Message{}, false, err
		}
		if replayed {
			cache.putDelivered(out, old.DeliveryID, old.Text, old.CreatedAt)
			return old, false, nil
		}
	}

	now := time.Now().UTC()
	cache.putPending(out, now)
	ioaID, err := s.PostMessage(ctx, s.postRequest(out))
	if err != nil {
		cache.drop(out.EventID)
		return model.Message{}, false, err
	}
	s.Metrics.MessageStage("sent", "", []string{ioaID}, now)
	cache.putDelivered(out, ioaID, out.Text, now)
	return outboundMessage(out, ioaID, now), true, nil
}

func (s *Server) writeOutboundError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrIdempotencyConflict):
		writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "code": "message_idempotency_conflict"})
	case errors.Is(err, ErrMessageTransportUnavailable):
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error(), "code": "message_transport_unavailable"})
	case errors.Is(err, ErrMessageDeliveryUncertain):
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error(), "code": "message_delivery_uncertain"})
	default:
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error(), "code": "message_write_failed"})
	}
}

func (s *Server) replayOutgoing(out outgoingMessage) (model.Message, bool, error) {
	native, ok := s.nativeMessageByID(out.EventID)
	if !ok || strings.TrimSpace(native.EventID) != out.EventID {
		return model.Message{}, false, nil
	}
	if native.From != out.From || native.To != out.To {
		return model.Message{}, false, store.ErrIdempotencyConflict
	}
	if native.Kind != out.Kind || !sameStrings(native.FactRefs, out.FactRefs) {
		return model.Message{}, false, store.ErrIdempotencyConflict
	}
	if out.RequestText != "" {
		if !sameAnnotatedRequestText(native.Text, out.RequestText, out.FactRefs) {
			return model.Message{}, false, store.ErrIdempotencyConflict
		}
	} else if native.Text != out.Text {
		return model.Message{}, false, store.ErrIdempotencyConflict
	}
	if strings.TrimSpace(native.InReplyTo) != strings.TrimSpace(out.InReplyTo) {
		return model.Message{}, false, store.ErrIdempotencyConflict
	}
	if strings.TrimSpace(native.ReplyTo) != strings.TrimSpace(out.ReplyTo) ||
		native.Interrupt != out.Interrupt ||
		!sameStrings(native.Chain, out.Chain) ||
		(native.Kind == model.MessageResult) != out.TaskResult {
		return model.Message{}, false, store.ErrIdempotencyConflict
	}
	now := time.Now().UTC()
	return model.Message{
		ID:                out.EventID,
		EventID:           out.EventID,
		DeliveryID:        native.IOAMessageID,
		FromParticipantID: native.From,
		ToParticipantID:   native.To,
		Kind:              native.Kind,
		Text:              native.Text,
		FactRefs:          native.FactRefs,
		InReplyTo:         native.InReplyTo,
		Status:            model.MessageAccepted,
		DeliveryPath:      "ioa",
		CreatedAt:         now,
		UpdatedAt:         now,
	}, true, nil
}

func sameStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	seen := make(map[string]int, len(a))
	for _, value := range a {
		seen[value]++
	}
	for _, value := range b {
		seen[value]--
		if seen[value] < 0 {
			return false
		}
	}
	return true
}

func sentStatus(created bool) int {
	if created {
		return http.StatusAccepted
	}
	return http.StatusOK
}
