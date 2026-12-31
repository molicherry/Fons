//go:build fons_recovery && fons_data && fons_web && (linux || windows)

package workspace

import (
	"context"
	"database/sql"
	"errors"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/storage/postgres"
	"fons.dev/fons/internal/storage/sqlite"
	"fons.dev/fons/internal/testdb/pgtest"
	"github.com/jackc/pgx/v5"
	"path/filepath"
	"testing"
)

func TestMaintenanceSQLite(t *testing.T) {
	ctx := t.Context()
	cfg := Config{App: "cut", Driver: "sqlite", Sources: true, Events: true, Tasks: true}
	root := t.TempDir()
	v, e := Init(ctx, root, cfg)
	if e != nil {
		t.Fatal(e)
	}
	ms := (&Host{config: v}).primaryMigrations()
	path := Location(root)
	u := sqlite.FileURL(path)
	db, e := sql.Open("sqlite", u.String())
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	if _, e = db.Exec("PRAGMA wal_autocheckpoint=0;BEGIN IMMEDIATE;UPDATE example_counter SET increments=42"); e != nil {
		t.Fatal(e)
	}
	if guard, err := sqlite.Offline(ctx, path, ms, false); err == nil {
		guard.Close()
		t.Fatal("writer not fenced")
	}
	if _, e = db.Exec("COMMIT"); e != nil {
		t.Fatal(e)
	}
	guard, e := sqlite.Offline(ctx, path, ms, false)
	if e != nil {
		t.Fatal(e)
	}
	defer guard.Close()
	if _, e = db.Exec("BEGIN IMMEDIATE"); e == nil {
		t.Fatal("reservation lost")
	}
	data, e := guard.Snapshot(ctx)
	if e != nil {
		t.Fatal(e)
	}
	e = sqlite.InspectSnapshot(ctx, data, ms, func(c *sql.Conn) error {
		var count int
		if err := c.QueryRowContext(ctx, "SELECT increments FROM example_counter").Scan(&count); err != nil {
			return err
		}
		if count != 42 {
			t.Fatal("missing WAL commit", count)
		}
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
	t.Logf("WAL snapshot %d bytes, reservation held", len(data))
	wrong := v
	wrong.RecoveryLineage = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	if !errors.Is(checkLocalOwner(ctx, filepath.Join(root, "workspace.db"), wrong), storage.ErrOwnershipLost) {
		t.Fatal("wrong lineage accepted")
	}
}

func TestMaintenancePostgres(t *testing.T) {
	ctx := t.Context()
	from, to := pgtest.Postgres(t), pgtest.Postgres(t)
	t.Setenv("FONS_PRIMARY", from)
	v, e := Init(ctx, t.TempDir(), Config{App: "cut", Driver: "postgres", Sources: true, Tasks: true, Events: true, Facts: true})
	if e != nil {
		t.Fatal(e)
	}
	ms := (&Host{config: v}).primaryMigrations()
	extra, e := pgx.Connect(ctx, from)
	if e != nil {
		t.Fatal(e)
	}
	if slot, err := postgres.Offline(ctx, from, true, ms, nil, 0); !errors.Is(err, postgres.ErrOccupied) {
		if slot != nil {
			slot.Close()
		}
		t.Fatal("other session not rejected", err)
	}
	extra.Close(ctx)
	s, e := postgres.Offline(ctx, from, true, ms, nil, 0)
	if e != nil {
		t.Fatal(e)
	}
	raw, e := s.Snapshot(ctx)
	if e != nil {
		s.Close()
		t.Fatal(e)
	}
	if e = s.Check(ctx); e != nil {
		t.Error(e)
	}
	s.Close()
	if e = postgres.InspectSnapshot(ctx, raw, true, ms); e != nil {
		t.Fatal(e)
	}
	if _, err := postgres.Offline(ctx, from, true, ms, raw, 0); !errors.Is(err, postgres.ErrOccupied) {
		t.Fatal("occupied target", err)
	}
	target, e := postgres.Offline(ctx, to, true, ms, raw, 0)
	if e != nil {
		t.Fatal(e)
	}
	defer target.Close()
	var id string
	if e = target.Conn.QueryRowContext(ctx, "SELECT storage_identity FROM fons_ownership").Scan(&id); e != nil || id != v.StorageID {
		t.Fatal("identity", id, e)
	}
	if e = target.Commit(ctx); e != nil {
		t.Fatal(e)
	}
	broken := append([]byte(nil), raw...)
	broken[100] ^= 1
	if postgres.InspectSnapshot(ctx, broken, true, ms) == nil {
		t.Fatal("corrupt copy")
	}
	t.Logf("PostgreSQL snapshot %d bytes, verified occupied-target rejection", len(raw))
	dropIndex(t, from)
	if slot, err := postgres.Offline(ctx, from, true, ms, nil, 0); !errors.Is(err, storage.ErrMigration) {
		if slot != nil {
			slot.Close()
		}
		t.Fatal("schema drift undetected", err)
	}
}
func dropIndex(t *testing.T, dsn string) {
	ctx := t.Context()
	extra, e := pgx.Connect(ctx, dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer extra.Close(context.Background())
	if _, e = extra.Exec(ctx, "DROP INDEX tasks_due"); e != nil {
		t.Fatal(e)
	}
}
