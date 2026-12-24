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

type childTurn struct {
	id      string
	gen     int
	usage   childUsage
	ended   bool
	started bool
}

type childSession struct {
	SessionID        string
	ParentToolCallID string
	RunMode          string
	ContextMode      string
	TurnID           string
	Ended            bool
	Closed           bool
	turns            map[string]*childTurn
	current          *childTurn
}

func (c *childSession) turnFor(turnID string) *childTurn {
	if c.turns == nil {
		c.turns = map[string]*childTurn{}
	}
	if turnID == "" && c.current != nil {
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
}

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
