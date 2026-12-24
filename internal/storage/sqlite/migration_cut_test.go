//go:build fons_recovery && fons_data && fons_web && (linux || windows)

package sqlite

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	driverSQL "modernc.org/sqlite"

	"fons.dev/fons/internal/storage"
)

// Only a child pauses in the second statement of owner revision 2. The parent
// can retry the identical migration bytes without installing a driver hook
// in any shipped binary.
var registerMigrationCut = sync.OnceValue(func() error {
	child := os.Getenv("FONS_F3_SQLITE_CUT") != ""
	return driverSQL.RegisterScalarFunction("fons_migration_cut", 0, func(*driverSQL.FunctionContext, []driver.Value) (driver.Value, error) {
		if child {
			if _, e := os.Stdout.Write([]byte{1}); e != nil {
				return nil, e
			}
			var release [1]byte
			if _, e := io.ReadFull(os.Stdin, release[:]); e == nil && release[0] == 2 {
				os.Exit(86)
			}
			return nil, errors.New("no cut signal")
		}
		return int64(7), nil
	})
})

func TestSQLiteMigrationCut(t *testing.T) {
	if e := registerMigrationCut(); e != nil {
		t.Fatal(e)
	}
	const application = "f3.owner"
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	plan := []storage.Migration{
		{Owner: application, ID: "1", SQL: "CREATE TABLE before_cut(v INTEGER); INSERT INTO before_cut VALUES(1)"},
		{Owner: application, ID: "2", SQL: "CREATE TABLE after_cut(v INTEGER); INSERT INTO after_cut VALUES(fons_migration_cut())"},
	}
	if path := os.Getenv("FONS_F3_SQLITE_CUT"); path != "" {
		s, e := Open(ctx, path, application, true)
		if e != nil {
			t.Fatal(e)
		}
		if e = s.Migrate(ctx, s.own.HostEpoch, plan[:1]); e != nil {
			t.Fatal(e)
		}
		t.Fatal("unreached cut", s.Migrate(ctx, s.own.HostEpoch, plan))
	}
	path := filepath.Join(t.TempDir(), "owner.db")
	child := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestSQLiteMigrationCut$")
	child.Env = append(os.Environ(), "FONS_F3_SQLITE_CUT="+path)
	reply, e := child.StdinPipe()
	if e != nil {
		t.Fatal(e)
	}
	signal, e := child.StdoutPipe()
	if e != nil {
		t.Fatal(e)
	}
	if e = child.Start(); e != nil {
		t.Fatal(e)
	}
	defer func() {
		if child.ProcessState == nil {
			cancel()
			_ = child.Wait()
		}
	}()
	var entered [1]byte
	if _, e = io.ReadFull(signal, entered[:]); e != nil || entered[0] != 1 {
		t.Fatal("DDL checkpoint", e)
	}
	connect := func() *sql.DB {
		t.Helper()
		url := FileURL(path)
		db, e := sql.Open("sqlite", url.String())
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { db.Close() })
		return db
	}
	// A second database handle bypasses the Go writer semaphore to
	// exercise actual cross-process exclusion, using the very same epoch.
	db := connect()
	own, e := readOwnership(ctx, db, application)
	if e != nil {
		t.Fatal(e)
	}
	contender := &Store{db: db, own: own, writer: make(chan struct{}, 1)}
	e = contender.Migrate(ctx, own.HostEpoch, plan)
	var busy *driverSQL.Error
	if !errors.As(e, &busy) || busy.Code()&255 != 5 {
		t.Fatal("migration lock", e)
	}
	if e = db.Close(); e != nil {
		t.Fatal(e)
	}
	if _, e = reply.Write([]byte{2}); e != nil {
		t.Fatal(e)
	}
	var exit *exec.ExitError
	if !errors.As(child.Wait(), &exit) || exit.ExitCode() != 86 {
		t.Fatal("unexpected exit at DDL cut")
	}

	db = connect()
	var n int
	if e = db.QueryRowContext(ctx, `SELECT
    (SELECT COUNT(*) FROM schema_migrations WHERE state='applied' AND migration_id='1')=1 AND
    (SELECT COUNT(*) FROM schema_migrations)=1 AND
    (SELECT COUNT(*) FROM before_cut WHERE v=1)=1 AND
    NOT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='after_cut')`).Scan(&n); e != nil || n != 1 {
		t.Fatal("partial DDL or ledger persisted", e)
	}
	db.Close()
	s, e := Open(ctx, path, application, false)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	if !errors.Is(s.Migrate(ctx, own.HostEpoch, plan), storage.ErrOwnershipLost) {
		t.Fatal("stale epoch accepted")
	}
	epoch := s.own.HostEpoch
	for _, bad := range []storage.Migration{
		{Owner: "other", ID: "1", SQL: plan[0].SQL},
		{Owner: application, ID: "1", SQL: plan[0].SQL + " "},
	} {
		if !errors.Is(s.Migrate(ctx, epoch, []storage.Migration{bad}), storage.ErrMigration) {
			t.Fatal("owner or checksum mismatch")
		}
	}
	for range 2 {
		if e = s.Migrate(ctx, epoch, plan); e != nil {
			t.Fatal(e)
		}
	}
	foreign := append(plan, storage.Migration{Owner: application, ID: "3", SQL: "CREATE INDEX CONCURRENTLY foreign_index ON after_cut(v)"})
	if e = s.Migrate(ctx, epoch, foreign); e == nil {
		t.Fatal("foreign dialect accepted")
	}
	if count(t, s, "SELECT COUNT(*) FROM after_cut WHERE v=7") != 1 ||
		count(t, s, "SELECT COUNT(*) FROM schema_migrations WHERE state='applied'") != 2 ||
		count(t, s, "SELECT COUNT(*) FROM schema_migrations WHERE migration_id='3' AND state='failed'") != 1 ||
		count(t, s, "SELECT COUNT(*) FROM sqlite_schema WHERE name='foreign_index'") != 0 {
		t.Fatal("migration replay or diagnostic")
	}
	if !errors.Is(s.Migrate(ctx, epoch, plan), storage.ErrMigration) {
		t.Fatal("unrecognized failed migration hidden")
	}
	t.Log("A11-01 sqlite: writer busy, exit after DDL, no partial schema or ledger, verified one retry effect and failed-dialect diagnostic")
}
