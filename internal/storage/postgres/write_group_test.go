//go:build fons_data

package postgres

import (
	"context"
	"errors"
	"net"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"

	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/testdb/pgtest"
)

func TestLostGroupCommit(t *testing.T) {
	ctx := t.Context()
	dsn := pgtest.Postgres(t)
	s := initialReceipts(t, dsn)
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	var lost atomic.Bool
	dial := cfg.DialFunc
	cfg.DialFunc = func(c context.Context, network, addr string) (net.Conn, error) {
		conn, e := dial(c, network, addr)
		if e != nil {
			return nil, e
		}
		return &missingReply{Conn: conn, lost: &lost}, nil
	}
	// Keep the ownership session intact. Drop just the database's
	// successful COMMIT answer for the physical write connection.
	if err = s.db.Close(); err != nil {
		t.Fatal(err)
	}
	s.db = stdlib.OpenDB(*cfg)
	var g []*storage.GroupMember
	for n := range storage.MaxWriteGroup {
		g = append(g, &storage.GroupMember{Context: ctx, Apply: func(c context.Context, t storage.Tx) error {
			if _, e := t.Exec(c, receiptSeries, n+1, n+1); e != nil {
				return e
			}
			t.(*transaction).ReceiptWritten()
			return nil
		}})
	}
	s.commitHistory.Store(1)
	err = s.WriteGroup(ctx, s.own.HostEpoch, g)
	if s.commitHistory.Load() != 1 {
		t.Fatal("unconfirmed commit sampled")
	}
	if !lost.Load() || !errors.Is(err, storage.ErrCommitUnknown) || s.receipts.Load() != 0 {
		t.Fatal("hidden group confirmation", err, s.receipts.Load())
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	next := primary(t, dsn, false)
	if err = next.Barrier(ctx); err != nil {
		t.Fatal(err)
	}
	var n int
	if err = next.db.QueryRowContext(ctx, `SELECT count(*) FROM fons_command_receipts
      WHERE operation_id=lpad(issued_at::text,79,'0') AND issued_at BETWEEN 1 AND $1`, len(g)).Scan(&n); err != nil || n != len(g) {
		t.Fatal("unconfirmed effects after takeover", n, err)
	}
}

func TestGroupSavepoints(t *testing.T) {
	ctx := t.Context()
	s := primary(t, pgtest.Postgres(t), true)
	if _, err := s.db.ExecContext(ctx, `CREATE TABLE effect(id integer PRIMARY KEY, v integer UNIQUE DEFERRABLE INITIALLY DEFERRED, xid xid8 NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	var prior *transaction
	scopes := map[*byte]bool{}
	put := func(id, v int, after func()) *storage.GroupMember {
		return &storage.GroupMember{Context: ctx, Apply: func(c context.Context, tx storage.Tx) error {
			if prior != nil {
				if _, err := prior.Exec(c, "DELETE FROM effect"); !errors.Is(err, storage.ErrTransactionClosed) {
					t.Fatal("cross-member transaction", err)
				}
			}
			current := tx.(*transaction)
			token := current.TransactionScope()
			if token == nil || scopes[token] {
				t.Fatal("missing fresh transaction scope")
			}
			scopes[token] = true
			prior = current
			if err := s.Read(c, nil); !errors.Is(err, storage.ErrNestedTransaction) {
				t.Fatal("nested transaction", err)
			}
			if _, err := tx.Exec(c, "INSERT INTO effect VALUES(?,?,pg_current_xact_id())", id, v); err != nil {
				return err
			}
			current.ReceiptWritten()
			if after != nil {
				after()
			}
			return nil
		}}
	}
	count := func(n, xid int) {
		t.Helper()
		var rows, commits int
		if err := s.db.QueryRowContext(ctx, "SELECT count(*),count(DISTINCT xid) FROM effect").Scan(&rows, &commits); err != nil || rows != n || commits != xid || s.receipts.Load() != uint32(n) {
			t.Fatal("unexpected effects, commits, confirmed samples", rows, commits, s.receipts.Load(), err)
		}
		if h := s.commitHistory.Load(); uint8(h)>>xid != 1 {
			t.Fatal("wrong number of commit samples", h, xid)
		}
		if prior != nil && prior.TransactionScope() != nil {
			t.Fatal("transaction escaped callback")
		}
	}
	// Shift a sentinel for every physical COMMIT, regardless of the
	// actual sync duration. Rejected savepoints must not add samples.
	s.commitHistory.Store(1)
	epoch := s.own.HostEpoch
	if err := s.WriteGroup(ctx, "stale", []*storage.GroupMember{put(1, 1, nil), put(2, 2, nil)}); !errors.Is(err, storage.ErrOwnershipLost) {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(ctx)
	defer cancel()
	g := []*storage.GroupMember{put(1, 1, nil), put(1, 1, nil), put(2, 2, cancel), put(3, 3, nil)}
	g[2].Context = canceled
	if err := s.WriteGroup(ctx, epoch, g); err != nil {
		t.Fatal(err)
	}
	if g[0].Err != nil || g[1].Err == nil || fault.Public(g[1].Err).Code != "CONFLICT" || !errors.Is(g[2].Err, context.Canceled) || g[3].Err != nil {
		t.Fatal("wrong individual outcomes", g[0].Err, g[1].Err, g[2].Err, g[3].Err)
	}
	count(2, 1)
	g = []*storage.GroupMember{put(4, 4, func() { panic("owner") }), put(5, 5, nil), put(6, 6, nil)}
	g[1].Context = canceled
	if err := s.WriteGroup(ctx, epoch, g); err != nil || g[0].Panic != "owner" || g[0].Err == nil || !errors.Is(g[1].Err, context.Canceled) || g[2].Err != nil {
		t.Fatal("callback isolation", err)
	}
	count(3, 2)
	// A deferred violation is known only at COMMIT. All provisional
	// successes must remain unconfirmed and the plan sample unchanged.
	err := s.WriteGroup(ctx, epoch, []*storage.GroupMember{put(7, 7, nil), put(8, 7, nil)})
	if err == nil || fault.Public(err).Code != "CONFLICT" {
		t.Fatal("deferred constraint", err)
	}
	count(3, 2)
	if err := s.WriteGroup(ctx, epoch, []*storage.GroupMember{put(7, 7, nil), nil}); err == nil || fault.Public(err).Reason != "transaction.group-member" {
		t.Fatal("invalid member", err)
	}
	g = []*storage.GroupMember{put(7, 7, nil), put(8, 8, nil)}
	g[0].Context = context.WithValue(ctx, transactionKey{}, true)
	if err := s.WriteGroup(ctx, epoch, g); err != nil || !errors.Is(g[0].Err, storage.ErrNestedTransaction) || g[1].Err != nil {
		t.Fatal("nested member", err)
	}
	count(4, 3)
	for _, n := range []int{0, 1, storage.MaxWriteGroup + 1} {
		if err := s.WriteGroup(ctx, epoch, make([]*storage.GroupMember, n)); err == nil || fault.Public(err).Code != "INVALID_ARGUMENT" {
			t.Fatal("invalid size", n, err)
		}
	}
}
