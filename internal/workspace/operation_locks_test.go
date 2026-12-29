//go:build fons_data || fons_web

package workspace

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

type operationWait struct {
	context.Context
	queued chan struct{}
	once   sync.Once
}

func (w *operationWait) Done() <-chan struct{} {
	w.once.Do(func() { close(w.queued) })
	return w.Context.Done()
}

func TestOperationIsolation(t *testing.T) {
	var g operationLocks
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	// All keys have the same first byte. A held request cannot delay an
	// unrelated request just because both previously shared a stripe.
	for i := range maxOperations {
		if err := g.acquire(ctx, operationKey{7, byte(i)}); err != nil {
			t.Fatal(i, err)
		}
	}
	wait := func(key operationKey) (<-chan error, context.CancelFunc) {
		t.Helper()
		c, stop := context.WithCancel(ctx)
		w := &operationWait{Context: c, queued: make(chan struct{})}
		done := make(chan error, 1)
		go func() { done <- g.acquire(w, key) }()
		select {
		case <-w.queued:
		case err := <-done:
			stop()
			t.Fatal("unexpected admission", err)
		case <-ctx.Done():
			stop()
			t.Fatal("not queued")
		}
		return done, stop
	}
	for _, key := range []operationKey{{7, 1}, {8, 0}} {
		done, stop := wait(key)
		stop()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatal("cancel", err)
		}
	}
	duplicate, closeDuplicate := wait(operationKey{7, 1})
	defer closeDuplicate()
	next, closeNext := wait(operationKey{8, 0})
	defer closeNext()
	g.release(operationKey{7, 0})
	if err := <-next; err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-duplicate:
		t.Fatal("duplicate overlapped", err)
	default:
	}
	g.release(operationKey{7, 1})
	if err := <-duplicate; err != nil {
		t.Fatal(err)
	}
	for i := 1; i < maxOperations; i++ {
		g.release(operationKey{7, byte(i)})
	}
	g.release(operationKey{8, 0})
	if len(g.active) != 0 || g.room != nil {
		t.Fatal("admission retained")
	}
}
