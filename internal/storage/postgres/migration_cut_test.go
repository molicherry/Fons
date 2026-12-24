//go:build fons_recovery && fons_data && fons_web && (linux || windows)

package postgres

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/testdb/pgtest"
)

func TestPostgresMigrationCut(t *testing.T) {
	ctx := t.Context()
	dsn := pgtest.Postgres(t)
	s := primary(t, dsn, true)
	epoch := s.own.HostEpoch
	plan := []storage.Migration{
		{Owner: app, ID: "1", SQL: "CREATE TABLE before_cut(v INTEGER); INSERT INTO before_cut VALUES(1)"},
		{Owner: app, ID: "2", SQL: "CREATE TABLE after_cut(v INTEGER); INSERT INTO before_cut VALUES(2); INSERT INTO after_cut VALUES(7)"},
	}
	if e := s.Migrate(ctx, epoch, plan[:1]); e != nil {
		t.Fatal(e)
	}
	if !errors.Is(s.Migrate(ctx, "stale", plan), storage.ErrOwnershipLost) {
		t.Fatal("stale epoch accepted")
	}
	for _, bad := range []storage.Migration{
		{Owner: "other", ID: "1", SQL: plan[0].SQL},
		{Owner: app, ID: "1", SQL: plan[0].SQL + " "},
	} {
		if !errors.Is(s.Migrate(ctx, epoch, []storage.Migration{bad}), storage.ErrMigration) {
			t.Fatal("owner or checksum mismatch")
		}
	}
	// Block the second statement after CREATE TABLE, while the first
	// migrator still holds its independent advisory transaction lock.
	probe := observer(t, dsn)
	gate, e := probe.Begin(ctx)
	if e != nil {
		t.Fatal(e)
	}
	defer gate.Rollback(context.Background())
	if _, e = gate.Exec(ctx, "LOCK TABLE before_cut IN ACCESS EXCLUSIVE MODE"); e != nil {
		t.Fatal(e)
	}
	child, cancel := context.WithCancel(ctx)
	defer cancel()
	finished := make(chan error, 1)
	go func() { finished <- s.Migrate(child, epoch, plan) }()
	timeout := time.Now().Add(2 * time.Second)
	for {
		var blocked bool
		e = gate.QueryRow(ctx, `SELECT EXISTS (
           SELECT 1 FROM pg_locks r JOIN pg_locks a USING(pid)
           WHERE r.locktype='relation' AND r.relation='before_cut'::regclass AND NOT r.granted
             AND a.locktype='advisory' AND a.classid=$1 AND a.objid=2 AND a.objsubid=2 AND a.granted
             AND pg_backend_pid()=ANY(pg_blocking_pids(r.pid)))`, uint32(lockClass)).Scan(&blocked)
		if e != nil {
			t.Fatal(e)
		}
		if blocked {
			break
		}
		if time.Now().After(timeout) {
			t.Fatal("migration did not reach the second statement")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if e = s.Migrate(ctx, epoch, plan); !errors.Is(e, ErrOccupied) || !errors.Is(e, storage.ErrMigration) {
		t.Fatal("missing migration exclusion", e)
	}
	cancel()
	select {
	case e = <-finished:
		if !errors.Is(e, context.Canceled) || errors.Is(e, storage.ErrCommitUnknown) {
			t.Fatal("unexpected DDL cancellation", e)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("canceled migration did not exit")
	}
	if e = gate.Rollback(ctx); e != nil {
		t.Fatal(e)
	}
	fresh := observer(t, dsn)
	verify := func(sql string) {
		t.Helper()
		var ok bool
		if e := fresh.QueryRow(ctx, sql).Scan(&ok); e != nil || !ok {
			t.Fatal("postcondition", e, sql)
		}
	}
	// With the driver connection gone the server may still be rolling
	// back. Wait for release of exactly this database's migration slot.
	deadline := time.Now().Add(3 * time.Second)
	for {
		var held bool
		e = fresh.QueryRow(ctx, `SELECT EXISTS(SELECT FROM pg_locks WHERE locktype='advisory' AND granted
          AND database=(SELECT oid FROM pg_database WHERE datname=current_database())
          AND classid=$1 AND objid=2 AND objsubid=2)`, uint32(lockClass)).Scan(&held)
		if e != nil {
			t.Fatal(e)
		}
		if !held {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("migration lock leak")
		}
		time.Sleep(5 * time.Millisecond)
	}
	verify(`SELECT to_regclass('public.after_cut') IS NULL AND
        (SELECT COUNT(*) FROM before_cut)=1 AND (SELECT SUM(v) FROM before_cut)=1 AND
        (SELECT COUNT(*) FROM schema_migrations)=1 AND
        (SELECT COUNT(*) FROM schema_migrations WHERE migration_id='1' AND state='applied')=1`)
	for range 2 {
		if e = s.Migrate(ctx, epoch, plan); e != nil {
			t.Fatal(e)
		}
	}
	for _, bad := range []struct{ sql, code string }{
		{"CREATE TABLE foreign_table(v INTEGER PRIMARY KEY AUTOINCREMENT)", "42601"},
		{"CREATE INDEX CONCURRENTLY foreign_index ON after_cut(v)", "25001"},
	} {
		test := append(plan, storage.Migration{Owner: app, ID: "3", SQL: bad.sql})
		var pg *pgconn.PgError
		if e = s.Migrate(ctx, epoch, test); !errors.Is(e, storage.ErrMigration) || !errors.As(e, &pg) || pg.Code != bad.code {
			t.Fatal("unverified dialect or transaction-mode failure", e)
		}
	}
	verify(`SELECT to_regclass('public.foreign_table') IS NULL AND to_regclass('public.foreign_index') IS NULL AND
        (SELECT COUNT(*) FROM schema_migrations WHERE state='applied')=2 AND
        (SELECT COUNT(*) FROM before_cut)=2 AND (SELECT SUM(v) FROM before_cut)=3 AND
        (SELECT COUNT(*) FROM after_cut)=1 AND (SELECT SUM(v) FROM after_cut)=7`)
	t.Log("A11-01 postgres: blocked mid-batch, second migrator refused, cancellation rolled back, one retry effect, rejected dialect and transaction-mode errors")
}
