package api

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	modelpkg "github.com/kksty/saker/internal/model"
)

const operatorActionsFile = "operator-actions.jsonl"

type operatorAction struct {
	At          time.Time `json:"at"`
	Action      string    `json:"action"`
	GoalID      string    `json:"goal_id"`
	By          string    `json:"by"`
	Note        string    `json:"note,omitempty"`
	EvidenceID  string    `json:"evidence_id,omitempty"`
	From        []string  `json:"from,omitempty"`
	MetByRun    string    `json:"met_by_run_id,omitempty"`
	StampedBy   string    `json:"stamped_by,omitempty"`
	StampedAt   string    `json:"stamped_at,omitempty"`
	StampedNote string    `json:"stamped_note,omitempty"`
}

var operatorActionMu sync.Mutex

func (s *Server) recordOperatorAction(a operatorAction) error {
	if s == nil || strings.TrimSpace(s.DataDir) == "" {
		return errors.New("没有项目数据目录：操作员审计无法落盘")
	}
	a.At = time.Now()
	line, err := json.Marshal(a)
	if err != nil {
		return err
	}
	line = append(line, '\n')

	operatorActionMu.Lock()
	defer operatorActionMu.Unlock()
	if err := os.MkdirAll(s.DataDir, 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(s.DataDir, operatorActionsFile),
		os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(line); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

func stampedGoalAction(g modelpkg.Goal) operatorAction {
	return operatorAction{
		Action:     "goal_met",
		GoalID:     g.ID,
		By:         "operator",
		Note:       g.Note,
		EvidenceID: g.EvidenceID,
		From:       g.From,
		MetByRun:   g.MetByRun,
	}
}
