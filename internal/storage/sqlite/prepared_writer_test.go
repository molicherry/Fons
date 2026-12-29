//go:build fons_web || fons_data

package sqlite

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fons.dev/fons/internal/storage"
)

func webWriter(t *testing.T) (*WebStore, context.Context, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "data # %.db")
	src, err := Open(t.Context(), path, "writer", true)
	if err != nil {
		t.Fatal(err)
	}
	old := src.Ownership()
	if err = src.Close(); err != nil {
		t.Fatal(err)
	}
	w, err := OpenWeb(t.Context(), path, "writer")
	if err != nil {
		t.Fatal(err)
	}
	if w.own.OwnerTerm != old.OwnerTerm+1 || w.own.HostEpoch == old.HostEpoch || w.own.StorageIdentity != old.StorageIdentity {
		t.Fatal("invalid handover")
	}
	t.Cleanup(func() {
		if err := w.Close(); err != nil {
			t.Error(err)
		}
	})
	epoch := w.Ownership().HostEpoch
	err = w.Write(t.Context(), epoch, func(c context.Context, tx storage.Tx) error {
		_, err := tx.Exec(c, `CREATE TABLE item(id INTEGER PRIMARY KEY, name TEXT NOT NULL);
        CREATE TABLE ref(id INTEGER REFERENCES item(id) DEFERRABLE INITIALLY DEFERRED)`)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if w.db.Stats().InUse != 0 || slotTexts(t, w) != [writerSlots]string{} {
		t.Fatal("setup cached command state")
	}
	return w, ReuseStatements(t.Context()), epoch
}

const insertItem = "INSERT INTO item(id,name) VALUES(?,?)"

func slotTexts(t *testing.T, w *WebStore) [writerSlots]string {
	t.Helper()
	conn, err := w.db.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	var out [writerSlots]string
	err = conn.Raw(func(raw any) error {
		c, ok := raw.(*commandConn)
		if !ok {
			return errors.New("wrong connection type")
		}
		for i, p := range c.slots {
			if p.busy {
				return errors.New("cursor still active")
			}
			out[i] = p.text
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestPreparedWriterPool(t *testing.T) {
	w, ctx, epoch := webWriter(t)
	if err := w.Write(ctx, epoch, func(c context.Context, tx storage.Tx) error {
		_, e := tx.Exec(c, insertItem, 1, "ok")
		return e
	}); err != nil {
		t.Fatal(err)
	}
	// After a write, all four connections can still be loaned to readers.
	c, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	for _, db := range []*sql.DB{w.db, w.readers.db, w.readers.db, w.readers.db} {
		conn, err := db.Conn(c)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		if err = conn.PingContext(c); err != nil {
			t.Fatal(err)
		}
		for pragma, want := range map[string]int{"foreign_keys": 1, "busy_timeout": 3000, "synchronous": 2} {
			var got int
			if err = conn.QueryRowContext(c, "PRAGMA "+pragma).Scan(&got); err != nil || got != want {
				t.Fatalf("pragma %s %d: %v", pragma, got, err)
			}
		}
		var journal string
		if err = conn.QueryRowContext(c, "PRAGMA journal_mode").Scan(&journal); err != nil || journal != "wal" {
			t.Fatal("journal", journal, err)
		}
	}
	a, b := w.db.Stats(), w.readers.db.Stats()
	if a.InUse != 1 || a.MaxOpenConnections != 1 || b.InUse != 3 || b.MaxOpenConnections != 3 {
		t.Fatalf("pool changed %+v %+v", a, b)
	}
}

func TestPreparedWriterReaderLoans(t *testing.T) {
	w, ctx, epoch := webWriter(t)
	c, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	entered := make(chan bool, 4)
	done := make(chan error, 4)
	release := make(chan struct{})
	overflow := make(chan struct{})
	// Keep the three preferred readers busy, then borrow the fourth
	// connection. Check both the API and the driver's query_only guard.
	for i := range 4 {
		read := c
		if i < 2 {
			read = RecordCommand(c)
		}
		if i == 2 {
			// Two write preflights are running. A third must cancel
			// without borrowing either of the two idle connections.
			wait, stop := context.WithTimeout(RecordCommand(c), 15*time.Millisecond)
			err := w.Read(wait, func(context.Context, storage.Tx) error { return nil })
			stop()
			if !errors.Is(err, context.DeadlineExceeded) || len(w.checks) != 2 || len(w.loans) != 2 {
				t.Fatal("record preflight limit", err)
			}
		}
		go func() {
			done <- w.Read(read, func(x context.Context, tx storage.Tx) error {
				var guard, n int
				if err := tx.(*transaction).conn.QueryRowContext(x, "PRAGMA query_only").Scan(&guard); err != nil || guard != 1 {
					return fmt.Errorf("read guard %d: %v", guard, err)
				}
				if _, err := tx.Exec(x, insertItem, 1, "forbidden"); !errors.Is(err, storage.ErrReadOnly) {
					return fmt.Errorf("read-only writer: %v", err)
				}
				if err := w.Read(x, func(context.Context, storage.Tx) error { return nil }); !errors.Is(err, storage.ErrNestedTransaction) {
					return fmt.Errorf("nested read: %v", err)
				}
				const query = "SELECT count(*) FROM item"
				if err := tx.QueryRow(x, query).Scan(&n); err != nil || n != 0 {
					return fmt.Errorf("first snapshot %d: %v", n, err)
				}
				entered <- true
				end := release
				if i == 3 {
					end = overflow
				}
				select {
				case <-end:
				case <-c.Done():
					return c.Err()
				}
				if err := tx.QueryRow(x, query).Scan(&n); err != nil || n != 0 {
					return fmt.Errorf("snapshot changed %d: %v", n, err)
				}
				return nil
			})
		}()
		select {
		case <-entered:
		case err := <-done:
			t.Fatal("lost reader", err)
		case <-c.Done():
			t.Fatal(c.Err())
		}
		if w.readers.db.Stats().InUse != min(i+1, 3) || w.db.Stats().InUse != max(0, i-2) {
			t.Fatal("unexpected loan order", i)
		}
	}
	for _, write := range []bool{false, true} {
		wait, stop := context.WithTimeout(c, 15*time.Millisecond)
		unexpected := func(context.Context, storage.Tx) error { return errors.New("unexpected fifth loan") }
		var err error
		if write {
			err = w.Write(wait, epoch, unexpected)
		} else {
			err = w.Read(wait, unexpected)
		}
		stop()
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal("pool exhaustion", write, err)
		}
	}
	close(overflow)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := w.Write(c, epoch, func(c context.Context, tx storage.Tx) error {
		_, e := tx.Exec(c, insertItem, 1, "committed")
		return e
	}); err != nil {
		t.Fatal(err)
	}
	close(release)
	for range 3 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	if count(t, w.readers, "SELECT count(*) FROM item") != 1 || len(w.loans) != 0 || len(w.writer) != 0 || len(w.checks) != 0 {
		t.Fatal("lost commit or leaked loan")
	}
	if err := w.Read(RecordCommand(c), func(context.Context, storage.Tx) error { return nil }); err != nil {
		t.Fatal("preflight after cancellation", err)
	}
}

func TestPreparedWriterReaderShutdown(t *testing.T) {
	w, ctx, _ := webWriter(t)
	c, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	entered := make(chan struct{}, 4)
	release := make(chan struct{})
	done := make(chan error, 4)
	for range 4 {
		go func() {
			done <- w.Read(c, func(x context.Context, tx storage.Tx) error {
				var n int
				const query = "SELECT count(*) FROM item"
				if err := tx.QueryRow(x, query).Scan(&n); err != nil {
					return err
				}
				entered <- struct{}{}
				select {
				case <-release:
				case <-x.Done():
					return x.Err()
				}
				return tx.QueryRow(x, query).Scan(&n)
			})
		}()
	}
	for range 4 {
		select {
		case <-entered:
		case err := <-done:
			t.Fatalf("early exit: %v", err)
		case <-c.Done():
			t.Fatal(c.Err())
		}
	}
	// Neither pool is free. A caller outside the pools must observe the
	// closed state without waiting for the snapshots or deadline.
	waiting, stop := context.WithTimeout(c, time.Second)
	defer stop()
	queued := make(chan struct{})
	result := make(chan error, 1)
	go func() {
		close(queued)
		result <- w.Read(waiting, func(context.Context, storage.Tx) error { return nil })
	}()
	<-queued
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-result; !errors.Is(err, sql.ErrConnDone) {
		t.Fatalf("read at shutdown: %v", err)
	}
	close(release)
	for range 4 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	if w.db.Stats().OpenConnections != 0 || w.readers.db.Stats().OpenConnections != 0 {
		t.Fatal("unreleased connection")
	}
}

func TestPreparedWriterFull(t *testing.T) {
	w, ctx, epoch := webWriter(t)
	write := func(id int, value string) error {
		return w.Write(ctx, epoch, func(x context.Context, tx storage.Tx) error {
			_, err := tx.Exec(x, insertItem, id, value)
			return err
		})
	}
	if err := write(1, "original"); err != nil {
		t.Fatal(err)
	}
	var pages, limit int64
	if err := w.db.QueryRow("PRAGMA page_count").Scan(&pages); err != nil {
		t.Fatal(err)
	}
	setLimit := func(n int64) {
		t.Helper()
		if err := w.db.QueryRow(fmt.Sprintf("PRAGMA max_page_count=%d", n)).Scan(&limit); err != nil || limit != n {
			t.Fatal(limit, err)
		}
	}
	setLimit(pages)
	large := strings.Repeat("x", 256<<10)
	err := write(2, large)
	var code interface{ Code() int }
	if !errors.As(err, &code) || code.Code() != 13 { // SQLITE_FULL
		t.Fatalf("expected SQLITE_FULL: %v", err)
	}
	if slotTexts(t, w) != [writerSlots]string{} || count(t, w.readers, "SELECT count(*) FROM item") != 1 ||
		count(t, w.readers, "SELECT count(*) FROM item WHERE id=1 AND name='original'") != 1 {
		t.Fatal("partial change or retained statement")
	}
	setLimit(pages + 1024)
	if err = write(2, large); err != nil {
		t.Fatal(err)
	}
	if count(t, w.readers, "SELECT count(*) FROM item WHERE id=2 AND length(name)=?", len(large)) != 1 {
		t.Fatal("missing retry")
	}
}

func TestPreparedWriterReuse(t *testing.T) {
	w, ctx, epoch := webWriter(t)
	const query = "SELECT name FROM item WHERE id=?"
	var first [writerSlots]string
	var escaped storage.Tx
	var unscanned storage.Row
	for i := 1; i <= 3; i++ {
		value := fmt.Sprintf("value-%d", i)
		err := w.Write(ctx, epoch, func(c context.Context, tx storage.Tx) error {
			if tx.SourceIdentity() != w.own.StorageIdentity {
				t.Fatal("wrong store")
			}
			if _, e := tx.Exec(c, insertItem, i, value); e != nil {
				return e
			}
			var got string
			if e := tx.QueryRow(c, query, i+10).Scan(&got); !errors.Is(e, sql.ErrNoRows) {
				t.Fatalf("missing row: %v", e)
			}
			// Reusing a statement with a pending row must not reset that cursor.
			pending := tx.QueryRow(c, query, i)
			if e := tx.QueryRow(c, query, 1).Scan(&got); e != nil || got != "value-1" {
				t.Fatalf("overlap: %q %v", got, e)
			}
			if e := pending.Scan(&got); e != nil || got != value {
				t.Fatalf("first row: %q %v", got, e)
			}
			unscanned = tx.QueryRow(c, query, i)
			escaped = tx
			if _, e := tx.Query(c, "SELECT name FROM item WHERE id=?", i); e != nil {
				return e
			}
			if e := w.Write(c, epoch, func(context.Context, storage.Tx) error { return nil }); !errors.Is(e, storage.ErrNestedTransaction) {
				t.Fatal("nested write", e)
			}
			for _, q := range []string{"SELECT ?; COMMIT", "PRAGMA user_version=?", "/* reserved */ ATTACH DATABASE ? AS other"} {
				if _, e := tx.Exec(c, q, 1); e == nil {
					t.Fatal("control statement accepted")
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		var lost string
		if e := unscanned.Scan(&lost); !errors.Is(e, storage.ErrTransactionClosed) {
			t.Fatalf("escaped row: %v", e)
		}
		if e := escaped.QueryRow(ctx, query, i).Scan(&lost); !errors.Is(e, storage.ErrTransactionClosed) {
			t.Fatal("escaped query", e)
		}
		if _, e := escaped.Exec(ctx, insertItem, 55, "late"); !errors.Is(e, storage.ErrTransactionClosed) {
			t.Fatal("escaped write", e)
		}
		if i == 1 {
			first = slotTexts(t, w)
			if first != [writerSlots]string{insertItem, query} {
				t.Fatal("wrong statement set")
			}
		} else if first != slotTexts(t, w) {
			t.Fatal("connection or statements changed")
		}
	}
	if count(t, w.readers, "SELECT count(*) FROM item") != 3 {
		t.Fatal("wrong write count")
	}
}

func TestPreparedWriterQueryFailure(t *testing.T) {
	w, ctx, epoch := webWriter(t)
	const query = "SELECT abs(?) UNION ALL SELECT 2"
	check := func(c context.Context, tx storage.Tx) error {
		var got int64
		if err := tx.QueryRow(c, query, -9).Scan(&got); err != nil || got != 9 {
			t.Fatalf("fresh query: %d %v", got, err)
		}
		return nil
	}
	// Exercise a fourth reader on the same connection as the next writer.
	if err := w.Store.Read(ctx, func(c context.Context, tx storage.Tx) error {
		cursor, cancel := context.WithCancel(c)
		defer cancel()
		rows, err := tx.Query(cursor, query, -5)
		if err != nil {
			return err
		}
		var first int
		if !rows.Next() || rows.Scan(&first) != nil || first != 5 {
			t.Fatal("missing first value")
		}
		// Let database/sql and the caller race to close the same cursor.
		cancel()
		if err = rows.Close(); err != nil {
			return err
		}
		return check(c, tx)
	}); err != nil {
		t.Fatal(err)
	}
	if p := slotTexts(t, w); p != [writerSlots]string{query} {
		t.Fatal("lost prepared query", p)
	}
	err := w.Write(ctx, epoch, func(c context.Context, tx storage.Tx) error {
		if _, err := tx.Exec(c, insertItem, 8, "discard"); err != nil {
			return err
		}
		// SQLite cannot represent abs(-2^63). This fails during step.
		var v int64
		return tx.QueryRow(c, query, int64(math.MinInt64)).Scan(&v)
	})
	if err == nil || !strings.Contains(err.Error(), "integer overflow") ||
		slotTexts(t, w) != [writerSlots]string{} || count(t, w.readers, "SELECT count(*) FROM item") != 0 {
		t.Fatalf("query failure did not roll back: %v", err)
	}
	if err = w.Write(ctx, epoch, check); err != nil {
		t.Fatal(err)
	}
}

func TestPreparedWriterBound(t *testing.T) {
	w, ctx, epoch := webWriter(t)
	err := w.Write(ctx, epoch, func(c context.Context, tx storage.Tx) error {
		var got int
		for _, q := range []string{"SELECT 1", "SELECT ? AS n;", "SELECT ?" + strings.Repeat(" ", 1024), "SELECT ? WHERE 'left' <> 'right'"} {
			var args []any
			if q != "SELECT 1" {
				args = []any{1}
			}
			if e := tx.QueryRow(c, q, args...).Scan(&got); e != nil || got != 1 {
				t.Fatal("uncached", got, e)
			}
		}
		for i := range 3 * writerSlots {
			if e := tx.QueryRow(c, fmt.Sprintf("SELECT ? AS n%d", i), i).Scan(&got); e != nil || got != i {
				t.Fatal("bound", i, got, e)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for i, p := range slotTexts(t, w) {
		if p != fmt.Sprintf("SELECT ? AS n%d", i) {
			t.Fatal("unexpected statement set", i, p)
		}
	}
}

func TestPreparedWriterRollback(t *testing.T) {
	w, ctx, epoch := webWriter(t)
	cause := errors.New("abort")
	for i, stage := range []string{"abort", "cancel", "panic", "constraint", "commit"} {
		t.Run(stage, func(t *testing.T) {
			c, cancel := context.WithCancel(ctx)
			defer cancel()
			var err error
			var raised any
			var calls int
			func() {
				defer func() { raised = recover() }()
				err = w.Write(c, epoch, func(c context.Context, tx storage.Tx) error {
					calls++
					if _, e := tx.Exec(c, insertItem, 100, "discard"); e != nil {
						return e
					}
					switch stage {
					case "abort":
						return cause
					case "cancel":
						cancel()
						return nil
					case "panic":
						panic(cause)
					case "constraint":
						_, e := tx.Exec(c, insertItem, 100, "duplicate")
						return e
					case "commit":
						// SQLite checks this foreign key at COMMIT.
						_, e := tx.Exec(c, "INSERT INTO ref(id) VALUES(?)", 999)
						return e
					}
					return nil
				})
			}()
			if calls != 1 || stage == "panic" && raised != cause || stage != "panic" && (raised != nil || err == nil) {
				t.Fatalf("callback count %d panic %v err %v", calls, raised, err)
			}
			if stage == "abort" && !errors.Is(err, cause) || stage == "cancel" && !errors.Is(err, context.Canceled) || errors.Is(err, storage.ErrCommitUnknown) != (stage == "commit") {
				t.Fatalf("unexpected result %v", err)
			}
			if slotTexts(t, w) != [writerSlots]string{} || count(t, w.readers, "SELECT count(*) FROM item WHERE id=100") != 0 {
				t.Fatal("failed writer retained state")
			}
			if e := w.Write(ctx, epoch, func(c context.Context, tx storage.Tx) error {
				_, e := tx.Exec(c, insertItem, i, "ok")
				return e
			}); e != nil {
				t.Fatal(e)
			}
		})
	}
	if count(t, w.readers, "SELECT count(*) FROM item") != 5 {
		t.Fatal("post-failure writes")
	}
}

func TestPreparedWriterFence(t *testing.T) {
	w, ctx, epoch := webWriter(t)
	ok := func(c context.Context, tx storage.Tx) error { _, err := tx.Exec(c, insertItem, 1, "ok"); return err }
	if err := w.Write(ctx, epoch, ok); err != nil {
		t.Fatal(err)
	}
	if _, err := w.db.Exec("UPDATE fons_ownership SET host_epoch='other' WHERE slot=1"); err != nil {
		t.Fatal(err)
	}
	for _, claim := range []string{epoch, "other", ""} {
		if err := w.Write(ctx, claim, func(context.Context, storage.Tx) error { t.Fatal("stale callback"); return nil }); !errors.Is(err, storage.ErrOwnershipLost) {
			t.Fatal("stale writer", err)
		}
		if slotTexts(t, w) != [writerSlots]string{} {
			t.Fatal("stale statements retained")
		}
	}
}

func TestPreparedWriterShutdown(t *testing.T) {
	w, ctx, epoch := webWriter(t)
	c, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	entered, release := make(chan struct{}), make(chan struct{})
	result := make(chan error, 1)
	go func() {
		result <- w.Write(c, epoch, func(c context.Context, tx storage.Tx) error {
			if _, err := tx.Exec(c, insertItem, 1, "pending"); err != nil {
				return err
			}
			close(entered)
			select {
			case <-release:
				return nil
			case <-c.Done():
				return c.Err()
			}
		})
	}()
	select {
	case <-entered:
	case err := <-result:
		t.Fatalf("writer stopped: %v", err)
	case <-c.Done():
		t.Fatal(c.Err())
	}
	if err := w.Read(c, func(c context.Context, tx storage.Tx) error {
		var n int
		if e := tx.QueryRow(c, "SELECT count(*) FROM item").Scan(&n); e != nil {
			return e
		}
		if n != 0 {
			t.Error("uncommitted value exposed")
		}
		if _, e := tx.Exec(c, insertItem, 2, "invalid"); !errors.Is(e, storage.ErrReadOnly) {
			t.Error("reader accepted write", e)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	wait, stop := context.WithTimeout(c, 15*time.Millisecond)
	defer stop()
	if err := w.Write(wait, epoch, func(context.Context, storage.Tx) error { t.Error("started cancelled waiter"); return nil }); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("waiter", err)
	}
	// Closing a database prevents new loans. The active driver connection
	// and its statements must stay usable until the last loan is returned.
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if p := w.db.Stats(); p.InUse != 1 {
		t.Fatalf("closed active connection %+v", p)
	}
	close(release)
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	if p := w.db.Stats(); p.InUse != 0 || p.OpenConnections != 0 {
		t.Fatalf("leaked pool %+v", p)
	}
	if err := w.Write(ctx, epoch, func(context.Context, storage.Tx) error { return nil }); err == nil {
		t.Fatal("write after close")
	}
}

type watchedStmt struct {
	commandStatement
	calls, closed *int
}

func (s watchedStmt) ExecContext(c context.Context, a []driver.NamedValue) (driver.Result, error) {
	(*s.calls)++
	return s.commandStatement.ExecContext(c, a)
}

func (s watchedStmt) Close() error {
	(*s.closed)++
	return s.commandStatement.Close()
}

func TestPreparedWriterConnectionLoss(t *testing.T) {
	w, ctx, epoch := webWriter(t)
	attempts := 0
	fn := func(c context.Context, tx storage.Tx) error {
		attempts++
		_, err := tx.Exec(c, insertItem, attempts, "value")
		return err
	}
	if err := w.Write(ctx, epoch, fn); err != nil {
		t.Fatal(err)
	}
	calls, closed := 0, 0
	conn, err := w.db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	err = conn.Raw(func(raw any) error {
		p := &raw.(*commandConn).slots[0]
		if p.text != insertItem {
			return errors.New("missing statement")
		}
		p.stmt = watchedStmt{p.stmt, &calls, &closed}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = conn.Close(); err != nil {
		t.Fatal(err)
	}
	if err = w.Write(ctx, epoch, fn); err != nil || calls != 1 || closed != 0 {
		t.Fatal("no reuse", err, calls, closed)
	}
	// Retire the physical connection between commands. database/sql must
	// release its statements before closing the driver's SQLite handle.
	conn, err = w.db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = conn.Raw(func(any) error { return driver.ErrBadConn }); !errors.Is(err, driver.ErrBadConn) {
		t.Fatal(err)
	}
	if closed != 1 || w.db.Stats().OpenConnections != 0 {
		t.Fatalf("eviction: %d %+v", closed, w.db.Stats())
	}
	if err = w.Write(ctx, epoch, fn); err != nil {
		t.Fatal(err)
	}
	if attempts != 3 || calls != 1 || closed != 1 || count(t, w.readers, "SELECT count(*) FROM item") != 3 {
		t.Fatal("lost or repeated statement")
	}
}
