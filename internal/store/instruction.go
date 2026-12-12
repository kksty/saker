package store

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/kksty/saker/internal/collab"
	"github.com/kksty/saker/internal/model"
)

var (
	ErrInstructionConflict = errors.New("指令版本或幂等键冲突")
	ErrInstructionNotFound = errors.New("指令不存在")
	ErrInstructionInvalid  = errors.New("指令请求无效")
)

const MaxInstructionRunes = 4000
const MaxActiveInstructionBytes = 64 << 10

// ApplicableInstructions selects the active project instructions plus the ones
// bound to intentID. Project-level rows apply to every member; an intent-bound
// row applies to that intent only, so a peer never reads another direction's
// constraint through this function.
func ApplicableInstructions(db DB, intentID string) []model.Instruction {
	out := []model.Instruction{}
	for _, in := range db.Instructions {
		if in.State != model.InstructionActive {
			continue
		}
		if in.IntentID == "" || (intentID != "" && in.IntentID == intentID) {
			out = append(out, in)
		}
	}
	return out
}

// allActiveInstructions is the commander's view: every active row, project-wide
// and intent-bound. The commander judges the whole project, so a constraint an
// operator bound to one direction is still part of what must be honoured.
func allActiveInstructions(db DB) []model.Instruction {
	out := []model.Instruction{}
	for _, in := range db.Instructions {
		if in.State == model.InstructionActive {
			out = append(out, in)
		}
	}
	return out
}

func InstructionAppliesTo(_ DB, in model.Instruction, intentID string) bool {
	if in.IntentID == "" {
		return true
	}
	return in.IntentID == intentID
}

func instructionVersions(rows []model.Instruction) map[string]uint64 {
	out := map[string]uint64{}
	for _, in := range rows {
		out[in.ID] = in.Version
	}
	return out
}

func (s *Store) Instructions() []model.Instruction {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]model.Instruction{}, s.db.Instructions...)
}

func (s *Store) CreateInstruction(in model.Instruction) (model.Instruction, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	in.Text, in.IdempotencyKey = strings.TrimSpace(in.Text), strings.TrimSpace(in.IdempotencyKey)
	if in.Text == "" || len([]rune(in.Text)) > MaxInstructionRunes || in.IdempotencyKey == "" || in.CreatedBy == "" {
		return model.Instruction{}, false, fmt.Errorf("%w：需要作者、幂等键和 1–4000 字的正文", ErrInstructionInvalid)
	}
	// CreatedBy is stamped by the caller, so checking it here would only stop
	// honest mistakes. What actually keeps a model from writing its own durable
	// instruction is the call-site set: TestOnlyOperatorHandlersWriteInstructions
	// pins CreateInstruction's non-test callers to the two operator handlers.
	for _, old := range s.db.Instructions {
		if old.CreatedBy == in.CreatedBy && old.IdempotencyKey == in.IdempotencyKey {
			// Compare the original request, not the subsequently revised text.
			for _, c := range s.db.Memory.History {
				if c.Kind == "instruction" && c.ID == old.ID && c.Version == 1 {
					var original DB
					if err := appendRow(&original, "instruction", c.Value); err != nil {
						return model.Instruction{}, false, err
					}
					o := original.Instructions[0]
					// The original request is text plus scope plus provenance;
					// the same sentence sent twice with a different scope or a
					// different source message is a different record.
					if o.Text == in.Text && o.IntentID == in.IntentID &&
						o.SourceMessageID == in.SourceMessageID {
						return old, false, nil
					}
					return model.Instruction{}, false, ErrInstructionConflict
				}
			}
			return model.Instruction{}, false, ErrInstructionConflict
		}
	}
	if in.IntentID != "" {
		if _, ok := s.intentLocked(in.IntentID); !ok {
			return model.Instruction{}, false, fmt.Errorf("%w：作用域意图不存在", ErrInstructionInvalid)
		}
	}
	if err := s.instructionCapacityLocked("", in.Text, in.IntentID); err != nil {
		return model.Instruction{}, false, err
	}
	now := time.Now()
	in.ID, in.Version, in.State, in.CreatedAt, in.UpdatedAt = s.uniqueIDLocked("instruction"), 1, model.InstructionActive, now, now
	s.db.Instructions = append(s.db.Instructions, in)
	s.noteInstructionNoticeLocked(in)
	if err := s.flush("instruction", "run"); err != nil {
		return model.Instruction{}, false, err
	}
	return in, true, nil
}

func (s *Store) instructionCapacityLocked(except, text, target string) error {
	// Include reference/scope/version framing so many short instructions cannot
	// bypass the context capacity merely by keeping their bodies tiny.
	n := len(text) + len(target) + 256
	for _, in := range s.db.Instructions {
		if in.ID != except && in.State == model.InstructionActive {
			n += len(in.Text) + len(in.IntentID) + 256
		}
	}
	if n > MaxActiveInstructionBytes {
		return fmt.Errorf("%w：有效指令上下文合计超过 64 KiB（含正文与条目开销），请先整理或撤销旧指令；未保存或截断", ErrInstructionInvalid)
	}
	return nil
}

// Scope and provenance are immutable. Changing scope requires a new instruction.
func (s *Store) UpdateInstruction(id string, version uint64, text, state string) (model.Instruction, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	text = strings.TrimSpace(text)
	if state != model.InstructionActive && state != model.InstructionRevoked {
		return model.Instruction{}, fmt.Errorf("%w：状态只能是 active 或 revoked", ErrInstructionInvalid)
	}
	if text == "" || len([]rune(text)) > MaxInstructionRunes {
		return model.Instruction{}, fmt.Errorf("%w：正文应为 1–4000 字", ErrInstructionInvalid)
	}
	for i, old := range s.db.Instructions {
		if old.ID != id {
			continue
		}
		if old.Version != version {
			return model.Instruction{}, ErrInstructionConflict
		}
		if old.State == state && old.Text == text {
			return old, nil
		}
		if state == model.InstructionActive {
			if err := s.instructionCapacityLocked(id, text, old.IntentID); err != nil {
				return model.Instruction{}, err
			}
		}
		old.Text, old.State, old.UpdatedAt, old.Version = text, state, time.Now(), old.Version+1
		s.db.Instructions[i] = old
		s.noteInstructionNoticeLocked(old)
		if err := s.flush("instruction", "run"); err != nil {
			return model.Instruction{}, err
		}
		return old, nil
	}
	return model.Instruction{}, ErrInstructionNotFound
}

func (s *Store) runOwnsInstructionsLocked(run *model.Run) bool {
	if run.Status != model.RunRunning {
		return false
	}
	if run.Purpose == "commander" {
		return true
	}
	in, ok := s.intentLocked(run.IntentID)
	return ok && in.RunID == run.ID && in.Status == model.StatusRunning
}

// The commander's input is frozen before the turn, just as PrepareRunInput
// freezes an executor's input. These maps record preparation, not a read receipt.
func (s *Store) PrepareCommanderInstructions(runID string) ([]model.Instruction, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.db.Runs {
		r := &s.db.Runs[i]
		if r.ID != runID {
			continue
		}
		if r.Purpose != "commander" || !s.runOwnsInstructionsLocked(r) {
			return nil, fmt.Errorf("指挥官运行已结束")
		}
		rows := allActiveInstructions(s.db)
		r.InstructionVersions = instructionVersions(rows)
		if err := s.flushNoRev("run"); err != nil {
			return nil, err
		}
		return rows, nil
	}
	return nil, fmt.Errorf("运行不存在")
}

// PreparePurposeInput freezes constraints and source data for auxiliary runs.
// A review follows its fact's subtree; a project report sees all scoped rules
// with their scope labels, since its source spans multiple directions.
func (s *Store) PreparePurposeInput(runID string) (DB, []model.Instruction, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.db.Runs {
		r := &s.db.Runs[i]
		if r.ID != runID {
			continue
		}
		if r.Status != model.RunRunning || (r.Purpose != "verifier" && r.Purpose != "report") {
			return DB{}, nil, fmt.Errorf("辅助运行已结束或用途不符")
		}
		var rows []model.Instruction
		r.InstructionVersions = instructionVersions(rows)
		if err := s.flushNoRev("run"); err != nil {
			return DB{}, nil, err
		}
		return s.db.clone(), rows, nil
	}
	return DB{}, nil, fmt.Errorf("运行不存在")
}

// noteInstructionNoticeLocked records, on every live run that reads this
// instruction, which version it must have seen before acknowledging. The notice
// body is an IOA record written by the API; the ledger keeps no message row.
// Commander runs see every instruction; an executor run sees only the rows that
// apply to its intent (project-wide or bound to it), so a peer is never told to
// acknowledge a constraint it cannot read.
func (s *Store) noteInstructionNoticeLocked(in model.Instruction) {
	for i := range s.db.Runs {
		r := &s.db.Runs[i]
		if !s.runOwnsInstructionsLocked(r) {
			continue
		}
		if r.Purpose != "commander" && !InstructionAppliesTo(s.db, in, r.IntentID) {
			continue
		}
		if r.InstructionNotices == nil {
			r.InstructionNotices = map[string]uint64{}
		}
		r.InstructionNotices[in.ID] = in.Version
	}
}

// InstructionNoticeTargets is the participant set the API writes one instruction
// notice to: the commander, plus every participant whose run is live and whose
// intent the instruction applies to. A participant with no live run reads the
// row in its next task book instead. The notice carries the id, version and read
// address only, never the body.
func (s *Store) InstructionNoticeTargets(in model.Instruction) []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := []string{collab.CommanderID}
	seen := map[string]bool{}
	for _, r := range s.db.Runs {
		if r.Status != model.RunRunning || r.Purpose == "commander" {
			continue
		}
		intent, ok := s.intentLocked(r.IntentID)
		if !ok || intent.RunID != r.ID || intent.Status != model.StatusRunning {
			continue
		}
		if !InstructionAppliesTo(s.db, in, r.IntentID) {
			continue
		}
		to := collab.ParticipantID(r.IntentID)
		if seen[to] {
			continue
		}
		seen[to] = true
		out = append(out, to)
	}
	return out
}

func (s *Store) AcknowledgeInstruction(runID, instructionID string, version uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.db.Runs {
		r := &s.db.Runs[i]
		if r.ID != runID {
			continue
		}
		if !s.runOwnsInstructionsLocked(r) {
			return fmt.Errorf("%w：运行不再拥有该意图", ErrInstructionConflict)
		}
		if version == 0 || (r.InstructionVersions[instructionID] != version && r.InstructionNotices[instructionID] != version) {
			return ErrInstructionConflict
		}
		for _, in := range s.db.Instructions {
			if in.ID != instructionID {
				continue
			}
			if in.Version != version {
				return ErrInstructionConflict
			}
			if r.InstructionAcks == nil {
				r.InstructionAcks = map[string]uint64{}
			}
			if r.InstructionAcks[instructionID] == version {
				return nil
			}
			r.InstructionAcks[instructionID] = version
			return s.flushNoRev("run")
		}
		return ErrInstructionNotFound
	}
	return fmt.Errorf("运行不存在")
}
