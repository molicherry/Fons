//go:build fons_data || fons_web

package workspace

import (
	"context"
	"crypto/sha256"
	"sync"
)

// Keep at most the previous 128 simultaneous operations. Serializing an
// entire hash bucket can put an unrelated write behind a slow commit.
const maxOperations = 128

type operationKey = [sha256.Size]byte

type operationLocks struct {
	mu     sync.Mutex
	active map[operationKey]chan struct{}
	room   chan struct{}
}

func (g *operationLocks) acquire(ctx context.Context, key operationKey) error {
	for {
		g.mu.Lock()
		if err := ctx.Err(); err != nil {
			g.mu.Unlock()
			return err
		}
		wait := g.active[key]
		if wait == nil {
			if len(g.active) < maxOperations {
				if g.active == nil {
					g.active = make(map[operationKey]chan struct{})
				}
				g.active[key] = make(chan struct{})
				g.mu.Unlock()
				return nil
			}
			if g.room == nil {
				g.room = make(chan struct{})
			}
			wait = g.room
		}
		g.mu.Unlock()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-wait:
		}
	}
}

// contended is a hint for optional cache fills, never an admission check.
// The caller holds one of the active guards.
func (g *operationLocks) contended() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.active) > 1
}

func (g *operationLocks) release(key operationKey) {
	g.mu.Lock()
	defer g.mu.Unlock()
	close(g.active[key])
	delete(g.active, key)
	if g.room != nil {
		close(g.room)
		g.room = nil
	}
}
