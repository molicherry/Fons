//go:build fons_wasm

package sqlite_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/storage/sqlite"
)

func TestProcessorMigrationRequiresOptInAndPreservesBinding(t *testing.T) {
	db, old := controlDB(t)
	ctx := t.Context()
	check := func(version, tables int) {
		t.Helper()
		err := db.Read(ctx, func(ctx context.Context, tx storage.Tx) error {
			var v, n int
			if err := tx.QueryRow(ctx, `SELECT framework_schema,(SELECT count(*) FROM sqlite_schema WHERE type='table' AND (name LIKE 'plugin_%' OR name IN ('capability_grants','extension_binding_members'))) FROM fons_meta`).Scan(&v, &n); err != nil {
				return err
			}
			if v != version || n != tables {
				t.Errorf("version=%d tables=%d", v, n)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	check(1, 0)
	bad := controlSeed()
	bad.Modules[0].Release = "different"
	_, err := sqlite.OpenProcessors(ctx, db, sqlite.ControlMigrations(), bad, false)
	wantControlCode(t, err, "UNSUPPORTED_VERSION")
	check(1, 0)
	_, err = sqlite.OpenProcessors(ctx, db, sqlite.ControlMigrations(), controlSeed(), true)
	wantControlCode(t, err, "UNSUPPORTED_VERSION")
	check(1, 0)
	for _, recovery := range []bool{false, true, false} {
		repo, err := sqlite.OpenProcessors(ctx, db, sqlite.ControlMigrations(), controlSeed(), recovery)
		if err != nil {
			t.Fatal(err)
		}
		check(2, 6)
		state, err := repo.Registry(ctx, nil)
		if err != nil || state.Binding.Mode != "single" || state.Binding.Revision != 1 ||
			!slices.Equal(state.Binding.Providers, []string{"builtin.ascii"}) || len(state.Plugins) != 0 {
			t.Fatalf("%+v %v", state, err)
		}
	}
	_, err = sqlite.OpenProcessors(ctx, db, sqlite.ControlMigrations(), bad, true)
	wantControlCode(t, err, "UNSUPPORTED_VERSION")
	wantControlCode(t, old.Seed(ctx, controlSeed()), "UNSUPPORTED_VERSION")
	wantControlCode(t, sqlite.ControlCompatible(ctx, db), "UNSUPPORTED_VERSION")
	if err = db.Migrate(ctx, db.Ownership().HostEpoch, sqlite.ControlMigrations()); !errors.Is(err, storage.ErrMigration) {
		t.Fatal(err)
	}
	err = db.Write(ctx, db.Ownership().HostEpoch, func(ctx context.Context, tx storage.Tx) error {
		_, e := tx.Exec(ctx, `INSERT INTO schema_migrations
			SELECT app_id,source_id,owner,'0002',checksum,state,host_epoch,started_at,finished_at,error_code
			FROM schema_migrations WHERE owner='fons.processors'`)
		return e
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = sqlite.OpenProcessors(ctx, db, sqlite.ControlMigrations(), controlSeed(), true)
	wantControlCode(t, err, "UNSUPPORTED_VERSION")
}

func TestProcessorMigrationCanRetryAfterTransactionalFailure(t *testing.T) {
	db, old := controlDB(t)
	ctx := t.Context()
	exec := func(sql string) {
		t.Helper()
		if err := db.Write(ctx, db.Ownership().HostEpoch, func(ctx context.Context, tx storage.Tx) error {
			_, err := tx.Exec(ctx, sql)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	// Force a failure after the F1 provider column has been migrated. The
	// whole schema change rolls back, leaving a failed ledger entry.
	exec("CREATE TABLE plugin_observations (fixture INTEGER)")
	_, err := sqlite.OpenProcessors(ctx, db, sqlite.ControlMigrations(), controlSeed(), false)
	if err == nil {
		t.Fatal("expected a schema collision")
	}
	if v, e := old.View(ctx, nil, controlModule, controlBinding); e != nil || v.ProviderID != "builtin.ascii" {
		t.Fatalf("v1 binding did not roll back: %+v %v", v, e)
	}
	var state string
	if e := db.Read(ctx, func(ctx context.Context, tx storage.Tx) error {
		return tx.QueryRow(ctx, "SELECT state FROM schema_migrations WHERE owner='fons.processors'").Scan(&state)
	}); e != nil || state != "failed" {
		t.Fatalf("missing diagnostic: %q %v", state, e)
	}
	exec("DROP TABLE plugin_observations")
	if _, err = sqlite.OpenProcessors(ctx, db, sqlite.ControlMigrations(), controlSeed(), false); err != nil {
		t.Fatalf("cannot retry same migration after repair: %v", err)
	}
}
