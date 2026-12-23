//go:build fons_data

package sources

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"fons.dev/fons/internal/control"
	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/storage/postgres"
	"fons.dev/fons/internal/storage/sqlite"
	"fons.dev/fons/internal/testdb"
)

var writer = Key{"example.writer", "write"}
var reader = Key{"example.reader", "read"}

type uncertain struct {
	storage.Database
	lose atomic.Bool
}

func (u *uncertain) Write(c context.Context, epoch string, f func(context.Context, storage.Tx) error) error {
	err := u.Database.Write(c, epoch, f)
	if err == nil && u.lose.Swap(false) {
		return storage.ErrCommitUnknown
	}
	return err
}
func stores(t *testing.T, pg bool) (func(bool) (*Registry, *uncertain), map[string]string) {
	ctx := t.Context()
	primary := filepath.Join(t.TempDir(), "app.db")
	driver := "sqlite"
	if pg {
		primary = testdb.Postgres(t)
		driver = "postgres"
	}
	dsns := map[string]string{"FONS_SOURCE_ONE": testdb.Postgres(t), "FONS_SOURCE_TWO": testdb.Postgres(t)}
	return func(init bool) (*Registry, *uncertain) {
		var db storage.Database
		var err error
		m := sqlite.ControlMigrations()
		if pg {
			db, err = postgres.OpenPrimary(ctx, primary, "app", "", init)
			m = postgres.ControlMigrations()
		} else {
			db, err = sqlite.Open(ctx, primary, "app", init)
		}
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		if err = db.Migrate(ctx, db.Ownership().HostEpoch, append(m, Migration(pg))); err != nil {
			t.Fatal(err)
		}
		if err = sqlite.NewControl(db).Seed(ctx, control.Seed{}); err != nil {
			t.Fatal(err)
		}
		u := &uncertain{Database: db}
		gate := core.NewAdmission(u)
		p, err := gate.Attach("primary", u)
		if err != nil {
			t.Fatal(err)
		}
		r, err := Open(ctx, gate, p, driver, Options{Keys: []Key{writer, reader}, Resolve: func(ref string) string { return dsns[ref] }, Prepare: func(ctx context.Context, d storage.Database) error {
			return d.Migrate(ctx, d.Ownership().HostEpoch, []storage.Migration{{Owner: "example", ID: "1", SQL: "CREATE TABLE results(id TEXT PRIMARY KEY)"}})
		}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(r.Close)
		return r, u
	}, dsns
}
func must(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}
func testCode(t *testing.T, e error, want string) {
	t.Helper()
	if e == nil || fault.Public(e).Code != want {
		t.Fatalf("wanted %s got %v", want, e)
	}
}
func current(t *testing.T, r *Registry, k Key) *Lease {
	t.Helper()
	l, e := r.Acquire(t.Context(), k)
	must(t, e)
	return l
}
func count(t *testing.T, r *Registry, id string, want int) {
	t.Helper()
	d, err := r.Domain(t.Context(), id)
	must(t, err)
	var n int
	must(t, d.Read(t.Context(), func(c context.Context, tx storage.Tx) error {
		return tx.QueryRow(c, "SELECT count(*) FROM results").Scan(&n)
	}))
	if n != want {
		t.Fatal(id, n, want)
	}
}
func register(t *testing.T, r *Registry, id string) {
	t.Helper()
	v := Registration{"add-" + id, id, "FONS_SOURCE_" + strings.ToUpper(id)}
	must(t, r.Register(t.Context(), v))
	must(t, r.Register(t.Context(), v))
}
func TestRebind(t *testing.T) {
	for _, pg := range []bool{false, true} {
		t.Run(map[bool]string{false: "sqlite", true: "postgres"}[pg], func(t *testing.T) {
			open, refs := stores(t, pg)
			ctx := t.Context()
			r, db := open(true)
			register(t, r, "one")
			register(t, r, "two")
			refs["FONS_SOURCE_ALIAS"] = refs["FONS_SOURCE_ONE"]
			testCode(t, r.Register(ctx, Registration{"alias", "alias", "FONS_SOURCE_ALIAS"}), "CONFLICT")
			testCode(t, r.Register(ctx, Registration{"unsafe", "unsafe", "postgres://x"}), "INVALID_ARGUMENT")
			for _, k := range []Key{writer, reader} {
				must(t, r.Rebind(ctx, Change{"bind-" + k.ID, k, "one", 1}))
			}
			w, q := current(t, r, writer), current(t, r, reader)
			if w.Domain.Generation() != q.Domain.Generation() {
				t.Fatal("pool not shared")
			}
			q.Release()
			testCode(t, q.Domain.Check(ctx), "NOT_READY")
			dep := core.Dependency{OwnerID: "quota", ContractID: "quota.get", Kind: "record", Resource: "account", Version: "1", SourceID: "primary", Generation: r.primary.Generation()}
			testCode(t, w.Domain.ValidateDependencies([]core.Dependency{dep}), "INVALID_ARGUMENT")
			dep.DisplayOnly = true
			must(t, w.Domain.ValidateDependencies([]core.Dependency{dep}))
			pause, release, write, move := make(chan struct{}), make(chan struct{}), make(chan error, 1), make(chan error, 1)
			go func() {
				write <- w.Domain.Update(ctx, func(x context.Context, tx storage.Tx) error {
					if _, e := tx.Exec(x, "INSERT INTO results VALUES(?)", "id"); e != nil {
						return e
					}
					close(pause)
					select {
					case <-x.Done():
						return x.Err()
					case <-release:
						return nil
					}
				})
			}()
			select {
			case <-pause:
			case err := <-write:
				t.Fatal(err)
			}
			change := Change{"switch", writer, "two", 2}
			go func() { move <- r.Rebind(ctx, change) }()
			select {
			case e := <-move:
				t.Fatal("did not drain", e)
			case <-time.After(30 * time.Millisecond):
			}
			close(release)
			must(t, <-write)
			must(t, <-move)
			must(t, r.Rebind(ctx, change))
			testCode(t, r.Rebind(ctx, Change{"switch", writer, "one", 3}), "CONFLICT")
			testCode(t, w.Domain.Update(ctx, func(context.Context, storage.Tx) error { t.Fatal("old handle executed"); return nil }), "STALE_PLAN")
			count(t, r, "one", 1)
			count(t, r, "two", 0)
			q = current(t, r, reader)
			refs["FONS_SOURCE_ONE"] = refs["FONS_SOURCE_TWO"]
			testCode(t, r.Refresh(ctx, "one"), "CONFLICT")
			_, e := r.Acquire(ctx, reader)
			testCode(t, e, "DEPENDENCY_BLOCKED")
			must(t, current(t, r, writer).Domain.Check(ctx))
			refs["FONS_SOURCE_ONE"] = refs["FONS_SOURCE_ALIAS"]
			must(t, r.Refresh(ctx, "one"))
			if q.Domain.Generation() == current(t, r, reader).Domain.Generation() {
				t.Fatal("reused generation")
			}
			testCode(t, q.Domain.Check(ctx), "NOT_READY")
			// Hide the primary binding COMMIT acknowledgement. Both writes and
			// lookups must wait for startup to read the durable decision.
			back := Change{"switch-back", writer, "one", 3}
			db.lose.Store(true)
			testCode(t, r.Rebind(ctx, back), "COMMIT_UNKNOWN")
			_, e = r.Acquire(ctx, writer)
			testCode(t, e, "OWNERSHIP_LOST")
			r.Close()
			must(t, db.Close())
			r, _ = open(false)
			must(t, r.Rebind(ctx, back))
			b := current(t, r, writer).Binding
			if b.Source != "one" || b.Revision != 4 {
				t.Fatal(b)
			}
			count(t, r, "one", 1)
			count(t, r, "two", 0)
		})
	}
}

func TestPendingRegistrationAndTransactionScope(t *testing.T) {
	open, env := stores(t, false)
	r, p := open(true)
	ctx := t.Context()
	dsn := env["FONS_SOURCE_ONE"]
	delete(env, "FONS_SOURCE_ONE")
	testCode(t, r.Register(ctx, Registration{"add-one", "one", "FONS_SOURCE_ONE"}), "DEPENDENCY_BLOCKED")
	previous := r.byID["one"].StorageID
	r.Close()
	must(t, p.Close())
	r, _ = open(false)
	env["FONS_SOURCE_ONE"] = dsn
	register(t, r, "one")
	d, e := r.Domain(ctx, "one")
	must(t, e)
	if d.Ownership().StorageIdentity != previous {
		t.Fatal("lost staged identity")
	}
	must(t, d.Update(ctx, func(c context.Context, tx storage.Tx) error {
		if err := r.primary.Update(c, nil); !errors.Is(err, storage.ErrNestedTransaction) {
			t.Fatal(err)
		}
		if err := r.Refresh(c, "one"); !errors.Is(err, storage.ErrNestedTransaction) {
			t.Fatal(err)
		}
		return nil
	}))
}
