//go:build fons_data

package postgres

import (
	"context"
	"errors"
	"strings"
	"testing"

	"fons.dev/fons/internal/control"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/testdb/pgtest"
)

func TestOperationReadSnapshot(t *testing.T) {
	s := initialReceipts(t, pgtest.Postgres(t))
	ctx := t.Context()
	if _, err := s.db.ExecContext(ctx, "INSERT INTO fons_idempotency_windows VALUES ($1,'command',repeat('a',32),1000,3)", s.AppID()); err != nil {
		t.Fatal(err)
	}
	key := control.ReceiptKey{CommandID: "command", IdempotencyScope: "scope", OperationID: strings.Repeat("0", 78) + "1"}
	c := ProbeOperation(ctx, s.own, key)
	var captured *transaction
	if err := s.Read(c, func(c context.Context, tx storage.Tx) error {
		captured = tx.(*transaction)
		if w, ok := captured.MissingReceipt(key); !ok || w.RetiredBeforeMS != 3 || w.RetryWindowMS != 1000 || w.WindowEpoch != strings.Repeat("a", 32) {
			t.Fatal(w)
		}
		other := key
		other.OperationID += "z"
		if _, ok := captured.MissingReceipt(other); ok {
			t.Fatal("cross-operation receipt proof")
		}
		if err := s.Read(c, nil); !errors.Is(err, storage.ErrNestedTransaction) {
			t.Fatal(err)
		}
		if err := tx.QueryRow(c, "SELECT 1").Scan(new(int)); !errors.Is(err, errRepositorySQL) {
			t.Fatal("queried beyond the snapshot", err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, ok := captured.MissingReceipt(key); ok || captured.TransactionScope() != nil {
		t.Fatal("expired proof")
	}
	// A later read or a different generation on this context must still
	// get a normal SQL snapshot, even though the receipt remains absent.
	stale := s.own
	stale.HostEpoch = "old"
	for _, ordinary := range []context.Context{c, ProbeOperation(ctx, stale, key)} {
		if err := s.Read(ordinary, func(c context.Context, tx storage.Tx) error {
			if _, ok := tx.(*transaction).MissingReceipt(key); ok {
				t.Fatal("reused initial proof")
			}
			return tx.QueryRow(c, "SELECT 1").Scan(new(int))
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Write(c, s.own.HostEpoch, func(c context.Context, tx storage.Tx) error {
		if _, ok := tx.(*transaction).MissingReceipt(key); ok {
			t.Fatal("snapshot reused for a write")
		}
		_, err := tx.Exec(c, strings.Replace(receiptSeries, "'app'", "?", 1), s.AppID(), 1, 1)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Read(ProbeOperation(ctx, s.own, key), func(c context.Context, tx storage.Tx) error {
		if _, ok := tx.(*transaction).MissingReceipt(key); ok {
			t.Fatal("receipt hidden")
		}
		var n int
		if err := tx.QueryRow(c, "SELECT count(*) FROM fons_command_receipts WHERE operation_id=?", key.OperationID).Scan(&n); err != nil || n != 1 {
			t.Fatal(n, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, "UPDATE "+s.table+" SET owner_term=owner_term+1"); err != nil {
		t.Fatal(err)
	}
	key.OperationID = strings.Repeat("2", 79)
	if err := s.Read(ProbeOperation(ctx, s.own, key), func(context.Context, storage.Tx) error {
		t.Fatal("snapshot before ownership verification")
		return nil
	}); !errors.Is(err, storage.ErrOwnershipLost) {
		t.Fatal(err)
	}
}
