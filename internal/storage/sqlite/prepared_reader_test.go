//go:build fons_web || fons_data

package sqlite

import (
	"context"
	"database/sql/driver"
	"errors"
	"testing"

	"fons.dev/fons/internal/storage"
)

// A preferred connection must stay read-only between snapshots, including
// after database/sql retires a physical connection with a cached cursor.
func TestPreparedWriterFixedReaders(t *testing.T) {
	w, ctx, epoch := webWriter(t)
	if err := w.Write(ctx, epoch, func(c context.Context, tx storage.Tx) error {
		_, err := tx.Exec(c, insertItem, 1, "first")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	const selectName = "SELECT name FROM item WHERE id=?"
	var old storage.Rows
	var remembered commandStatement
	var released int
	read := func(c context.Context, tx storage.Tx) error {
		if tx.SourceIdentity() != w.Ownership().StorageIdentity {
			t.Fatal("wrong identity")
		}
		rows, e := tx.Query(c, selectName, 1)
		if e != nil {
			return e
		}
		var name string
		if !rows.Next() || rows.Scan(&name) != nil || name != "first" {
			t.Fatal("record mismatch")
		}
		// Leave the cursor open until the callback returns.
		old = rows
		return nil
	}
	for round := range 3 {
		if err := w.Read(RecordCommand(ctx), read); err != nil {
			t.Fatal(err)
		}
		if old.Next() || !errors.Is(old.Err(), storage.ErrTransactionClosed) {
			t.Fatal("escaped cursor")
		}
		conn, err := w.readers.db.Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var only int
		if err = conn.QueryRowContext(ctx, "PRAGMA query_only").Scan(&only); err != nil || only != 1 {
			t.Fatal("lost read guard", round, only, err)
		}
		if round == 1 {
			// Even if a driver client clears query_only, mode=ro remains a
			// separate file-level guard. Retire this handle before reusing it.
			if _, err = conn.ExecContext(ctx, "PRAGMA query_only=OFF"); err != nil {
				t.Fatal(err)
			}
			if _, err = conn.ExecContext(ctx, insertItem, 2, "second"); err == nil {
				t.Fatal("writable reader")
			}
		}
		err = conn.Raw(func(raw any) error {
			p := &raw.(*commandConn).slots[0]
			if p.busy || p.stmt == nil || p.text != selectName {
				return errors.New("missing idle statement")
			}
			switch round {
			case 0:
				p.stmt = &watchedStmt{p.stmt, new(int), &released}
				remembered = p.stmt
			case 1:
				if p.stmt != remembered {
					return errors.New("reader did not reuse its statement")
				}
				return driver.ErrBadConn
			case 2:
				if p.stmt == remembered {
					return errors.New("retained a dead connection")
				}
			}
			return nil
		})
		if round == 1 {
			if !errors.Is(err, driver.ErrBadConn) || released != 1 {
				t.Fatal(err, released)
			}
		} else if err != nil {
			t.Fatal(err)
		}
		_ = conn.Close()
	}
	fail := errors.New("reject snapshot")
	if err := w.Read(RecordCommand(ctx), func(c context.Context, tx storage.Tx) error {
		if e := read(c, tx); e != nil {
			return e
		}
		return fail
	}); !errors.Is(err, fail) {
		t.Fatal("missing rollback", err)
	}
	if old.Next() || !errors.Is(old.Err(), storage.ErrTransactionClosed) {
		t.Fatal("cursor survived rollback")
	}
	// Ordinary projections may reuse fixed SQL without consuming a
	// record-check permit. Cancellation must end the snapshot as well.
	query := ReuseStatements(t.Context())
	cancelled, cancel := context.WithCancel(query)
	defer cancel()
	if err := w.Read(cancelled, func(c context.Context, tx storage.Tx) error {
		if len(w.checks) != 0 {
			t.Fatal("query took a command permit")
		}
		if e := read(c, tx); e != nil {
			return e
		}
		cancel()
		return nil
	}); !errors.Is(err, context.Canceled) {
		t.Fatal("cancelled projection", err)
	}
	if old.Next() || !errors.Is(old.Err(), storage.ErrTransactionClosed) {
		t.Fatal("projection cursor survived cancellation")
	}
	if err := w.Read(query, read); err != nil {
		t.Fatal("reader after rollback", err)
	}
}
