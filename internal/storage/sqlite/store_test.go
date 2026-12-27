package sqlite

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"fons.dev/fons/internal/storage"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(context.Background(), filepath.Join(t.TempDir(), "test.db"), "test-app", true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func count(t *testing.T, s interface {
	Read(context.Context, func(context.Context, storage.Tx) error) error
}, query string, args ...any) int {
	t.Helper()
	var n int
	if err := s.Read(context.Background(), func(ctx context.Context, tx storage.Tx) error { return tx.QueryRow(ctx, query, args...).Scan(&n) }); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestInitializationRejectsUnknownWithoutChangingIt(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "unknown.db")
	if _, err := Open(ctx, path, "test-app", false); err == nil {
		t.Fatal("opened nonexistent database")
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing-store read created database: %v", err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("CREATE TABLE private_data(value TEXT); INSERT INTO private_data VALUES('preserve')"); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = Open(ctx, path, "test-app", true); err == nil {
		t.Fatal("adopted unknown database")
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("read-only preflight changed unknown database")
	}
}

func TestEpochHandoverAndApplicationMismatch(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "owned.db")
	s, err := Open(ctx, path, "test-app", true)
	if err != nil {
		t.Fatal(err)
	}
	old := s.Ownership()
	if old.OwnerTerm != 1 || !hexIdentity(old.StorageIdentity) || !hexIdentity(old.OwnerLineage) || old.HostEpoch == "" {
		t.Fatalf("invalid initial ownership: %+v", old)
	}
	_ = s.Close()
	if _, err = Open(ctx, path, "other-app", true); err == nil {
		t.Fatal("reassigned initialized database")
	}
	s, err = Open(ctx, path, "test-app", false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	current := s.Ownership()
	if current.OwnerTerm != 2 || current.HostEpoch == old.HostEpoch || current.StorageIdentity != old.StorageIdentity || current.OwnerLineage != old.OwnerLineage {
		t.Fatalf("invalid handover: old=%+v new=%+v", old, current)
	}
	if err = s.Write(ctx, old.HostEpoch, func(context.Context, storage.Tx) error { t.Error("stale epoch reached callback"); return nil }); !errors.Is(err, storage.ErrOwnershipLost) {
		t.Fatalf("stale epoch: %v", err)
	}
}

func TestTransactionBoundariesAndCancellation(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	epoch := s.Ownership().HostEpoch
	if err := s.Migrate(ctx, epoch, []storage.Migration{{Owner: "test", ID: "0001", SQL: "CREATE TABLE facts(value INTEGER)"}}); err != nil {
		t.Fatal(err)
	}
	var retained storage.Tx
	var retainedRow storage.Row
	var retainedRows storage.Rows
	err := s.Write(ctx, epoch, func(ctx context.Context, tx storage.Tx) error {
		retained = tx
		if tx.SourceIdentity() != s.Ownership().StorageIdentity {
			t.Fatal("wrong transaction identity")
		}
		if e := s.Read(ctx, func(context.Context, storage.Tx) error { return nil }); !errors.Is(e, storage.ErrNestedTransaction) {
			t.Fatalf("nested read: %v", e)
		}
		if e := s.Write(ctx, epoch, func(context.Context, storage.Tx) error { return nil }); !errors.Is(e, storage.ErrNestedTransaction) {
			t.Fatalf("nested write: %v", e)
		}
		if _, e := tx.Exec(ctx, "INSERT INTO facts VALUES(1)"); e != nil {
			return e
		}
		retainedRow = tx.QueryRow(ctx, "SELECT value FROM facts")
		retainedRows, _ = tx.Query(ctx, "SELECT value FROM facts")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = retained.Exec(ctx, "INSERT INTO facts VALUES(2)"); !errors.Is(err, storage.ErrTransactionClosed) {
		t.Fatalf("escaped exec: %v", err)
	}
	var n int
	if err = retainedRow.Scan(&n); !errors.Is(err, storage.ErrTransactionClosed) {
		t.Fatalf("escaped row: %v", err)
	}
	if retainedRows.Next() || !errors.Is(retainedRows.Err(), storage.ErrTransactionClosed) {
		t.Fatal("escaped rows remained active")
	}
	if err = s.Read(ctx, func(ctx context.Context, tx storage.Tx) error {
		_, e := tx.Exec(ctx, "INSERT INTO facts VALUES(2)")
		return e
	}); !errors.Is(err, storage.ErrReadOnly) {
		t.Fatalf("read transaction wrote: %v", err)
	}
	rollbackErr := errors.New("rollback")
	if err = s.Write(ctx, epoch, func(ctx context.Context, tx storage.Tx) error {
		_, e := tx.Exec(ctx, "INSERT INTO facts VALUES(2)")
		if e != nil {
			return e
		}
		return rollbackErr
	}); !errors.Is(err, rollbackErr) {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	if err = s.Write(cancelled, epoch, func(ctx context.Context, tx storage.Tx) error {
		if _, e := tx.Exec(ctx, "INSERT INTO facts VALUES(3)"); e != nil {
			return e
		}
		cancel()
		return nil
	}); !errors.Is(err, context.Canceled) || errors.Is(err, storage.ErrCommitUnknown) {
		t.Fatalf("pre-commit cancellation: %v", err)
	}
	if n = count(t, s, "SELECT count(*) FROM facts"); n != 1 {
		t.Fatalf("rollback leaked facts: %d", n)
	}
}

func TestMigrationInventoryAndTransactionalRollback(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	epoch := s.Ownership().HostEpoch
	migrations := []storage.Migration{{Owner: "test", ID: "0001", SQL: "CREATE TABLE first(value INTEGER)"}}
	if err := s.Migrate(ctx, epoch, migrations); err != nil {
		t.Fatal(err)
	}
	if err := s.Migrate(ctx, epoch, migrations); err != nil {
		t.Fatalf("idempotent migration: %v", err)
	}
	if n := count(t, s, "SELECT count(*) FROM schema_migrations WHERE state='applied'"); n != 1 {
		t.Fatal(n)
	}
	for _, bad := range [][]storage.Migration{nil, {{Owner: "test", ID: "0002", SQL: "SELECT 1"}}, {{Owner: "test", ID: "0001", SQL: "CREATE TABLE changed(value INTEGER)"}}} {
		if err := s.Migrate(ctx, epoch, bad); !errors.Is(err, storage.ErrMigration) {
			t.Fatalf("invalid inventory accepted: %v", err)
		}
	}
	bad := append(append([]storage.Migration{}, migrations...), storage.Migration{Owner: "test", ID: "0002", SQL: "CREATE TABLE rolled_back(value INTEGER); INSERT INTO nonexistent VALUES(1)"})
	if err := s.Migrate(ctx, epoch, bad); err == nil {
		t.Fatal("invalid DDL batch succeeded")
	}
	if n := count(t, s, "SELECT count(*) FROM sqlite_schema WHERE name='rolled_back'"); n != 0 {
		t.Fatal("DDL escaped rollback")
	}
	if n := count(t, s, "SELECT count(*) FROM schema_migrations WHERE migration_id='0002' AND state='failed'"); n != 1 {
		t.Fatal("failed diagnostic not saved")
	}
	if n := count(t, s, "SELECT count(*) FROM schema_migrations WHERE state='applied'"); n != 1 {
		t.Fatal("earlier ledger changed")
	}
}

func TestConnectionPragmasAndSerializedWriters(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	epoch := s.Ownership().HostEpoch
	var conns []*sql.Conn
	for i := 0; i < 4; i++ {
		c, err := s.db.Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		conns = append(conns, c)
		for pragma, want := range map[string]int{"foreign_keys": 1, "busy_timeout": 3000, "synchronous": 2} {
			var got int
			if err = c.QueryRowContext(ctx, "PRAGMA "+pragma).Scan(&got); err != nil || got != want {
				t.Fatalf("connection %d %s=%d err=%v", i, pragma, got, err)
			}
		}
		var mode string
		if err = c.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&mode); err != nil || mode != "wal" {
			t.Fatalf("journal mode %q: %v", mode, err)
		}
	}
	for _, c := range conns {
		_ = c.Close()
	}
	if err := s.Migrate(ctx, epoch, []storage.Migration{{Owner: "test", ID: "0001", SQL: "CREATE TABLE counter(value INTEGER); INSERT INTO counter VALUES(0)"}}); err != nil {
		t.Fatal(err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	results := make(chan error, 2)
	go func() {
		results <- s.Write(ctx, epoch, func(ctx context.Context, tx storage.Tx) error {
			close(entered)
			<-release
			_, e := tx.Exec(ctx, "UPDATE counter SET value=value+1")
			return e
		})
	}()
	<-entered
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		results <- s.Write(ctx, epoch, func(ctx context.Context, tx storage.Tx) error {
			_, e := tx.Exec(ctx, "UPDATE counter SET value=value+1")
			return e
		})
	}()
	close(release)
	wg.Wait()
	for i := 0; i < 2; i++ {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	if n := count(t, s, "SELECT value FROM counter"); n != 2 {
		t.Fatalf("lost update: %d", n)
	}
	deadline, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	if err := s.Write(deadline, "wrong", func(context.Context, storage.Tx) error { return nil }); !errors.Is(err, storage.ErrOwnershipLost) {
		t.Fatalf("epoch barrier: %v", err)
	}
}

func TestTransactionControlSQLCannotEscape(t *testing.T) {
	for _, q := range []string{"COMMIT", "-- hello\nROLLBACK", "SELECT ';'; /* ignored */ COMMIT", "ATTACH DATABASE 'other' AS other", "PRAGMA query_only=OFF", "SELECT 1; SAVEPOINT nested"} {
		if err := validateSQL(q, false); err == nil {
			t.Fatalf("accepted %q", q)
		}
	}
	for _, q := range []string{"CREATE TABLE x(value TEXT); INSERT INTO x VALUES('COMMIT;')", "SELECT 'it''s;fine'", "/* ; COMMIT */ SELECT 1"} {
		if err := validateSQL(q, false); err != nil {
			t.Fatalf("valid SQL rejected %q: %v", q, err)
		}
	}
}

// A writer parked behind the current one must not tie up a pool connection
// or depend on SQLite's (much longer) busy handler to observe cancellation.
func TestWriterWaitKeepsReadersAndHonorsDeadline(t *testing.T) {
	s := newStore(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	epoch := s.Ownership().HostEpoch
	entered, release := make(chan struct{}), make(chan struct{})
	holder := make(chan error, 1)
	go func() {
		holder <- s.Write(ctx, epoch, func(ctx context.Context, tx storage.Tx) error {
			close(entered)
			select {
			case <-release:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
	}()
	defer func() {
		close(release)
		if err := <-holder; err != nil {
			t.Error(err)
		}
	}()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}

	wait, stop := context.WithTimeout(ctx, 100*time.Millisecond)
	defer stop()
	const writers = 8
	results := make(chan error, writers)
	for range writers {
		go func() {
			results <- s.Write(wait, epoch, func(context.Context, storage.Tx) error {
				return errors.New("canceled writer entered the transaction")
			})
		}()
	}
	<-wait.Done()
	// Keep the first transaction open until all waiters have returned.
	guard := time.NewTimer(time.Second)
	defer guard.Stop()
	for range writers {
		select {
		case err := <-results:
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("waiting writer returned %v", err)
			}
		case <-guard.C:
			t.Fatal("waiting writer still blocked after its deadline")
		}
	}
	if stats := s.db.Stats(); stats.InUse != 1 || stats.OpenConnections != 1 || stats.WaitCount != 0 {
		t.Fatalf("queued writers borrowed connections: %+v", stats)
	}
	if n := count(t, s, "SELECT count(*) FROM fons_ownership"); n != 1 {
		t.Fatalf("WAL reader failed while writer held: %d", n)
	}
}

func TestWriterReleasedAfterPanic(t *testing.T) {
	s := newStore(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	epoch := s.Ownership().HostEpoch
	func() {
		defer func() {
			if recover() != "stop" {
				t.Fatal("unexpected callback exit")
			}
		}()
		_ = s.Write(ctx, epoch, func(context.Context, storage.Tx) error { panic("stop") })
	}()
	if err := s.Write(ctx, epoch, func(context.Context, storage.Tx) error { return nil }); err != nil {
		t.Fatalf("next write failed after panic: %v", err)
	}
}
