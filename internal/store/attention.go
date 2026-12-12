package store

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/kksty/saker/internal/model"
)

// AttentionReason is a recorded reason to offer a GLOBAL decision opportunity.
// It does not decide strategy or infer intent from titles/model prose.
type AttentionReason struct {
	Code     string `json:"code"`
	Kind     string `json:"kind"`
	ID       string `json:"id"`
	IntentID string `json:"intent_id,omitempty"`
	Seq      uint64 `json:"seq,omitempty"`
	Version  uint64 `json:"version,omitempty"`
	Detail   string `json:"detail"`
}

type AttentionBatch struct {
	Through          uint64            `json:"through"`
	DeliveredThrough uint64            `json:"delivered_through"`
	NativeThrough    uint64            `json:"native_through,omitempty"`
	Local            int               `json:"local_events"`
	More             bool              `json:"more"`
	Reasons          []AttentionReason `json:"reasons"`
}

// CommanderAttention reads the existing durable change journal. A process crash
// or a failed model request cannot lose the demand: only an explicit successful
// delivery advances AttentionThrough. This is independent of context/ack.
func (s *Store) CommanderAttention() AttentionBatch {
	return s.CommanderAttentionAt(time.Now())
}

// CommanderAttentionAt is CommanderAttention with the caller's clock. Retry
// backoff is the only time-dependent part: an unacknowledged context delivery
// is a pending demand only when its schedule says it is due, so the heartbeat
// cannot buy a full global round every tick for the same unacknowledged page.
// CommanderAttention stays the production entry point (real clock); tests walk
// the timeline instead of sleeping.
func (s *Store) CommanderAttentionAt(at time.Time) AttentionBatch {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := AttentionBatch{Reasons: []AttentionReason{}}
	if s.db.Memory == nil {
		return out
	}
	mem := s.db.Memory
	out.Through, out.DeliveredThrough = mem.AttentionThrough, mem.AttentionThrough
	out.NativeThrough = mem.NativeMailSeq
	reasons := map[string]AttentionReason{}
	add := func(key string, c Change, code, detail, intent string) {
		reasons[key] = AttentionReason{Code: code, Kind: c.Kind, ID: c.ID, IntentID: intent, Seq: c.Seq, Version: c.Version, Detail: detail}
	}
	start := sort.Search(len(mem.History), func(i int) bool { return mem.History[i].Seq > mem.AttentionThrough })
	end := min(start+512, len(mem.History))
	out.More = end < len(mem.History)
	// intentsChanged is whether this window holds a change to an intent's row.
	// It is what turns the idle queue below into a demand.
	intentsChanged := false
	for _, c := range mem.History[start:end] {
		out.Through = c.Seq
		intentsChanged = intentsChanged || c.Kind == "intent"
		// Superseded failures/claims do not ask a model to undo a newer holder.
		r, exists := s.records[recordKey(c.Kind, c.ID)]
		if !exists || r.version != c.Version {
			out.Local++
			continue
		}
		switch c.Kind {
		case "goal":
			g := r.value.(model.Goal)
			if c.Operation == "create" && g.CreatedByRun != "" {
				if creator, ok := s.records[recordKey("run", g.CreatedByRun)]; ok {
					run := creator.value.(model.Run)
					if run.Purpose == "commander" && run.Status == model.RunDone {
						out.Local++
						continue
					}
				}
			}
			add("goal:"+c.ID, c, "goal_changed", "目标或完成证明发生变化", "")
		case "document":
			// The start point and the built-in constraints are the operator's
			// words. Nothing runs "for" a document, so no intent can consume this
			// change locally: counting it as a local event meant an edit reached
			// the commander only when some other event happened to buy a round.
			add("document:"+c.ID, c, "document_changed", "项目文档原文发生变化："+documentLabel(c.ID), "")
		case "instruction":
			add("instruction:"+c.ID, c, "instruction_changed", "操作员的持久约束发生变化", "")
		case "intent":
			// A direction's own transitions are local: they belong to the
			// executors who registered, ran, parked or settled it. They do not
			// ask for a global round. The one global signal computed from the
			// rows below is an idle project with unfinished work
			// (project_idle_open_work).
			out.Local++
		case "fact":
			f := r.value.(model.Fact)
			for _, g := range s.db.Goals {
				if g.Met && hasID(g.From, f.ID) && markGoalReceipt(g, s.db.Facts).ReceiptStale {
					add("goal:"+g.ID, c, "goal_support_changed", "完成证明的依据变化，需要重新验收", f.IntentID)
				}
			}
			// A recorded observation is local to the directions that read it.
			// Whether a parked direction's premise is ready is the readiness
			// surface's answer and the board's display, not a wake-up reason.
			out.Local++
		default:
			out.Local++
		}
	}
	if !out.More {
		out.Through = mem.Seq
	}
	// An idle project with unfinished work is the one intent-side demand that
	// needs a global judgement: no executor is running, so no peer can start the
	// next direction, and nothing else will happen until someone looks. The two
	// shapes are queued work and an open goal the receipt does not stand for —
	// the reading needsAttention uses. With the last run over, an open goal used
	// to produce no reason at all: the project stopped until the operator woke
	// it, although the commander's contract hands it exactly this state.
	//
	// The rows are current, but the demand is only raised in the window that
	// holds a change to an intent's row: a registration, a rewrite, a reopen or
	// a park, and a run's start and end too (run rows are not in the journal, so
	// a run reaches this window through its intent's row). The reason is
	// delivered with that window and consumed with its cursor, so one idle
	// episode asks once and the next change asks again. Derived from the rows
	// alone it outlived the window that raised it: every read after the cursor
	// had passed that change recomputed it, and each heartbeat bought the same
	// round on an idle project until the ledger moved.
	queued, failed := 0, []string{}
	busy := false
	for _, in := range s.db.Intents {
		if in.Status == model.StatusRunning || in.Status == model.StatusWaiting {
			busy = true
		}
		if in.Status != model.StatusPending || in.StoppedBy != "" || in.Wait != nil {
			continue
		}
		queued++
		if reason := clipEventText(in.StoppedReason, 120); reason != "" {
			failed = append(failed, reason)
		}
	}
	openGoal, goalOpen := GoalOpenForAttention(s.attentionGoals())
	if (queued > 0 || goalOpen) && !busy && intentsChanged {
		var parts []string
		if queued > 0 {
			text := fmt.Sprintf("%d 条待派发意图", queued)
			if len(failed) > 0 {
				text += fmt.Sprintf("；其中 %d 条上一轮失败：%s", len(failed), strings.Join(failed, "；"))
			}
			parts = append(parts, text)
		}
		if goalOpen {
			parts = append(parts, "目标未达成"+goalLabel(openGoal))
		}
		parts = append(parts, "当前没有 running 或 waiting 的意图")
		reasons["project_idle"] = AttentionReason{
			Code: "project_idle_open_work", Kind: "intent", ID: "project_idle",
			Detail: strings.Join(parts, "；"),
		}
	}
	// Explicit requests reach the commander through IOA: the hub's observer
	// records a native_request reason for saved mail (below). There is no ledger
	// message queue to scan here.
	if d, ok := mem.Deliveries["commander"]; ok && deliveryDue(d, at) {
		detail := "上一轮工作上下文尚未确认，保留原交付重试"
		if d.Attempts > 0 {
			detail = fmt.Sprintf("工作上下文尚未确认（已展示 %d 次），按退避重试原交付", d.Attempts)
		}
		reasons["context:"+d.ID] = AttentionReason{Code: "context_unacknowledged", Kind: "context", ID: d.ID, Detail: detail}
	}
	if mem.NativeMailSeq > mem.NativeMailThrough {
		reasons["native:"+mem.NativeMailID] = AttentionReason{Code: "native_request", Kind: "native_message", ID: mem.NativeMailID, Version: mem.NativeMailSeq, Detail: "原生邮箱有明确发给指挥官的消息；正文仍由 harness 读取"}
	}
	for _, v := range reasons {
		out.Reasons = append(out.Reasons, v)
	}
	sort.Slice(out.Reasons, func(i, j int) bool {
		if out.Reasons[i].Seq == out.Reasons[j].Seq {
			return out.Reasons[i].ID < out.Reasons[j].ID
		}
		return out.Reasons[i].Seq < out.Reasons[j].Seq
	})
	return out
}

// attentionGoals is the current goal rows with the read-side receipt marks the
// Goals() accessor computes. The caller holds the read lock; Goals() would take
// it again.
func (s *Store) attentionGoals() []model.Goal {
	out := make([]model.Goal, len(s.db.Goals))
	for i, g := range s.db.Goals {
		out[i] = markGoalReceipt(detachGoal(g), s.db.Facts)
	}
	return out
}

// goalLabel renders the goal a notice names: its statement (clipped) and id. An
// older row may carry only a quantified target, and a row with neither is still
// identified by its id.
func goalLabel(g model.Goal) string {
	text := strings.TrimSpace(g.Statement)
	if text == "" {
		text = strings.TrimSpace(g.QuantifiedTarget)
	}
	if text == "" {
		return "（" + g.ID + "）"
	}
	return "：" + clipEventText(text, 80) + "（" + g.ID + "）"
}

// BlindSpotsUnwaived reports whether any open, met goal still carries a
// Coverage.BlindSpots key that its declared CoverageScope did not waive. It is
// a stop line, not a dispatch gate: the goal may be stamped, but the declared
// surface is not closed until the operator either tests the cell or names its
// Key in Waivers, so auto-pause must wait for one more decision round.
//
// Goals without a CoverageScope — every goal written before the field existed —
// keep the old behaviour exactly: a met goal is finished. Duplicate blind-spot
// rows are harmless: the answer is a boolean and waiving a key covers it once.
func BlindSpotsUnwaived(goals []model.Goal) bool {
	for _, g := range goals {
		if g.Closed || !g.Met || g.CoverageScope == nil || g.Coverage == nil {
			continue
		}
		waived := make(map[string]bool, len(g.CoverageScope.Waivers))
		for _, k := range g.CoverageScope.Waivers {
			waived[k] = true
		}
		for _, bs := range g.Coverage.BlindSpots {
			if !waived[bs.Key] {
				return true
			}
		}
	}
	return false
}

// GoalOpenForAttention names the first goal that keeps the project from being
// finished: not closed, and either not met, its receipt stale, or the declared
// surface still has an unwaived blind spot. It is the same reading the decider's
// needsAttention uses, so "the project is idle with unfinished work" and "the
// commander should look" cannot drift apart.
func GoalOpenForAttention(goals []model.Goal) (model.Goal, bool) {
	unwaived := BlindSpotsUnwaived(goals)
	for _, g := range goals {
		if !g.Closed && (!g.Met || g.ReceiptStale || unwaived) {
			return g, true
		}
	}
	return model.Goal{}, false
}

// documentLabel names the project document behind a history row. An unknown
// kind keeps its raw name: a mapping bug must stay visible, not be mislabeled.
func documentLabel(kind string) string {
	switch kind {
	case DocumentScope:
		return "起点"
	case DocumentConstraints:
		return "内置约束"
	}
	return kind
}

func hasID(ids []string, want string) bool {
	for _, id := range ids {
		if id == want {
			return true
		}
	}
	return false
}

// AdvanceCommanderAttention records delivery, not understanding, fact ACK or
// external execution. Events written after through remain pending.
func (s *Store) AdvanceCommanderAttention(through uint64) error {
	return s.CompleteCommanderAttention(AttentionBatch{Through: through})
}

func (s *Store) CompleteCommanderAttention(batch AttentionBatch) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db.Memory == nil {
		return nil
	}
	if batch.Through > s.db.Memory.Seq || batch.NativeThrough > s.db.Memory.NativeMailSeq {
		return fmt.Errorf("attention checkpoint is ahead of the ledger")
	}
	mem := *s.db.Memory
	if batch.Through <= mem.AttentionThrough && batch.NativeThrough <= mem.NativeMailThrough {
		return nil
	}
	mem.AttentionThrough = max(mem.AttentionThrough, batch.Through)
	mem.NativeMailThrough = max(mem.NativeMailThrough, batch.NativeThrough)
	s.db.Memory = &mem
	return s.flushNoRev("memory")
}

// NoteCommanderNativeMail persists scheduling demand, never a second mailbox,
// read receipt or fact. A later native message cannot be consumed by an old round.
func (s *Store) NoteCommanderNativeMail(id string) error {
	return s.NoteCommanderNativeMailAt(id, "", 0)
}

// NoteCommanderNativeMailAt atomically records demand and the observer's
// durable sequence. Replaying an older callback cannot wake a consumed round.
func (s *Store) NoteCommanderNativeMailAt(id, observer string, seq int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if id == "" || s.db.Memory == nil {
		return fmt.Errorf("native mail requires an identity and memory")
	}
	mem := *s.db.Memory
	if observer != "" {
		if seq <= 0 {
			return fmt.Errorf("native mail observer requires a positive sequence")
		}
		if mem.NativeMailCursors[observer] >= seq {
			return nil
		}
		mem.NativeMailCursors = make(map[string]int64, len(s.db.Memory.NativeMailCursors)+1)
		for source, through := range s.db.Memory.NativeMailCursors {
			mem.NativeMailCursors[source] = through
		}
		mem.NativeMailCursors[observer] = seq
	} else if mem.NativeMailID == id {
		return nil
	}
	mem.NativeMailID = id
	mem.NativeMailSeq++
	s.db.Memory = &mem
	return s.flushNoRev("memory")
}
