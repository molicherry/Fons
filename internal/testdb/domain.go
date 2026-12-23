//go:build fons_data

package testdb

import (
	"context"
	"path/filepath"
	"testing"

	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/storage/postgres"
	"fons.dev/fons/internal/storage/sqlite"
	"fons.dev/fons/internal/testdb/pgtest"
)

func Location(t testing.TB, pg bool) string {
	if pg {
		return Postgres(t)
	}
	return filepath.Join(t.TempDir(), "app.db")
}
func Domain(t testing.TB, pg bool, location string, inventory ...storage.Migration) (*core.Domain, storage.Database) {
	t.Helper()
	ctx := t.Context()
	var db storage.Database
	var err error
	if pg {
		db, err = postgres.OpenPrimary(ctx, location, "test.app", "", true)
	} else {
		db, err = sqlite.Open(ctx, location, "test.app", true)
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err = db.Migrate(ctx, db.Ownership().HostEpoch, inventory); err != nil {
		t.Fatal(err)
	}
	d, err := core.NewAdmission(db).Attach("primary", db)
	if err != nil {
		t.Fatal(err)
	}
	return d, db
}
func Count(t testing.TB, d *core.Domain, query string, want int, args ...any) {
	t.Helper()
	var n int
	if err := d.Read(t.Context(), func(c context.Context, tx storage.Tx) error { return tx.QueryRow(c, query, args...).Scan(&n) }); err != nil || n != want {
		t.Fatalf("%s got %d, want %d, err %v", query, n, want, err)
	}
	// Keep the checked projection, never its parameter values or database URL.
	t.Logf("SQL %s | observed=%d expected=%d", query, n, want)
}

func Postgres(t testing.TB) string { t.Helper(); return pgtest.Postgres(t) }
