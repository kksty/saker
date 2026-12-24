package store

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

type CommanderDeadline struct {
	DueAt    time.Time `json:"due_at"`
	Note     string    `json:"note,omitempty"`
	SetAt    time.Time `json:"set_at"`
	SetByRun string    `json:"set_by_run,omitempty"`
}

const CommanderDeadlineNoteLimit = 200

func (s *Store) CommanderDeadline() (CommanderDeadline, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.db.Memory == nil || s.db.Memory.CommanderDeadline == nil {
		return CommanderDeadline{}, false
	}
	return *s.db.Memory.CommanderDeadline, true
}

func (s *Store) SetCommanderDeadline(due time.Time, note, runID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db.Memory == nil {
		return fmt.Errorf("指挥官截止时间需要账本")
	}
	if due.IsZero() {
		return fmt.Errorf("截止时间不能为空")
	}
	note = strings.TrimSpace(note)
	if utf8.RuneCountInString(note) > CommanderDeadlineNoteLimit {
		return fmt.Errorf("备注不能超过 %d 个字符", CommanderDeadlineNoteLimit)
	}
	mem := *s.db.Memory
	mem.CommanderDeadline = &CommanderDeadline{
		DueAt: due, Note: note, SetAt: time.Now(), SetByRun: strings.TrimSpace(runID),
	}
	s.db.Memory = &mem
	return s.flushNoRev("memory")
}

func (s *Store) ClearCommanderDeadline() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db.Memory == nil || s.db.Memory.CommanderDeadline == nil {
		return nil
	}
	mem := *s.db.Memory
	mem.CommanderDeadline = nil
	s.db.Memory = &mem
	return s.flushNoRev("memory")
}
