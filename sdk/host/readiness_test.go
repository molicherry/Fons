package host

import (
	"context"
	"database/sql"
	"errors"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/storage/sqlite"
	fons "fons.dev/fons/sdk/go"
)

func TestPublicScopeBudget(t *testing.T) {
	ctx := t.Context()
	c := tiny(t)
	var scope fons.Scope
	c.Modules[0].Start = func(_ context.Context, s fons.Scope) error { scope = s; return nil }
	h, err := Open(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close(ctx)
	if _, ok := scope.(interface{ Close(context.Context) error }); ok {
		t.Error("application can close its Host-owned scope")
	}
	var exits, closed atomic.Int32
	release := make(chan struct{}, 1)
	job := func(c context.Context) error {
		defer exits.Add(1)
		select {
		case <-c.Done():
			return c.Err()
		case <-release:
			return nil
		}
	}
	// Invoke registration concurrently on one actual generation.
	errs := make(chan error, 48)
	var wg sync.WaitGroup
	for range 48 {
		wg.Go(func() { errs <- scope.Go("job", job) })
	}
	wg.Wait()
	close(errs)
	success := 0
	for err := range errs {
		if err == nil {
			success++
		} else {
			checkCode(t, err, "RESOURCE_EXHAUSTED")
		}
	}
	if success != 32 {
		t.Fatalf("admitted %d workers", success)
	}
	release <- struct{}{}
	for deadline := time.Now().Add(3 * time.Second); ; {
		err = scope.Go("next", job)
		if err == nil {
			break
		}
		checkCode(t, err, "RESOURCE_EXHAUSTED")
		if time.Now().After(deadline) {
			t.Fatal("slot not reclaimed")
		}
		runtime.Gosched()
	}
	if exits.Load() != 1 {
		t.Fatal("worker permit released before return")
	}
	checkCode(t, scope.Go("bad", nil), "INVALID_ARGUMENT")
	checkCode(t, scope.OnClose(strings.Repeat("a", 128), job), "INVALID_ARGUMENT")
	checkCode(t, scope.Go(string([]byte{0xff}), job), "INVALID_ARGUMENT")
	for range 128 {
		if e := scope.OnClose("resource", func(context.Context) error { closed.Add(1); return nil }); e != nil {
			t.Fatal(e)
		}
	}
	checkCode(t, scope.OnClose("overflow", job), "RESOURCE_EXHAUSTED")
	if e := h.Close(ctx); e != nil || exits.Load() != 33 || closed.Load() != 128 {
		t.Fatal(e, exits.Load(), closed.Load())
	}
	checkCode(t, scope.Go("after", job), "NOT_READY")
	checkCode(t, scope.OnClose("after", job), "NOT_READY")
}

// A module that failed while serving must not silently keep admitting
// calls. Shutdown still drains actual work and returns a redacted error.
func TestRequiredWorkerFailure(t *testing.T) {
	ctx := t.Context()
	c := tiny(t)
	stop := make(chan struct{})
	var scope fons.Scope
	c.Modules[0].Start = func(_ context.Context, s fons.Scope) error {
		scope = s
		return s.Go("required", func(c context.Context) error {
			select {
			case <-stop:
				return errors.New("private worker details")
			case <-c.Done():
				return c.Err()
			}
		})
	}
	h, err := Open(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close(ctx)
	peer, err := Open(ctx, tiny(t))
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close(ctx)
	if err = h.ChangeAccess(ctx, func() {}); err != nil {
		t.Fatal(err)
	}
	close(stop)
	for deadline := time.Now().Add(2 * time.Second); ; {
		err = h.ChangeAccess(ctx, func() {})
		if err != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("failed worker still serving")
		}
		runtime.Gosched()
	}
	checkCode(t, err, "NOT_READY")
	checkCode(t, scope.Go("late", func(context.Context) error { return nil }), "NOT_READY")
	if result, err := h.Query(ctx, "fixture.get", nil); result != nil {
		t.Fatal("failed worker returned a result")
	} else {
		checkCode(t, err, "NOT_READY")
	}
	if err = peer.ChangeAccess(ctx, func() {}); err != nil {
		t.Fatal("failure leaked across hosts", err)
	}
	err = h.Close(ctx)
	checkCode(t, err, "INTERNAL")
	var detail *fons.Error
	if !errors.As(err, &detail) || strings.Contains(detail.Message+detail.Reason, "private worker details") {
		t.Fatal("worker failure was not redacted")
	}
	c.Create = false
	c.Modules[0].Start = nil
	h, err = Open(ctx, c)
	if err != nil {
		t.Fatal("fresh generation remained blocked", err)
	}
	if err = h.Close(ctx); err != nil {
		t.Fatal(err)
	}
}

// A test program cannot change its own digest. Give the stopped fixture
// a different old selection, exactly as an offline upgrade would require.
func upgradeFixture(t *testing.T, c Config) Config {
	t.Helper()
	h, err := Open(t.Context(), c)
	if err != nil {
		t.Fatal(err)
	}
	if err = h.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	c.UpgradeFrom = "sha256:" + strings.Repeat("1", 64)
	u := sqlite.FileURL(c.Database)
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("UPDATE module_selections SET release=?", c.UpgradeFrom); err != nil {
		t.Fatal(err)
	}
	c.Create = false
	c.Revision++
	return c
}

func TestPartialOwnerLedger(t *testing.T) {
	c := tiny(t)
	c.Modules = append(c.Modules, fons.Module{ID: "example.two", Version: "1.0.0"})
	c = upgradeFixture(t, c)
	c.Modules[0].Migrations = []string{"CREATE TABLE first_record(id INTEGER PRIMARY KEY)"}
	c.Modules[1].Migrations = []string{"CREATE TABLE second_record(id INTEGER PRIMARY KEY)"}
	// Only one owner has advanced. A single atomic Migrate cannot create
	// this state, even if the process dies before updating the selections.
	db, err := sqlite.Open(t.Context(), c.Database, c.AppID, false)
	if err != nil {
		t.Fatal(err)
	}
	err = db.Migrate(t.Context(), db.Ownership().HostEpoch, append(sqlite.ControlMigrations(), storage.Migration{Owner: c.Modules[0].ID, ID: "0001", SQL: c.Modules[0].Migrations[0]}))
	if e := db.Close(); e != nil || err != nil {
		t.Fatal(e, err)
	}
	h, err := Open(t.Context(), c)
	if h != nil {
		_ = h.Close(t.Context())
	}
	checkCode(t, err, "UNSUPPORTED_VERSION")
	verifyUntouched(t, c, "second_record")

	// Complete both ledgers in the stopped fixture. This is the valid
	// interruption between the migration and selection transactions.
	i, err := register(c)
	if err != nil {
		t.Fatal(err)
	}
	db, err = sqlite.Open(t.Context(), c.Database, c.AppID, false)
	if err != nil {
		t.Fatal(err)
	}
	err = db.Migrate(t.Context(), db.Ownership().HostEpoch, i.migrations)
	if e := db.Close(); e != nil || err != nil {
		t.Fatal(e, err)
	}
	h, err = Open(t.Context(), c)
	if err != nil {
		t.Fatal("complete owner set was rejected", err)
	}
	if err = h.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func verifyUntouched(t *testing.T, c Config, table string) {
	t.Helper()
	u := sqlite.FileURL(c.Database)
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var found, changed int
	err = db.QueryRow("SELECT (SELECT count(*) FROM sqlite_schema WHERE name=?),(SELECT count(*) FROM module_selections WHERE release<>? OR revision<>1)", table, c.UpgradeFrom).Scan(&found, &changed)
	if err != nil || found != 0 || changed != 0 {
		t.Fatal("rejected upgrade changed offline selection or schema", err, found, changed)
	}
}

// Returning Canceled before the Host cancels is still a failed worker.
// Observe the failure before returning from Start to remove scheduling races.
func TestWorkerStartupFailure(t *testing.T) {
	c := tiny(t)
	var cleaned atomic.Int32
	var observed bool
	c.Modules[0].Start = func(_ context.Context, s fons.Scope) error {
		if err := s.OnClose("cleanup", func(context.Context) error {
			cleaned.Add(1)
			return nil
		}); err != nil {
			return err
		}
		if err := s.Go("startup", func(context.Context) error { return context.Canceled }); err != nil {
			return err
		}
		failed := &s.(*resources).health.failed
		for deadline := time.Now().Add(3 * time.Second); !failed.Load(); {
			if time.Now().After(deadline) {
				return errors.New("worker was not observed")
			}
			runtime.Gosched()
		}
		observed = true
		return nil
	}
	h, err := Open(t.Context(), c)
	if h != nil {
		_ = h.Close(t.Context())
		t.Fatal("opened failed generation")
	}
	checkCode(t, err, "DEPENDENCY_BLOCKED")
	if !observed || cleaned.Load() != 1 {
		t.Fatal("missing failure or generation cleanup")
	}
	c.Modules[0].Start = nil
	c.Create = false
	h, err = Open(t.Context(), c)
	if err != nil {
		t.Fatal("slot retained after failed startup", err)
	}
	if err = h.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
}
