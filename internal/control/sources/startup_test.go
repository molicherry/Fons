//go:build fons_data

package sources

import (
	"context"
	"net"
	"testing"

	"github.com/jackc/pgx/v5"

	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/storage/postgres"
	"fons.dev/fons/internal/testdb"
)

// Real TCP connections accept the clients without ever answering their PG
// startup handshakes. Both databases are required by independent bindings.
func TestIsolatedStartup(t *testing.T) {
	open, refs := stores(t, false)
	r, p := open(true)
	register(t, r, "one")
	register(t, r, "two")
	ctx := t.Context()
	must(t, r.Rebind(ctx, Change{"bind-first", writer, "one", 1}))
	r.Close()
	must(t, p.Close())
	saved := refs["FONS_SOURCE_ONE"]
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	must(t, err)
	defer listener.Close()
	// A listen backlog of two is sufficient to leave both handshakes pending.
	for _, name := range []string{"FONS_SOURCE_ONE", "FONS_SOURCE_TWO"} {
		refs[name] = "postgres://user@" + listener.Addr().String() + "/test?sslmode=disable"
	}
	r, _ = open(false)
	status, e := r.Status(ctx)
	must(t, e)
	if len(status.Sources) != 3 {
		t.Fatal(status)
	}
	for _, s := range status.Sources {
		if s.ID == "primary" && s.State != "ready" || s.ID != "primary" && s.State != "blocked" {
			t.Fatal(status)
		}
	}
	_, e = r.Acquire(ctx, writer)
	testCode(t, e, "DEPENDENCY_BLOCKED")
	stillReady := current(t, r, reader)
	defer stillReady.Release()
	testdb.Count(t, stillReady.Domain, "SELECT count(*) FROM data_sources WHERE enabled=TRUE", 3)
	refs["FONS_SOURCE_ONE"] = saved
	must(t, r.Refresh(ctx, "one"))
	restored := current(t, r, writer)
	defer restored.Release()
	count(t, r, "one", 0)
}

// The host gate is already held when the primary loses its dedicated
// connection. No newly started transaction may pass on a separate pool.
func TestNestedAdmissionAfterLoss(t *testing.T) {
	ctx := t.Context()
	dsn := testdb.Postgres(t)
	p, err := postgres.OpenPrimary(ctx, dsn, "app", "", true)
	must(t, err)
	defer p.Close()
	target, e := postgres.OpenSource(ctx, testdb.Postgres(t), p.Ownership(), core.Identity(), true)
	must(t, e)
	defer target.Close()
	gate := core.NewAdmission(p)
	d, e := gate.Attach("one", target)
	must(t, e)
	observer, e := pgx.Connect(ctx, dsn)
	must(t, e)
	defer observer.Close(context.Background())
	e = gate.Shared(ctx, func(c context.Context) error {
		var stopped bool
		must(t, observer.QueryRow(ctx, `SELECT pg_terminate_backend(pid,1000) FROM pg_locks
        WHERE granted AND locktype='advisory' AND database=(SELECT oid FROM pg_database
        WHERE datname=current_database()) AND classid=$1 AND objid=1 AND objsubid=2`, uint32(0x464f4e53)).Scan(&stopped))
		if !stopped {
			t.Fatal("primary session still active")
		}
		return d.Update(c, func(context.Context, storage.Tx) error {
			t.Fatal("new target work admitted after loss")
			return nil
		})
	})
	testCode(t, e, "OWNERSHIP_LOST")
	testCode(t, d.Check(ctx), "OWNERSHIP_LOST")
}

func TestUncertainControlBlocksTarget(t *testing.T) {
	open, _ := stores(t, false)
	r, p := open(true)
	register(t, r, "one")
	d, err := r.Domain(t.Context(), "one")
	must(t, err)
	p.lose.Store(true)
	err = r.gate.Shared(t.Context(), func(c context.Context) error {
		err := r.primary.Update(c, func(context.Context, storage.Tx) error { return nil })
		testCode(t, err, "COMMIT_UNKNOWN")
		return d.Read(c, func(context.Context, storage.Tx) error { t.Fatal("read admitted"); return nil })
	})
	testCode(t, err, "COMMIT_UNKNOWN")
	testCode(t, d.Check(t.Context()), "COMMIT_UNKNOWN")
}
