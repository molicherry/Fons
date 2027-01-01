//go:build fons_data

package postgres

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"fons.dev/fons/internal/control"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/testdb/pgtest"
)

// The server may reply after the deadline but before the scheduler
// runs the client's timer. Model that interval without racing a timer.
type pendingDeadline struct{ context.Context }

func (pendingDeadline) Deadline() (time.Time, bool) { return time.Now().Add(-time.Second), true }

func TestPrecommitDeadline(t *testing.T) {
	live, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	expired, stop := context.WithDeadline(live, time.Now().Add(-time.Second))
	defer stop()
	canceled, abort := context.WithCancel(live)
	abort()
	server := &pgconn.PgError{Code: "57014"}
	for _, cause := range []error{server, fmt.Errorf("prepare: %w", server), context.Canceled,
		driver.ErrBadConn, sql.ErrTxDone, sql.ErrConnDone} {
		for _, c := range []context.Context{expired, pendingDeadline{live}} {
			if got := beforeCommit(c, cause); got != context.DeadlineExceeded || fault.Public(got).Code != "DEADLINE_EXCEEDED" {
				t.Fatal("lost deadline", cause, got)
			}
		}
		for _, c := range []context.Context{context.Background(), live, canceled, pendingDeadline{canceled}} {
			if got := beforeCommit(c, cause); got != cause {
				t.Fatal("masked independent cancellation or connection failure", cause, got)
			}
		}
	}
	conflict := &pgconn.PgError{Code: "23505"}
	for _, cause := range []error{nil, conflict, &pgconn.PgError{Code: "42501"}, sql.ErrNoRows,
		fault.New("FORBIDDEN", "command.denied"), errors.Join(server, storage.ErrCommitUnknown),
		errors.Join(storage.ErrOwnershipLost, sql.ErrTxDone), errors.Join(driver.ErrBadConn, conflict)} {
		if got := beforeCommit(expired, cause); got != cause {
			t.Fatal("lost original error", cause, got)
		}
	}
	for _, signal := range []error{storage.ErrCommitUnknown, storage.ErrOwnershipLost} {
		for _, cause := range []error{errors.Join(conflict, signal), errors.Join(signal, conflict)} {
			if got := known(beforeCommit(expired, cause)); !errors.Is(got, signal) {
				t.Fatal("lost storage failure during conflict conversion", signal, got)
			}
		}
	}
	if fault.Public(known(beforeCommit(expired, conflict))).Code != "CONFLICT" {
		t.Fatal("lost conflict")
	}
}

func TestExpiredStatementRollback(t *testing.T) {
	ctx := t.Context()
	s := initialReceipts(t, pgtest.Postgres(t))
	epoch := s.own.HostEpoch
	// Hold a real lock independently of the transaction under test.
	lock, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Rollback()
	if _, err = lock.ExecContext(ctx, "LOCK TABLE fons_idempotency_windows IN SHARE MODE"); err != nil {
		t.Fatal(err)
	}
	c, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	var inserted bool
	err = s.Write(c, epoch, func(c context.Context, tx storage.Tx) error {
		if _, e := tx.Exec(c, receiptSeries, 1, 1); e != nil {
			return e
		}
		inserted = true
		tx.(*transaction).ReceiptWritten()
		// The foreign-key check can read the window. Its update must wait.
		_, e := tx.Exec(c, "UPDATE fons_idempotency_windows SET retired_before=1")
		return e
	})
	if !inserted || fault.Public(err).Code != "DEADLINE_EXCEEDED" || errors.Is(err, storage.ErrCommitUnknown) {
		t.Fatal("uncommitted deadline", inserted, err)
	}
	if err := lock.Rollback(); err != nil {
		t.Fatal(err)
	}
	if err := s.Barrier(ctx); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s.db.QueryRowContext(ctx, "SELECT count(*) FROM fons_command_receipts").Scan(&n); err != nil ||
		n != 0 || s.receipts.Load() != 0 || s.commitHistory.Load() != 0 {
		t.Fatal("counted or committed a rolled-back statement", n, err)
	}
}

// A driver may close a connection on cancellation and still return the
// statement error. Model that exact return path without a timer race.
func TestApplicationPoolReturn(t *testing.T) {
	s := primary(t, pgtest.Postgres(t), true)
	ctx := t.Context()
	pid := func() int {
		t.Helper()
		var id int
		if err := s.db.QueryRowContext(ctx, "SELECT pg_backend_pid()").Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	if pid() != pid() {
		t.Fatal("healthy session was not reused")
	}
	for _, mode := range []string{"closed", "transaction"} {
		t.Run(mode, func(t *testing.T) {
			c, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			var held []*sql.Conn
			for range maxConnections {
				conn, err := s.db.Conn(c)
				if err != nil {
					t.Fatal(err)
				}
				defer conn.Close()
				held = append(held, conn)
				switch mode {
				case "closed":
					err = conn.Raw(func(raw any) error { return raw.(driver.Conn).Close() })
				case "transaction":
					_, err = conn.ExecContext(c, "BEGIN")
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			// An unrelated transaction is already waiting for the pool.
			before := s.db.Stats().WaitCount
			result := make(chan error, 1)
			go func() {
				result <- s.Read(c, func(ctx context.Context, tx storage.Tx) error {
					return tx.QueryRow(ctx, "SELECT 1").Scan(new(int))
				})
			}()
			for s.db.Stats().WaitCount == before {
				select {
				case <-c.Done():
					t.Fatal("reader did not queue")
				case <-time.After(time.Millisecond):
				}
			}
			// Releasing just one slot avoids assuming how many new
			// connections database/sql might otherwise open in parallel.
			if err := held[0].Close(); err != nil {
				t.Fatal(err)
			}
			if err := <-result; err != nil {
				t.Fatal("waiting transaction", err)
			}
			for _, conn := range held[1:] {
				if err := conn.Close(); err != nil {
					t.Fatal(err)
				}
			}
			if st := s.db.Stats(); st.InUse != 0 || st.Idle != 1 || st.MaxOpenConnections != maxConnections {
				t.Fatal("stale sessions remained in pool", st)
			}
			if err := s.Verify(c); err != nil {
				t.Fatal("keeper affected by pool churn", err)
			}
		})
	}
}

// Block a burst of initial receipt probes on a real table lock. There
// must still be room for an ordinary read on the same physical store.
func TestProbeCapacity(t *testing.T) {
	dsn := pgtest.Postgres(t)
	s := initialReceipts(t, dsn)
	ctx := t.Context()
	lock, err := observer(t, dsn).Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Rollback(ctx)
	if _, err := lock.Exec(ctx, "LOCK TABLE fons_command_receipts IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatal(err)
	}
	if cap(s.initialReads) != maxConnections-1 {
		t.Fatal("unexpected initial read limit")
	}
	wait, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer func() { cancel(); wg.Wait() }()
	start := func(c context.Context, i int) error {
		key := control.ReceiptKey{CommandID: "command", IdempotencyScope: "scope", OperationID: fmt.Sprintf("%079d", i)}
		return s.Read(ProbeOperation(c, s.own, key), func(context.Context, storage.Tx) error {
			return errors.New("unexpected receipt callback")
		})
	}
	done := make(chan error, maxConnections-1)
	for i := range maxConnections - 1 {
		wg.Go(func() { done <- start(wait, i) })
	}
	limit, stop := context.WithTimeout(ctx, 2*time.Second)
	defer stop()
	// Count actual lock waiters. InUse can also count pending connections.
	for {
		var n int
		if err := lock.QueryRow(limit, `SELECT count(*) FROM pg_locks
 WHERE database=(SELECT oid FROM pg_database WHERE datname=current_database())
 AND relation='fons_command_receipts'::regclass AND NOT granted`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n == maxConnections-1 {
			break
		}
		select {
		case <-limit.Done():
			t.Fatal("probes did not fill their allocation")
		case err := <-done:
			t.Fatal("probe returned before release", err)
		case <-time.After(time.Millisecond):
		}
	}
	// The eighth probe can time out without acquiring a connection.
	early, finish := context.WithTimeout(limit, 40*time.Millisecond)
	defer finish()
	if err := start(early, maxConnections); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("queued probe deadline", err)
	}
	if len(s.initialReads) != maxConnections-1 || s.db.Stats().InUse != maxConnections-1 {
		t.Fatal("unexpected probe usage")
	}
	if err := s.Read(limit, func(c context.Context, tx storage.Tx) error {
		return tx.QueryRow(c, "SELECT 1").Scan(new(int))
	}); err != nil {
		t.Fatal("unrelated read blocked", err)
	}
	cancel()
	wg.Wait()
	for range maxConnections - 1 {
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatal("unexpected outcome on cancellation", err)
		}
	}
	if len(s.initialReads) != 0 || s.db.Stats().InUse != 0 {
		t.Fatal("leaked probe resources")
	}
}
