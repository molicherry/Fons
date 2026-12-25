//go:build fons_data

package postgres

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/testdb/pgtest"
)

const app = "test.app"

func primary(t *testing.T, dsn string, init bool) *Store {
	t.Helper()
	s, err := OpenPrimary(t.Context(), dsn, app, "", init)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}
func observer(t *testing.T, dsn string) *pgx.Conn {
	c, e := pgx.Connect(t.Context(), dsn)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { c.Close(context.Background()) })
	return c
}
func terminate(t *testing.T, c *pgx.Conn, pid uint32) {
	t.Helper()
	var ok bool
	if err := c.QueryRow(t.Context(), "SELECT pg_terminate_backend($1,1000)", int32(pid)).Scan(&ok); err != nil || !ok {
		t.Fatal(err, ok)
	}
}

func awaitRelease(t *testing.T, c *pgx.Conn) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for {
		var free bool
		if err := c.QueryRow(t.Context(), `SELECT NOT EXISTS (SELECT 1 FROM pg_locks WHERE locktype='advisory' AND database=(SELECT oid FROM pg_database WHERE datname=current_database()) AND classid=$1 AND objid=1 AND objsubid=2 AND granted)`, uint32(lockClass)).Scan(&free); err != nil {
			t.Fatal(err)
		}
		if free {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("dedicated session still holds slot")
		}
		time.Sleep(5 * time.Millisecond)
	}
}
func TestBoundedApplicationPlans(t *testing.T) {
	for _, tc := range []struct{ requested, bound int }{{512, 128}, {4, 4}, {0, 0}} {
		t.Run(fmt.Sprint(tc.requested), func(t *testing.T) {
			ctx := t.Context()
			u, err := url.Parse(pgtest.Postgres(t))
			if err != nil {
				t.Fatal("fixture URL")
			}
			params := u.Query()
			params.Set("statement_cache_capacity", fmt.Sprint(tc.requested))
			u.RawQuery = params.Encode()
			s := primary(t, u.String(), true)
			if s.keeper.Config().DefaultQueryExecMode != pgx.QueryExecModeExec {
				t.Fatal("dedicated session must not use the application cache")
			}
			// Pin a physical connection. Inspect the actual server-side
			// statements after more distinct queries than fit in the cache.
			conn, err := s.db.Conn(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			for i := range 144 {
				var v int
				if err := conn.QueryRowContext(ctx, fmt.Sprintf("SELECT $1::integer AS plan_%d", i), i).Scan(&v); err != nil || v != i {
					t.Fatal(err, v)
				}
			}
			var count int
			for range 2 { // pgx deallocates evicted statements on the next call
				if err := conn.QueryRowContext(ctx, "SELECT count(*) FROM pg_prepared_statements").Scan(&count); err != nil {
					t.Fatal(err)
				}
			}
			if count != tc.bound {
				t.Fatalf("prepared statements got %d want %d", count, tc.bound)
			}
			if err = s.Verify(ctx); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestKeeperProbePlan(t *testing.T) {
	for _, capacity := range []int{0, 1, 512} {
		t.Run(fmt.Sprint(capacity), func(t *testing.T) {
			u, err := url.Parse(pgtest.Postgres(t))
			if err != nil {
				t.Fatal("fixture URL")
			}
			q := u.Query()
			q.Set("statement_cache_capacity", fmt.Sprint(capacity))
			u.RawQuery = q.Encode()
			s := primary(t, u.String(), true)
			ctx := t.Context()
			for range 12 {
				if err := s.Verify(ctx); err != nil {
					t.Fatal(err)
				}
			}
			// Hold the keeper permit across inspection and an explicit unlock.
			// The monitor can also issue probes, so count actual executions.
			func() {
				s.permit <- struct{}{}
				defer func() { <-s.permit }()
				var statements, probes int
				var executed uint64
				err := s.keeper.QueryRow(ctx, `SELECT count(*),count(*) FILTER (WHERE statement=$1),
     COALESCE(sum(generic_plans + custom_plans) FILTER (WHERE statement=$1),0)::bigint
     FROM pg_prepared_statements`, ownershipProbe).Scan(&statements, &probes, &executed)
				if err != nil {
					t.Fatal(err)
				}
				want := min(1, capacity)
				issued := s.probes.Load()
				if statements != want || probes != want || issued < 13 || executed != uint64(want)*issued {
					t.Fatalf("capacity %d, prepared %d, ownership statements %d, executed %d, issued %d", capacity, statements, probes, executed, issued)
				}
				var unlocked bool
				if err := s.keeper.QueryRow(ctx, "SELECT pg_advisory_unlock($1,1)", int32(lockClass)).Scan(&unlocked); err != nil || !unlocked {
					t.Fatal("unlock", err)
				}
			}()
			for range 2 {
				if err := s.Verify(ctx); !errors.Is(err, storage.ErrOwnershipLost) {
					t.Fatal("stale ownership", err)
				}
			}
		})
	}
}

func TestPrimaryHandover(t *testing.T) {
	dsn := pgtest.Postgres(t)
	h1 := primary(t, dsn, true)
	c := observer(t, dsn)
	ctx := t.Context()
	epoch := h1.own.HostEpoch
	if h, e := OpenPrimary(ctx, dsn, "other", "", true); h != nil || !errors.Is(e, ErrOccupied) {
		t.Fatal("second slot", e)
	}
	if err := h1.Migrate(ctx, epoch, []storage.Migration{{Owner: "test", ID: "01", SQL: "CREATE TABLE data(i INTEGER); INSERT INTO data VALUES(0)"}}); err != nil {
		t.Fatal(err)
	}
	p2, finish, done := make(chan int32, 1), make(chan struct{}), make(chan error, 1)
	go func() {
		done <- h1.Write(ctx, epoch, func(txctx context.Context, tx storage.Tx) error {
			var pid int32
			if err := tx.QueryRow(txctx, "SELECT pg_backend_pid()").Scan(&pid); err != nil {
				return err
			}
			p2 <- pid
			select {
			case <-finish:
			case <-txctx.Done():
				return txctx.Err()
			}
			_, e := tx.Exec(txctx, "UPDATE data SET i=i+?", 1)
			return e
		})
	}()
	var pid int32
	select {
	case pid = <-p2:
	case err := <-done:
		t.Fatal(err)
	}
	terminate(t, c, h1.keeper.PgConn().PID())
	if err := h1.Verify(ctx); !errors.Is(err, storage.ErrOwnershipLost) {
		t.Fatal("missing lock not observed", err)
	}
	reject := func(context.Context, storage.Tx) error { t.Fatal("stale write admitted"); return nil }
	if err := h1.Write(ctx, epoch, reject); !errors.Is(err, storage.ErrOwnershipLost) {
		t.Fatal(err)
	}
	short, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	h, e := OpenPrimary(short, dsn, app, "", false)
	cancel()
	if e == nil || h != nil {
		t.Fatal("takeover admitted on timeout")
	}
	// A cancelled client can return before PostgreSQL releases its session
	// lock. Wait for the actual release before attempting the next owner.
	awaitRelease(t, c)
	type result struct {
		h   *Store
		err error
	}
	opened := make(chan result, 1)
	go func() { h, e := OpenPrimary(ctx, dsn, app, "", false); opened <- result{h, e} }()
	deadline := time.Now().Add(1500 * time.Millisecond)
	for {
		var waiting bool
		err := c.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_stat_activity WHERE datname=current_database() AND $1=ANY(pg_blocking_pids(pid)) AND query LIKE '%FOR UPDATE%')`, pid).Scan(&waiting)
		if err != nil {
			t.Fatal(err)
		}
		if waiting {
			t.Log("P2 confirmed via pg_blocking_pids")
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no FOR UPDATE wait")
		}
		time.Sleep(5 * time.Millisecond)
	}
	select {
	case <-opened:
		t.Fatal("handover bypassed row lock")
	default:
	}
	close(finish)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	r := <-opened
	if r.err != nil {
		t.Fatal(r.err)
	}
	defer r.h.Close()
	if r.h.own.OwnerTerm != 2 || r.h.own.HostEpoch == epoch || r.h.own.OwnerLineage != h1.own.OwnerLineage {
		t.Fatal("handover tuple")
	}
	var count int
	if e := c.QueryRow(ctx, `SELECT i FROM data`).Scan(&count); e != nil || count != 1 {
		t.Fatal(e, count)
	}
	t.Logf("A01-03 term=%d -> %d epoch_changed=%t owner_lineage_preserved=%t committed_effects=%d", h1.own.OwnerTerm, r.h.own.OwnerTerm, r.h.own.HostEpoch != epoch, r.h.own.OwnerLineage == h1.own.OwnerLineage, count)
	if err := r.h.Write(ctx, epoch, reject); !errors.Is(err, storage.ErrOwnershipLost) {
		t.Fatal(err)
	}
	if err := h1.Write(ctx, epoch, reject); !errors.Is(err, storage.ErrOwnershipLost) {
		t.Fatal(err)
	}
}

func TestSourceFencing(t *testing.T) {
	ctx := t.Context()
	dsn := pgtest.Postgres(t)
	old := storage.Ownership{AppID: app, HostEpoch: id(), OwnerTerm: 1, OwnerLineage: id()}
	a, e := OpenSource(ctx, dsn, old, "", true)
	if e != nil {
		t.Fatal(e)
	}
	defer a.Close()
	identity := a.own.StorageIdentity
	if _, e := OpenPrimary(ctx, dsn, app, "", true); !errors.Is(e, ErrIdentity) {
		t.Fatal("second ownership row", e)
	}
	b, e := OpenSource(ctx, dsn, old, identity, false)
	if e != nil {
		t.Fatal(e)
	}
	b.Close()
	next := old
	next.OwnerTerm++
	next.HostEpoch = id()
	if e = a.Write(ctx, old.HostEpoch, func(c context.Context, tx storage.Tx) error {
		short, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
		defer cancel()
		if n, err := OpenSource(short, dsn, next, identity, false); n != nil || err == nil {
			t.Fatal("target handover bypassed writer")
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
	b, e = OpenSource(ctx, dsn, next, identity, false)
	if e != nil {
		t.Fatal(e)
	}
	defer b.Close()
	for _, edit := range []func(*storage.Ownership){func(v *storage.Ownership) { *v = old }, func(v *storage.Ownership) { v.HostEpoch = id() }, func(v *storage.Ownership) { v.OwnerLineage = id(); v.OwnerTerm++ }} {
		stale := next
		edit(&stale)
		if x, err := OpenSource(ctx, dsn, stale, identity, false); x != nil || err == nil {
			t.Fatal("accepted stale request")
		}
	}
	if err := a.Barrier(ctx); !errors.Is(err, storage.ErrOwnershipLost) {
		t.Fatal(err)
	}
	if err := b.Barrier(ctx); err != nil {
		t.Fatal(err)
	}
}

type missingReply struct {
	net.Conn
	lost *atomic.Bool
}

func (c *missingReply) Read(p []byte) (int, error) {
	n, e := c.Conn.Read(p)
	if bytes.Contains(p[:n], []byte("COMMIT\x00")) {
		c.lost.Store(true)
		_ = c.Close()
		return 0, io.EOF
	}
	return n, e
}

func TestLostHandoverCommit(t *testing.T) {
	ctx := t.Context()
	dsn := pgtest.Postgres(t)
	h := primary(t, dsn, true)
	h.Close()
	config, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	var lost atomic.Bool
	dial := config.DialFunc
	config.DialFunc = func(ctx context.Context, network, addr string) (net.Conn, error) {
		c, e := dial(ctx, network, addr)
		if e != nil {
			return nil, e
		}
		return &missingReply{Conn: c, lost: &lost}, nil
	}
	c, err := pgx.ConnectConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	defer closeSession(c)
	if _, err = c.Exec(ctx, `SELECT pg_advisory_lock($1,1)`, int32(lockClass)); err != nil {
		t.Fatal(err)
	}
	_, err = takeover(ctx, c, primaryTable, storage.Ownership{AppID: app}, "", false, nil)
	if !lost.Load() || !errors.Is(err, storage.ErrCommitUnknown) {
		t.Fatal("hidden takeover ack", err)
	}
	awaitRelease(t, observer(t, dsn))
	n := primary(t, dsn, false)
	if n.own.OwnerTerm != 3 {
		t.Fatal("lost committed epoch not recovered", n.own.OwnerTerm)
	}
}

func TestTargetDDL(t *testing.T) {
	data, err := os.ReadFile("../../../docs/contracts/data-execution.postgres.sql")
	if err != nil || !strings.Contains(string(data), "CREATE TABLE "+targetTable+ownershipDDL+";") {
		t.Fatal("ownership DDL differs from the contract", err)
	}
}

func TestRejectLegacyBeforeOwnership(t *testing.T) {
	ctx := t.Context()
	dsn := pgtest.NonUTF8(t)
	if db, err := OpenPrimary(ctx, dsn, app, "", true); db != nil || !errors.Is(err, storage.ErrMigration) {
		t.Fatal(db, err)
	}
	c := observer(t, dsn)
	var untouched bool
	if err := c.QueryRow(ctx, `SELECT to_regclass('public.fons_ownership') IS NULL AND to_regclass('public.schema_migrations') IS NULL`).Scan(&untouched); err != nil || !untouched {
		t.Fatal("incompatible database was modified", err)
	}
}

func TestTransactionsAndInventory(t *testing.T) {
	ctx := t.Context()
	dsn := pgtest.Postgres(t)
	s := primary(t, dsn, true)
	epoch := s.own.HostEpoch
	m := []storage.Migration{{Owner: "app", ID: "1", SQL: "CREATE TABLE private_data(v TEXT)"}}
	for range 2 {
		if err := s.Migrate(ctx, epoch, m); err != nil {
			t.Fatal(err)
		}
	}
	m[0].SQL += " "
	if !errors.Is(s.Migrate(ctx, epoch, m), storage.ErrMigration) {
		t.Fatal("migration drift")
	}
	var leaked storage.Tx
	rollback := errors.New("cancel")
	e := s.Write(ctx, epoch, func(c context.Context, tx storage.Tx) error {
		leaked = tx
		for _, q := range []string{"COMMIT", "WITH x AS (DELETE FROM private_data) SELECT 1; COMMIT", "WITH x AS (SELECT 1) SELECT $1", "WITH x AS (SELECT 1) SELECT 1 --"} {
			if err := tx.QueryRow(c, q).Scan(); err == nil {
				t.Fatal(q)
			}
		}
		if !errors.Is(s.Read(c, nil), storage.ErrNestedTransaction) {
			t.Fatal("nested read")
		}
		for _, q := range []string{"COMMIT", "SELECT 1;ROLLBACK", "BEGIN", "UPDATE private_data SET v='a';END"} {
			if _, e := tx.Exec(c, q); e == nil {
				t.Fatal(q)
			}
		}
		if _, err := tx.Exec(c, "INSERT INTO private_data(v) VALUES(?)", "data"); err != nil {
			return err
		}
		return rollback
	})
	if !errors.Is(e, rollback) {
		t.Fatal(e)
	}
	if e = leaked.QueryRow(ctx, "WITH x AS (SELECT 1) SELECT 1").Scan(); !errors.Is(e, storage.ErrTransactionClosed) {
		t.Fatal(e)
	}
	if _, e = leaked.Exec(ctx, `DELETE FROM private_data`); !errors.Is(e, storage.ErrTransactionClosed) {
		t.Fatal(e)
	}
	if e := s.Read(ctx, func(c context.Context, tx storage.Tx) error {
		if err := tx.QueryRow(c, "WITH x AS (DELETE FROM private_data) SELECT 1").Scan(); !errors.Is(err, storage.ErrReadOnly) {
			t.Fatal(err)
		}
		if _, e := tx.Exec(c, "DELETE FROM private_data"); !errors.Is(e, storage.ErrReadOnly) {
			t.Fatal(e)
		}
		var n int
		if e := tx.QueryRow(c, "SELECT COUNT(*) FROM private_data WHERE v IN (?, '?')", "data").Scan(&n); e != nil || n != 0 {
			t.Fatal(n, e)
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
}
