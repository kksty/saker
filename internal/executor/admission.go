package executor

import (
	"context"
	"sync"
)

type Gate struct {
	mu      sync.Mutex
	slots   chan struct{}
	resized chan struct{}
}

func NewGate(capacity int) *Gate {
	if capacity < 1 {
		capacity = 1
	}
	return &Gate{slots: make(chan struct{}, capacity), resized: make(chan struct{})}
}

func (g *Gate) Capacity() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return cap(g.slots)
}

func (g *Gate) SetCapacity(n int) {
	if n < 1 {
		n = 1
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if cap(g.slots) == n {
		return
	}
	previous := g.resized
	g.slots = make(chan struct{}, n)
	g.resized = make(chan struct{})
	close(previous)
}

func (g *Gate) Acquire(ctx context.Context) (func(), error) {
	for {
		g.mu.Lock()
		slots, resized := g.slots, g.resized
		g.mu.Unlock()

		select {
		case slots <- struct{}{}:
			g.mu.Lock()
			live := g.slots == slots
			g.mu.Unlock()
			if !live {
				<-slots
				continue
			}
			if err := ctx.Err(); err != nil {
				<-slots
				return nil, err
			}
			var once sync.Once
			return func() { once.Do(func() { <-slots }) }, nil
		case <-resized:
			continue
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}
