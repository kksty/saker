package store

import (
	"errors"
	"strings"
)

func (s *Store) NativeInboxCursor(participant string) string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db.Memory == nil || participant == "" {
		return ""
	}
	return s.db.Memory.NativeInbox[participant]
}

func (s *Store) SetNativeInboxCursor(participant, ioaMessageID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	participant = strings.TrimSpace(participant)
	ioaMessageID = strings.TrimSpace(ioaMessageID)
	if participant == "" || ioaMessageID == "" {
		return errors.New("原生命名收件游标需要参与者与 IOA 消息 id")
	}
	if s.db.Memory == nil {
		return errors.New("账本没有 memory，无法记录原生命名收件游标")
	}
	if s.db.Memory.NativeInbox[participant] == ioaMessageID {
		return nil
	}
	mem := *s.db.Memory
	mem.NativeInbox = make(map[string]string, len(s.db.Memory.NativeInbox)+1)
	for p, id := range s.db.Memory.NativeInbox {
		mem.NativeInbox[p] = id
	}
	mem.NativeInbox[participant] = ioaMessageID
	s.db.Memory = &mem
	return s.flushNoRev("memory")
}
