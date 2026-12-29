//go:build fons_recovery && fons_data && fons_web && (linux || windows)

package workspace

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jackc/pgx/v5"

	"fons.dev/fons/internal/fault"
	rec "fons.dev/fons/internal/recovery"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/testdb"
)

// The administrator stays in the fixture cluster's original database so
// the isolated target sees only its own connection until that session ends.
func disconnectRecovery(t *testing.T, slot *storage.OfflineSQL) {
	t.Helper()
	ctx := t.Context()
	var pid int32
	var db string
	if err := slot.Conn.QueryRowContext(ctx, "SELECT pg_backend_pid(),current_database()").Scan(&pid, &db); err != nil {
		t.Fatal(err)
	}
	admin, err := pgx.Connect(ctx, os.Getenv("FONS_TEST_PG"))
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)
	var stopped bool
	err = admin.QueryRow(ctx, `SELECT pg_terminate_backend(pid,1000) FROM pg_stat_activity
  WHERE pid=$1 AND datname=$2 AND application_name='fons-recovery' AND datname LIKE 'fons\_test\_%'`, pid, db).Scan(&stopped)
	if err != nil || !stopped {
		t.Fatal("did not disconnect owned session", err)
	}
}

func requireSessionLoss(t *testing.T, err error) {
	t.Helper()
	e := fault.Public(recoveryError(err))
	if e.Code != "NOT_READY" || e.Reason != "recovery.sql-session" || e.Retry != "after-change" {
		t.Fatalf("unexpected session error %T %s %s", err, e.Code, e.Reason)
	}
}

func TestRecoverySessionLoss(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	t.Setenv("FONS_PRIMARY", testdb.Postgres(t))
	t.Setenv("FONS_SOURCE_EXTRA", testdb.Postgres(t))
	cfg, err := Init(ctx, root, Config{App: "sessions", Driver: "postgres", Sources: true})
	if err != nil {
		t.Fatal(err)
	}
	op, stop := start(t, root, cfg)
	op.call("source.register", args{"source_id": "extra", "connection_ref": "FONS_SOURCE_EXTRA", "operation_id": "register"})
	op.bind(records.Owner, records.ID, "extra", "1")
	op.save("one", "0", "session")
	stop()
	source := backupRequest(t, root)
	base := mustRecovery(t, "backup", source)
	verify := verifyRequest(source, base.Pin)
	fresh := func(t *testing.T) RecoveryRequest {
		t.Setenv("FONS_PRIMARY", testdb.Postgres(t))
		t.Setenv("FONS_SOURCE_EXTRA", testdb.Postgres(t))
		return newBranch(t, verify)
	}
	check := func(t *testing.T, dir string) {
		h, stop := start(t, dir, readConfig(t, dir))
		defer stop()
		if got := h.call("record.get", args{"record_id": "one"}); got["revision"] != "1" || got["text"] != "SESSION" {
			t.Fatal("lost effect", got)
		}
	}
	for _, tc := range []struct {
		name, at  string
		slot      int
		confirmed bool
	}{
		{"snapshot", "before-manifest", 1, false},
		{"staged", "stage/extra", 1, false},
		{"partial", "commit/extra", 0, false},
		{"committed", "commit/primary", 0, true},
		{"readback", "before-bootstrap", 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req, action := source, "backup"
			if tc.name == "snapshot" {
				req.Bundle = filepath.Join(t.TempDir(), "second")
			} else {
				req, action = fresh(t), "restore"
			}
			j := recoveryJob{RecoveryRequest: req}
			hit := false
			j.checkpoint = func(point string) error {
				if point == tc.at {
					disconnectRecovery(t, j.slots[tc.slot])
					hit = true
				}
				return nil
			}
			r, e := j.run(t.Context(), action)
			if e != nil {
				requireSessionLoss(t, e)
			}
			if !hit || (e == nil) != tc.confirmed {
				t.Fatal("unexpected outcome", hit, e)
			}
			if tc.confirmed {
				checkPublished(t, req, r)
				check(t, req.Root)
			} else if action == "backup" {
				missing(t, filepath.Join(req.Bundle, rec.ManifestName))
			} else {
				missing(t, filepath.Join(req.Root, "workspace.json"))
				refuse(t, "check-restore", req)
				if _, e := Init(t.Context(), req.Root, Config{App: "sessions", Driver: "postgres"}); e == nil {
					t.Fatal("adopted partial copy")
				}
			}
			refuse(t, action, req)
			mustRecovery(t, "verify", verify)
			t.Logf("A11 session point=%s slot=%d published=%t reuse=false", tc.at, tc.slot, tc.confirmed)
		})
	}
	check(t, root)
	retry := fresh(t)
	r := mustRecovery(t, "restore", retry)
	checkPublished(t, retry, r)
	check(t, retry.Root)
}

func TestPublicationReadback(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	cfg, err := Init(ctx, root, Config{App: "metadata", Driver: "sqlite"})
	if err != nil {
		t.Fatal(err)
	}
	h, stop := start(t, root, cfg)
	h.save("one", "0", "check")
	stop()
	req := backupRequest(t, root)
	base := mustRecovery(t, "backup", req)
	verify := verifyRequest(req, base.Pin)
	for _, name := range []string{rec.InventoryName, "recovery.intent", "recovery.json", rec.PublicationName, "unexpected"} {
		t.Run(name, func(t *testing.T) {
			dst := newBranch(t, verify)
			target, action, at, marker := dst.Root, "restore", "before-bootstrap", "workspace.json"
			if name == rec.InventoryName {
				dst = req
				dst.Bundle = filepath.Join(t.TempDir(), "second")
				target, action, at, marker = dst.Bundle, "backup", "before-manifest", rec.ManifestName
			}
			reached := false
			j := recoveryJob{RecoveryRequest: dst, checkpoint: func(p string) error {
				if p == at {
					overwrite(t, filepath.Join(target, name), []byte("damaged"))
					reached = true
				}
				return nil
			}}
			if _, err := j.run(t.Context(), action); !reached || err == nil {
				t.Fatal("corrupt publication", reached, err)
			}
			missing(t, filepath.Join(target, marker))
			refuse(t, action, dst)
			mustRecovery(t, "verify", verify)
		})
	}
}
