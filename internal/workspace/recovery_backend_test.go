//go:build fons_recovery && fons_data && fons_web && (linux || windows)

package workspace

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"fons.dev/fons/internal/storage/postgres"
	"fons.dev/fons/internal/testdb"
)

// Observe from another database. The old client stays connected until a new
// backend holds both advisory locks and checks isolation a second time.
// Releasing it on the first query can let an immediate rejection race
// with its departure and make the uncorrected implementation pass.
func observeReadback(ctx context.Context, db string, pid int32) error {
	c, err := pgx.Connect(ctx, os.Getenv("FONS_TEST_PG"))
	if err != nil {
		return err
	}
	defer c.Close(context.Background())
	var first time.Time
	for {
		var started time.Time
		err := c.QueryRow(ctx, `SELECT a.query_start FROM pg_stat_activity a
 WHERE a.datname=$1 AND a.pid<>$2
 AND a.application_name='fons-recovery' AND a.query LIKE '%pg_stat_activity%'
 AND (SELECT count(*) FROM pg_locks l WHERE l.pid=a.pid
      AND l.locktype='advisory' AND l.granted)=2`, db, pid).Scan(&started)
		if err == nil {
			if !first.IsZero() && !started.Equal(first) {
				return nil
			}
			first = started
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func TestRecoveryBackendExit(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	t.Setenv("FONS_PRIMARY", testdb.Postgres(t))
	t.Setenv("FONS_SOURCE_EXTRA", testdb.Postgres(t))
	cfg, err := Init(ctx, root, Config{App: "departure", Driver: "postgres", Sources: true})
	if err != nil {
		t.Fatal(err)
	}
	op, stop := start(t, root, cfg)
	op.call("source.register", args{"source_id": "extra", "connection_ref": "FONS_SOURCE_EXTRA", "operation_id": "register"})
	op.bind(records.Owner, records.ID, "extra", "1")
	op.save("one", "0", "durable")
	stop()
	source := backupRequest(t, root)
	verify := verifyRequest(source, mustRecovery(t, "backup", source).Pin)

	for _, name := range []string{"primary", "extra", "persistent", "other", "arrival", "cancel"} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("FONS_PRIMARY", testdb.Postgres(t))
			t.Setenv("FONS_SOURCE_EXTRA", testdb.Postgres(t))
			req := newBranch(t, verify)
			j := recoveryJob{RecoveryRequest: req}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			hit := false
			var observed chan error
			occupy := func() error {
				c, err := pgx.Connect(ctx, os.Getenv("FONS_PRIMARY"))
				if err != nil {
					return err
				}
				t.Cleanup(func() { c.Close(context.Background()) })
				_, err = c.Exec(ctx, "SET application_name='fons-recovery'")
				return err
			}
			j.checkpoint = func(point string) error {
				if point != "commit/primary" {
					return nil
				}
				hit = true
				if name == "other" {
					return occupy()
				}
				slot := j.slots[0]
				if name == "extra" {
					slot = j.slots[1]
				}
				var pid int32
				var db string
				if err := slot.Conn.QueryRowContext(ctx, "SELECT pg_backend_pid(),current_database()").Scan(&pid, &db); err != nil {
					return err
				}
				// Return the committed connection to its pool but defer the
				// pool close to model a server still processing Terminate.
				pool := slot.DB
				slot.DB = nil
				t.Cleanup(func() { pool.Close() })
				if name == "persistent" {
					return nil
				}
				observed = make(chan error, 1)
				go func() {
					if err := observeReadback(ctx, db, pid); err != nil {
						observed <- err
						return
					}
					switch name {
					case "cancel":
						cancel()
					case "arrival":
						if err := occupy(); err != nil {
							observed <- err
							return
						}
					}
					observed <- pool.Close()
				}()
				return nil
			}
			report, err := j.run(ctx, "restore")
			cancel()
			if !hit {
				t.Fatal("did not commit", err)
			}
			if observed != nil {
				if e := <-observed; e != nil {
					t.Fatal("did not observe readback", e, err)
				}
			}
			switch name {
			case "primary", "extra":
				if err != nil {
					t.Fatal(err)
				}
				checkPublished(t, req, report)
				host, done := start(t, req.Root, readConfig(t, req.Root))
				defer done()
				if got := host.call("record.get", args{"record_id": "one"}); got["revision"] != "1" || got["text"] != "DURABLE" {
					t.Fatal("lost effect", got)
				}
				return
			case "cancel":
				if !errors.Is(err, context.Canceled) {
					t.Fatal("did not honor cancellation", err)
				}
			default:
				if !errors.Is(err, postgres.ErrOccupied) {
					t.Fatal("expected occupied target", err)
				}
			}
			missing(t, filepath.Join(req.Root, "workspace.json"))
			mustRecovery(t, "verify", verify)
		})
	}
}
