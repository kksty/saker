package aopexec

import (
	"sort"
	"strings"

	"google.golang.org/protobuf/encoding/protowire"

	pb "github.com/kksty/saker/internal/aop/pb"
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
//     here); the persistent projection is the journal, one line per event.
//   - A child's message/status never overwrites the parent's last message,
//     context pressure or stop reason; only its usage and terminal state are
//     folded into the run.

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

// childSession is one subagent observed under the current run. turns is the
// finalized total; current is the running sum of the turn in flight. A child
// normally runs one turn, but keeping them apart means an explicit turn reuse
// adds the finals instead of overwriting the earlier one.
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
	turns   childUsage
	current childUsage
}

func (c *childSession) observe(ev executor.Event) {
	if c == nil {
		return
	}
	switch ev.Kind {
	case executor.KindTurnStart:
		c.TurnID = ev.TurnID
		c.current = childUsage{}
	case executor.KindUsage:
		c.current.addEvent(ev)
	case executor.KindTurnEnd:
		if usageReported(ev) {
			c.current.setFinal(ev)
		}
		c.turns.merge(c.current)
		c.current = childUsage{}
		if ev.TurnID != "" {
			c.TurnID = ev.TurnID
		}
		c.Ended = true
	case executor.KindSessionEnd:
		c.Ended = true
		c.Closed = true
	}
}

// snapshot reports the child's current best total and terminal state. Usage
// still in flight is included so a stream that dies mid-child keeps what it
// observed; Ended says whether the harness reported a terminal.
func (c *childSession) snapshot() executor.ChildSession {
	u := c.turns
	u.merge(c.current)
	return executor.ChildSession{
		SessionID:        c.SessionID,
		ParentToolCallID: c.ParentToolCallID,
		RunMode:          c.RunMode,
		ContextMode:      c.ContextMode,
		Ended:            c.Ended || c.Closed,
		Usage: executor.ChildUsage{
			Tokens: u.tokens, InputTokens: u.input, OutputTokens: u.output,
			CachedInputTokens: u.cached, CacheWriteTokens: u.cacheWrite,
			UsageRequests: u.requests, UsageMissing: u.missing, UsageKnown: u.known,
		},
	}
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
// cyber.agent.DelegationDetail extension. The generated type is not vendored in
// this repository (CONTRIBUTING only vendors aop/*), and the field numbers are
// part of the published proto contract; an unknown or unreadable extension
// leaves both modes empty rather than guessing them.
func delegationModes(ev *pb.Event) (runMode, contextMode string) {
	const delegationDetailURL = "type.googleapis.com/cyber.agent.DelegationDetail"
	for _, extension := range ev.GetExtensions() {
		if extension.GetTypeUrl() != delegationDetailURL {
			continue
		}
		raw := extension.GetValue()
		for len(raw) > 0 {
			number, kind, n := protowire.ConsumeTag(raw)
			if n < 0 {
				break
			}
			raw = raw[n:]
			if kind != protowire.BytesType {
				m := protowire.ConsumeFieldValue(number, kind, raw)
				if m < 0 {
					break
				}
				raw = raw[m:]
				continue
			}
			value, m := protowire.ConsumeString(raw)
			if m < 0 {
				break
			}
			switch number {
			case 4:
				contextMode = value
			case 5:
				runMode = value
			}
			raw = raw[m:]
		}
	}
	return strings.TrimSpace(runMode), strings.TrimSpace(contextMode)
}
