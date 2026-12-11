package aopexec

import (
	"sort"
	"strconv"
	"strings"

	"google.golang.org/protobuf/proto"

	pb "github.com/kksty/saker/internal/aop/pb"
	types "github.com/kksty/saker/internal/aop/types"
	"github.com/kksty/saker/internal/executor"
)

// Subagent observation.
//
// The Hub archives a child session's events on its parent's timeline, so the
// run's existing WatchEvents subscription already receives them. They carry
// the child's own session and turn ids; the SessionStarted event carries the
// parent session, the parent tool call and the delegation mode. This file turns
// that stream into one observation record per child and a usage subtotal, so
// the run's total includes the work its subagents spent without inventing a
// second ledger run or a parallel queue.
//
// Boundaries:
//   - Only a child whose SessionStarted names a parent tool call seen in this
//     turn is accepted. A child from an earlier turn of a long session is not
//     rebound to this run.
//   - Events are deduped by the executor's own stream (no reconnect handling
//     here); the durable projection (internal/api observation.go) resumes from
//     the settle cursor and dedupes by event identity.
//   - A child's message/status never overwrites the parent's last message,
//     context pressure or stop reason; only its usage and terminal state are
//     folded into the run.
//   - Usage is kept per turn, keyed by (turn id, generation). A late terminal
//     can then replace the turn it belongs to instead of adding a second copy,
//     and a reused turn id starts a new generation instead of overwriting the
//     previous execution's total.

type childUsage struct {
	tokens     int
	input      int
	output     int
	cached     int
	cacheWrite int
	requests   int
	missing    int
	known      bool
}

// addEvent accumulates per-call usage. A turn final is handled by setFinal.
func (u *childUsage) addEvent(ev executor.Event) {
	u.tokens += ev.Tokens
	u.input += ev.InputTokens
	u.output += ev.OutputTokens
	u.cached += ev.CachedInputTokens
	u.cacheWrite += ev.CacheWriteTokens
	u.requests += ev.UsageRequests
	u.missing += ev.UsageMissing
	u.known = u.known || usageReported(ev)
}

// setFinal replaces the running sum for one turn with the harness's final
// usage payload. An absent payload keeps the observed per-call sum.
func (u *childUsage) setFinal(ev executor.Event) {
	u.tokens = ev.Tokens
	u.input = ev.InputTokens
	u.output = ev.OutputTokens
	u.cached = ev.CachedInputTokens
	u.cacheWrite = ev.CacheWriteTokens
	if ev.UsageRequests > 0 {
		u.requests, u.missing = ev.UsageRequests, ev.UsageMissing
		u.known = ev.UsageMissing < ev.UsageRequests
		return
	}
	if u.requests == 0 && usageReported(ev) {
		u.requests = 1
	}
	u.known = u.known || usageReported(ev)
}

// merge adds another accumulator (a finished turn or another child).
func (u *childUsage) merge(other childUsage) {
	u.tokens += other.tokens
	u.input += other.input
	u.output += other.output
	u.cached += other.cached
	u.cacheWrite += other.cacheWrite
	u.requests += other.requests
	u.missing += other.missing
	u.known = u.known || other.known
}

func usageReported(ev executor.Event) bool {
	return ev.UsageRequests > 0 || ev.Tokens > 0 || ev.InputTokens > 0 || ev.OutputTokens > 0 || ev.CachedInputTokens > 0 || ev.CacheWriteTokens > 0
}

// childTurn is one turn of one child session. The map key is its TurnKey, so a
// reused id with a higher generation is a different entry.
type childTurn struct {
	id      string
	gen     int
	usage   childUsage
	ended   bool
	started bool
}

// childSession is one subagent observed under the current run. turns holds
// every turn seen; current names the one whose usage events are still arriving.
type childSession struct {
	SessionID        string
	ParentToolCallID string
	RunMode          string
	ContextMode      string
	TurnID           string
	Ended            bool
	// Closed is the session-level terminal. Waiting for it (rather than only
	// the turn terminal) keeps the child's session_ended in the journal; it is
	// also what "the child session is gone" means.
	Closed  bool
	turns   map[string]*childTurn
	current *childTurn
}

// turnFor returns the open turn for an id, or opens the next generation when
// that id already ended. Generation is max(existing)+1, so a re-delivered
// terminal keeps replacing its own turn instead of minting a new one.
func (c *childSession) turnFor(turnID string) *childTurn {
	if c.turns == nil {
		c.turns = map[string]*childTurn{}
	}
	if turnID == "" && c.current != nil {
		// An event without a turn id belongs to the turn in flight; opening an
		// anonymous second turn would split one execution's usage in two.
		return c.current
	}
	if c.current != nil && c.current.id == turnID && !c.current.ended {
		return c.current
	}
	for _, t := range c.turns {
		if t.id == turnID && !t.ended {
			c.current = t
			return t
		}
	}
	gen := 0
	for _, t := range c.turns {
		if t.id == turnID && t.gen >= gen {
			gen = t.gen + 1
		}
	}
	t := &childTurn{id: turnID, gen: gen}
	c.turns[t.key()] = t
	c.current = t
	return t
}

func (t *childTurn) key() string { return t.id + "#" + strconv.Itoa(t.gen) }

// generationFor reports which execution of a turn an event belongs to after it
// was observed. It never creates a turn: an unknown id stays generation 0.
func (c *childSession) generationFor(turnID string) int {
	if c == nil {
		return 0
	}
	if c.current != nil && c.current.id == turnID {
		return c.current.gen
	}
	gen := -1
	for _, t := range c.turns {
		if t.id == turnID && t.gen > gen {
			gen = t.gen
		}
	}
	if gen < 0 {
		return 0
	}
	return gen
}

// observe folds one child event into its turn. A Start after the same id's
// terminal opens the next generation; a terminal without a Start is accepted as
// generation 0 so a truncated stream still records what it saw.
func (c *childSession) observe(ev executor.Event) {
	if c == nil {
		return
	}
	switch ev.Kind {
	case executor.KindTurnStart:
		t := c.turnFor(ev.TurnID)
		t.started = true
		c.TurnID = ev.TurnID
		c.Ended = false
	case executor.KindUsage:
		c.turnFor(ev.TurnID).usage.addEvent(ev)
	case executor.KindTurnEnd:
		t := c.turnFor(ev.TurnID)
		if usageReported(ev) {
			t.usage.setFinal(ev)
		}
		t.ended = true
		if ev.TurnID != "" {
			c.TurnID = ev.TurnID
		}
		c.Ended = true
	case executor.KindSessionEnd:
		c.Ended = true
		c.Closed = true
	}
}

// snapshot reports the child's current best total and terminal state. Every
// turn is included, in flight or not, so a stream that dies mid-child keeps
// what it observed; Ended says whether the harness reported a terminal.
func (c *childSession) snapshot() executor.ChildSession {
	total := childUsage{}
	turns := make([]executor.ChildTurn, 0, len(c.turns))
	keys := make([]string, 0, len(c.turns))
	for key := range c.turns {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := c.turns[keys[i]], c.turns[keys[j]]
		if a.id != b.id {
			return a.id < b.id
		}
		return a.gen < b.gen
	})
	for _, key := range keys {
		t := c.turns[key]
		total.merge(t.usage)
		turns = append(turns, executor.ChildTurn{
			ID: t.id, Generation: t.gen, Ended: t.ended,
			Usage: executor.ChildUsage{
				Tokens: t.usage.tokens, InputTokens: t.usage.input, OutputTokens: t.usage.output,
				CachedInputTokens: t.usage.cached, CacheWriteTokens: t.usage.cacheWrite,
				UsageRequests: t.usage.requests, UsageMissing: t.usage.missing, UsageKnown: t.usage.known,
			},
		})
	}
	return executor.ChildSession{
		SessionID:        c.SessionID,
		ParentToolCallID: c.ParentToolCallID,
		RunMode:          c.RunMode,
		ContextMode:      c.ContextMode,
		Ended:            c.Ended || c.Closed,
		Closed:           c.Closed,
		Turns:            turns,
		Usage: executor.ChildUsage{
			Tokens: total.tokens, InputTokens: total.input, OutputTokens: total.output,
			CachedInputTokens: total.cached, CacheWriteTokens: total.cacheWrite,
			UsageRequests: total.requests, UsageMissing: total.missing, UsageKnown: total.known,
		},
	}
}

// childrenActivity is the run's observed subagent state: a child with an open
// turn is active, every observed child finished its last turn is ended, and no
// child at all is empty (the run never delegated). It is a state derived from
// the children themselves, so it cannot drift from their events.
func childrenActivity(children map[string]*childSession) string {
	if len(children) == 0 {
		return ""
	}
	seen := false
	for _, child := range children {
		if child == nil {
			continue
		}
		seen = true
		if !child.Closed && !child.Ended {
			return executor.SessionActivityActive
		}
	}
	if !seen {
		return ""
	}
	return executor.SessionActivityEnded
}

// runningChildren lists the observed subagent sessions that still have a turn
// open, by session id. A child that finished its turn keeps its session for
// follow-ups and does no work, so it is not one of these.
func runningChildren(children map[string]*childSession) []string {
	var ids []string
	for id, child := range children {
		if child != nil && !child.Closed && !child.Ended {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids
}

// foldChildren writes the child observation into the run result. It is called
// once on the way out, after every observation path (normal terminal, cancel
// drain, dropped stream) has finished, so the run total is the same no matter
// how the turn ended.
func foldChildren(res *executor.Result, children map[string]*childSession) {
	if len(children) == 0 {
		return
	}
	ids := make([]string, 0, len(children))
	for id := range children {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var total childUsage
	snaps := make([]executor.ChildSession, 0, len(ids))
	for _, id := range ids {
		child := children[id]
		if child == nil {
			continue
		}
		snap := child.snapshot()
		snaps = append(snaps, snap)
		total.tokens += snap.Usage.Tokens
		total.input += snap.Usage.InputTokens
		total.output += snap.Usage.OutputTokens
		total.cached += snap.Usage.CachedInputTokens
		total.cacheWrite += snap.Usage.CacheWriteTokens
		total.requests += snap.Usage.UsageRequests
		total.missing += snap.Usage.UsageMissing
		total.known = total.known || snap.Usage.UsageKnown
	}
	res.Children = snaps
	res.SessionActivity = childrenActivity(children)
	res.ChildUsage = executor.ChildUsage{
		Tokens: total.tokens, InputTokens: total.input, OutputTokens: total.output,
		CachedInputTokens: total.cached, CacheWriteTokens: total.cacheWrite,
		UsageRequests: total.requests, UsageMissing: total.missing, UsageKnown: total.known,
	}
	res.Tokens += total.tokens
	res.InputTokens += total.input
	res.OutputTokens += total.output
	res.CachedInputTokens += total.cached
	res.CacheWriteTokens += total.cacheWrite
	res.UsageRequests += total.requests
	res.UsageMissing += total.missing
	// The run's own Known flag stays the parent session's coverage. A child's
	// reported tokens are already in Tokens/Requests/Missing above, but letting
	// a known child flip an unknown parent to "known" would claim the whole run
	// was measured. ChildUsage.UsageKnown carries the child's own coverage.
}

// delegationModes reads the two string fields Saker needs from the harness's
// cyber.agent.DelegationDetail extension. The generated type is vendored in
// internal/aop/types, so the field numbers are the harness's own and a change
// is caught by the vendoring gate; an unknown or unreadable extension leaves
// both modes empty rather than guessing them.
func delegationModes(ev *pb.Event) (runMode, contextMode string) {
	const delegationDetailURL = "type.googleapis.com/cyber.agent.DelegationDetail"
	for _, extension := range ev.GetExtensions() {
		if extension.GetTypeUrl() != delegationDetailURL {
			continue
		}
		var decoded types.DelegationDetail
		if err := proto.Unmarshal(extension.GetValue(), &decoded); err != nil {
			continue
		}
		return strings.TrimSpace(decoded.GetRunMode()), strings.TrimSpace(decoded.GetContextMode())
	}
	return "", ""
}
