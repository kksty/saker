package brake

import (
	"sync"
	"time"
)

type Options struct {
	Cooldown time.Duration
	Window   time.Duration
	Max      int
	Now      func() time.Time
}

func (o Options) withDefaults() Options {
	if o.Cooldown <= 0 {
		o.Cooldown = 30 * time.Second
	}
	if o.Window <= 0 {
		o.Window = 10 * time.Minute
	}
	if o.Max <= 0 {
		o.Max = 12
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	return o
}

type Reason string

const (
	ReasonWindowCap Reason = "window_cap"
)

type Slot struct {
	brake    *Brake
	key      string
	at       time.Time
	released bool
}

func (s *Slot) At() time.Time { return s.at }

func (s *Slot) Release() {
	if s == nil || s.released {
		return
	}
	s.released = true
	s.brake.release(s.key, s.at)
}

type Brake struct {
	mu   sync.Mutex
	opts Options
	keys map[string]*history
}

type history struct {
	last       time.Time
	reservedAt []time.Time
}

func New(opts Options) *Brake {
	return &Brake{opts: opts.withDefaults(), keys: map[string]*history{}}
}

func (b *Brake) Reserve(key string) (*Slot, Reason) {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.opts.Now()
	h := b.keys[key]
	if h == nil {
		h = &history{}
		b.keys[key] = h
	}
	b.pruneLocked(h, now)
	if len(h.reservedAt) >= b.opts.Max {
		return nil, ReasonWindowCap
	}
	at := now
	if !h.last.IsZero() {
		if next := h.last.Add(b.opts.Cooldown); next.After(at) {
			at = next
		}
	}
	h.last = at
	h.reservedAt = append(h.reservedAt, at)
	return &Slot{brake: b, key: key, at: at}, ""
}

func (b *Brake) Reset(key string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.keys, key)
}

func (b *Brake) release(key string, at time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	h := b.keys[key]
	if h == nil {
		return
	}
	for i := len(h.reservedAt) - 1; i >= 0; i-- {
		if h.reservedAt[i].Equal(at) {
			h.reservedAt = append(h.reservedAt[:i], h.reservedAt[i+1:]...)
			if h.last.Equal(at) {
				h.last = time.Time{}
				if len(h.reservedAt) > 0 {
					h.last = h.reservedAt[len(h.reservedAt)-1]
				}
			}
			return
		}
	}
}

func (b *Brake) pruneLocked(h *history, now time.Time) {
	cutoff := now.Add(-b.opts.Window)
	kept := h.reservedAt[:0]
	for _, at := range h.reservedAt {
		if at.After(cutoff) {
			kept = append(kept, at)
		}
	}
	h.reservedAt = kept
}
