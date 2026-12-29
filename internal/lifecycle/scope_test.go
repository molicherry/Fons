package lifecycle

import (
	"context"
	"errors"
	"reflect"
	"sync/atomic"
	"testing"
)

func TestScopeCancellationAndReverseExactlyOnceCleanup(t *testing.T) {
	s := newScope(context.Background())
	var order []string
	workerExited := make(chan struct{})
	if err := s.Go("worker", func(ctx context.Context) error { <-ctx.Done(); close(workerExited); return ctx.Err() }); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"first", "second", "third"} {
		if err := s.OnClose(name, func(context.Context) error { order = append(order, name); return nil }); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if err := s.Close(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case <-workerExited:
	default:
		t.Fatal("Close did not wait for actual worker exit")
	}
	if !reflect.DeepEqual(order, []string{"third", "second", "first"}) {
		t.Fatalf("order=%v", order)
	}
	if err := s.Go("late", func(context.Context) error { return nil }); !errors.Is(err, ErrScopeClosed) {
		t.Fatal(err)
	}
	if err := s.OnClose("late", func(context.Context) error { return nil }); !errors.Is(err, ErrScopeClosed) {
		t.Fatal(err)
	}
}

func TestScopeCloseUnblocksWorkerBeforeWaiting(t *testing.T) {
	s := newScope(context.Background())
	release := make(chan struct{})
	if err := s.Go("resource-waiter", func(context.Context) error { <-release; return nil }); err != nil {
		t.Fatal(err)
	}
	if err := s.OnClose("resource", func(context.Context) error { close(release); return nil }); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestScopeTimeoutNeverClaimsWorkerExit(t *testing.T) {
	s := newScope(context.Background())
	release, entered := make(chan struct{}), make(chan struct{})
	var closes atomic.Int32
	if err := s.Go("uncancellable", func(context.Context) error { close(entered); <-release; return nil }); err != nil {
		t.Fatal(err)
	}
	if err := s.OnClose("resource", func(context.Context) error { closes.Add(1); return nil }); err != nil {
		t.Fatal(err)
	}
	<-entered
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.Close(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("close=%v", err)
	}
	close(release)
	if err := s.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if closes.Load() != 1 {
		t.Fatalf("closes=%d", closes.Load())
	}
}

func TestScopeReportsEveryCleanupAndWorkerFailure(t *testing.T) {
	s := newScope(context.Background())
	first, second, work := errors.New("first error"), errors.New("second error"), errors.New("worker error")
	_ = s.OnClose("first", func(context.Context) error { return first })
	_ = s.OnClose("second", func(context.Context) error { return second })
	_ = s.Go("work", func(context.Context) error { return work })
	err := s.Close(context.Background())
	if !errors.Is(err, first) || !errors.Is(err, second) || !errors.Is(err, work) {
		t.Fatalf("incomplete cleanup errors: %v", err)
	}
}
