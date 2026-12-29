package core

import (
	"context"
	"sync"
)

// Gate is a context-aware reader/writer barrier. Waiting writers close reader
// admission so a control change cannot starve behind a stream of commits.
type Gate struct {
	mu             sync.Mutex
	readers        int
	writer         bool
	waitingWriters int
	changed        chan struct{}
}

func (g *Gate) channel() chan struct{} {
	if g.changed == nil {
		g.changed = make(chan struct{})
	}
	return g.changed
}
func (g *Gate) signal() {
	if g.changed != nil {
		close(g.changed)
	}
	g.changed = make(chan struct{})
}

func (g *Gate) RLock(ctx context.Context) error {
	for {
		g.mu.Lock()
		if err := ctx.Err(); err != nil {
			g.mu.Unlock()
			return err
		}
		if !g.writer && g.waitingWriters == 0 {
			g.readers++
			g.mu.Unlock()
			return nil
		}
		ch := g.channel()
		g.mu.Unlock()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ch:
		}
	}
}
func (g *Gate) RUnlock() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.readers <= 0 {
		panic("unbalanced gate RUnlock")
	}
	g.readers--
	g.signal()
}
func (g *Gate) Lock(ctx context.Context) error {
	g.mu.Lock()
	g.waitingWriters++
	g.signal()
	g.mu.Unlock()
	for {
		g.mu.Lock()
		if err := ctx.Err(); err != nil {
			g.waitingWriters--
			g.signal()
			g.mu.Unlock()
			return err
		}
		if !g.writer && g.readers == 0 {
			g.waitingWriters--
			g.writer = true
			g.mu.Unlock()
			return nil
		}
		ch := g.channel()
		g.mu.Unlock()
		select {
		case <-ctx.Done():
			g.mu.Lock()
			g.waitingWriters--
			g.signal()
			g.mu.Unlock()
			return ctx.Err()
		case <-ch:
		}
	}
}
func (g *Gate) Unlock() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.writer {
		panic("unbalanced gate Unlock")
	}
	g.writer = false
	g.signal()
}
