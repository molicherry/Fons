//go:build fons_data

package postgres

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/testdb/pgtest"
)

// Use a real keeper without the periodic monitor so a probe count is exact.
func probeStore(t *testing.T, dsn string, tracer pgx.QueryTracer) *Store {
	t.Helper()
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Tracer = tracer
	cfg.DefaultQueryExecMode = pgx.QueryExecModeExec
	c, err := pgx.ConnectConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeSession(c) })
	var held bool
	if err = c.QueryRow(t.Context(), "SELECT pg_try_advisory_lock($1,1)", int32(lockClass)).Scan(&held); err != nil || !held {
		t.Fatal("missing lock", err)
	}
	return &Store{keeper: c, permit: make(chan struct{}, 1)}
}

// Evaluating Done for the permit select follows the caller's counter sample.
type waitingCheck struct {
	context.Context
	queued chan struct{}
	once   sync.Once
}

func (w *waitingCheck) Done() <-chan struct{} {
	w.once.Do(func() { close(w.queued) })
	return w.Context.Done()
}

func queuedChecks(t *testing.T, s *Store, n int) <-chan error {
	t.Helper()
	out := make(chan error, n)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	t.Cleanup(cancel)
	for range n {
		w := &waitingCheck{Context: ctx, queued: make(chan struct{})}
		go func() { out <- s.Verify(w) }()
		select {
		case <-w.queued:
		case <-ctx.Done():
			t.Fatal("probe waiter did not enter")
		}
	}
	return out
}

func TestQueuedOwnershipChecks(t *testing.T) {
	s := probeStore(t, pgtest.Postgres(t), nil)
	for _, lose := range []bool{false, true} {
		s.permit <- struct{}{}
		results := queuedChecks(t, s, 32)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if err := s.Verify(ctx); !errors.Is(err, context.Canceled) {
			t.Fatal("cancel while queued", err)
		}
		var want error
		if lose {
			var ok bool
			if err := s.keeper.QueryRow(t.Context(), "SELECT pg_advisory_unlock($1,1)", int32(lockClass)).Scan(&ok); err != nil || !ok {
				t.Fatal(err)
			}
			want = storage.ErrOwnershipLost
		}
		before := s.probes.Load()
		<-s.permit
		for range 32 {
			if err := <-results; !errors.Is(err, want) {
				t.Fatal("waiter", err, want)
			}
		}
		if got := s.probes.Load() - before; got != 1 {
			t.Fatalf("got %d probes for one waiting group", got)
		}
		if err := s.Verify(t.Context()); !errors.Is(err, want) {
			t.Fatal("later caller", err)
		}
		if got := s.probes.Load() - before; got != 2 && !lose || got != 1 && lose {
			t.Fatal("probe after group", got)
		}
	}
}

// Pause the first probe after PostgreSQL replied, with the permit still held.
type probeTrace struct {
	armed           atomic.Bool
	replied, resume chan struct{}
}

func (p *probeTrace) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	return ctx
}
func (p *probeTrace) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryEndData) {
	if p.armed.CompareAndSwap(true, false) {
		close(p.replied)
		select {
		case <-p.resume:
		case <-ctx.Done():
		}
	}
}

func TestCheckAfterInFlightProbe(t *testing.T) {
	dsn := pgtest.Postgres(t)
	trace := &probeTrace{replied: make(chan struct{}), resume: make(chan struct{})}
	admin := observer(t, dsn)
	s := probeStore(t, dsn, trace)
	pid := s.keeper.PgConn().PID()
	trace.armed.Store(true)
	first := make(chan error, 1)
	go func() { first <- s.Verify(t.Context()) }()
	select {
	case <-trace.replied:
	case <-time.After(3 * time.Second):
		t.Fatal("probe did not complete")
	}
	terminate(t, admin, pid)
	next := queuedChecks(t, s, 8)
	close(trace.resume)
	if err := <-first; err != nil {
		t.Fatal("first result", err)
	}
	for range 8 {
		if err := <-next; !errors.Is(err, storage.ErrOwnershipLost) {
			t.Fatal("used probe issued before entry", err)
		}
	}
	if s.probes.Load() != 2 {
		t.Fatal("expected second probe to detect session loss")
	}
}
