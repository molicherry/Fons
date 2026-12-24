//go:build fons_recovery && fons_data && fons_web && (linux || windows)

package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"fons.dev/fons/examples/headless"
	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/testdb"
)

func TestOwnerPurge(t *testing.T) {
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			ctx := t.Context()
			freshDB := func() string {
				if driver == "postgres" {
					dsn := testdb.Postgres(t)
					t.Setenv("FONS_PRIMARY", dsn)
					return dsn
				}
				return ""
			}
			base := freshDB()
			root := t.TempDir()
			cfg, err := Init(ctx, root, Config{App: "disposable", Driver: driver, Tasks: true})
			if err != nil {
				t.Fatal(err)
			}
			o, stop := start(t, root, cfg)
			o.call("task.grant", args{"expected_revision": "1", "expires_at_ms": decimal(time.Now().Add(time.Hour).UnixMilli())})
			task := o.call("task.submit", args{"idempotency_key": "unrelated"})
			o.wait("task.get", task, "state", "succeeded")
			stale := o.save("first", "0", "initial")
			o.save("first", "1", "changed")
			o.save("second", "0", "value")
			stop()
			cut := backupRequest(t, root)
			scope := func(pin string) RecoveryRequest {
				req := newBranch(t, verifyRequest(cut, pin))
				req.PurgeOwner, req.PurgeStorage, req.PurgeCount = headless.ModuleID, cfg.StorageID, "2"
				return req
			}
			early := mustRecovery(t, "backup", cut)
			r := scope(early.Pin)
			if reason := refuse(t, "purge-copy", r); reason != "recovery.purge-retention" {
				t.Fatal(reason)
			}
			missing(t, r.Root)
			o, stop = start(t, root, cfg)
			cutoff := time.Now().UnixMilli() + 2
			clock := func() time.Time { return time.UnixMilli(cutoff + headless.RetryWindowMS) }
			n, err := o.h.cleanupRecords(ctx, cfg.StorageID, clock)
			if err != nil || n != 3 {
				t.Fatal(n, err)
			}
			stop()
			for time.Now().UnixMilli() <= cutoff {
				time.Sleep(time.Millisecond)
			}
			cut.Bundle = filepath.Join(t.TempDir(), "expired")
			b := mustRecovery(t, "backup", cut)
			if b.Databases[0].Records != 2 || b.Databases[0].Receipts != 0 || b.TaskEffects != 1 {
				t.Fatal("source totals")
			}
			r = scope(b.Pin)
			for _, bad := range []string{"owner", "storage", "rows", "stopped", "host", "evidence", "ordinary", "occupied"} {
				t.Run(bad, func(t *testing.T) {
					dst := r
					dst.Root = filepath.Join(t.TempDir(), "copy")
					action := "purge-copy"
					switch bad {
					case "owner":
						dst.PurgeOwner = counterOwner
					case "storage":
						dst.PurgeStorage = core.Identity()
					case "rows":
						dst.PurgeCount = "1"
					case "stopped":
						dst.Stopped = false
					case "host":
						dst.Host = ""
					case "evidence":
						dst.Evidence = dst.Host
					case "ordinary":
						action = "restore"
					case "occupied":
						dst.Root = root
					}
					refuse(t, action, dst)
					if bad != "occupied" {
						missing(t, dst.Root)
					}
				})
			}
			if driver == "postgres" {
				occupied := scope(b.Pin)
				refuse(t, "purge-copy", occupied)
				missing(t, filepath.Join(occupied.Root, "workspace.json"))
			}
			freshDB()
			interrupted := scope(b.Pin)
			cutErr := errors.New("unpublished")
			job := recoveryJob{RecoveryRequest: interrupted, checkpoint: func(step string) error {
				if step == "before-bootstrap" {
					return cutErr
				}
				return nil
			}}
			if _, e := job.run(ctx, "purge-copy"); !errors.Is(e, cutErr) {
				t.Fatal(e)
			}
			missing(t, filepath.Join(interrupted.Root, "workspace.json"))
			freshDB()
			var result RecoveryReport
			if tool := os.Getenv("FONS_F3_TOOL"); tool != "" {
				cmd := exec.CommandContext(ctx, tool, "purge-copy", "-owner", r.PurgeOwner, "-storage", r.PurgeStorage, "-expect-rows", r.PurgeCount,
					"-root", r.Root, "-host", r.Host, "-bundle", r.Bundle, "-pin", r.Pin, "-key-id", r.KeyID, "-operation", r.Operation, "-writers-stopped")
				out, e := cmd.Output()
				if e != nil || json.Unmarshal(out, &result) != nil {
					t.Fatal("purge-copy CLI", e)
				}
			} else {
				result = mustRecovery(t, "purge-copy", r)
			}
			checkPublished(t, r, result)
			omitted := r
			omitted.PurgeOwner, omitted.PurgeStorage, omitted.PurgeCount = "", "", ""
			refuse(t, "check-restore", omitted)
			if result.Action != "purge-copy" || result.Purged == nil || *result.Purged != (purgeResult{headless.ModuleID, cfg.StorageID, 2, 3}) || result.TaskEffects != 1 || result.Pin != b.Pin || result.Restored == nil || result.Restored.Lineage == b.Original.Lineage {
				t.Fatal("purge receipt")
			}
			verify := func(dir string, want string) operator {
				h, _ := start(t, dir, readConfig(t, dir))
				if h.call("record.get", args{"record_id": "first"})["revision"] != want || h.call("task.get", task)["state"] != "succeeded" || h.call("execution.status", args{})["task_effects"] != "1" {
					t.Fatal("unrelated data lost or wrong record")
				}
				testdb.Count(t, h.h.primary, "SELECT count(*) FROM schema_migrations WHERE owner='example.transform'", 1)
				return h
			}
			purged := verify(r.Root, "0")
			testdb.Count(t, purged.h.primary, "SELECT count(*) FROM example_transform_records", 0)
			purged.reject("record.put", stale, "CONFLICT")
			purged.save("first", "0", "fresh")
			if driver == "postgres" {
				t.Setenv("FONS_PRIMARY", base)
			}
			source := verify(root, "2")
			testdb.Count(t, source.h.primary, "SELECT count(*) FROM example_transform_records", 2)
			freshDB()
			normal := newBranch(t, verifyRequest(cut, b.Pin))
			if restored := mustRecovery(t, "restore", normal); restored.Purged != nil {
				t.Fatal("ordinary restore purged")
			}
			restored := verify(normal.Root, "2")
			testdb.Count(t, restored.h.primary, "SELECT count(*) FROM example_transform_records", 2)
			t.Logf("A11-02 %s removed=%d revisions=%d remaining=0 source=2 normal=2 counter=1", driver, result.Purged.Removed, result.Purged.Revisions)
		})
	}
}

func TestPurgeDependencies(t *testing.T) {
	for _, driver := range []string{"sqlite", "postgres"} {
		for _, tc := range []string{"control", "reference", "configuration", "selection", "task", "schedule"} {
			t.Run(driver+"/"+tc, func(t *testing.T) {
				if driver == "postgres" {
					t.Setenv("FONS_PRIMARY", testdb.Postgres(t))
				}
				ctx := t.Context()
				root := t.TempDir()
				cfg, e := Init(ctx, root, Config{App: "isolated", Driver: driver, Tasks: true})
				if e != nil {
					t.Fatal(e)
				}
				h, e := open(ctx, root, cfg, false, "")
				if e != nil {
					t.Fatal(e)
				}
				// Deliberately don't launch workers in this fixture.
				o := operator{t, h}
				o.save("one", "0", "test")
				cutoff := time.Now().UnixMilli() + 1
				n, e := h.cleanupRecords(ctx, cfg.StorageID, func() time.Time { return time.UnixMilli(cutoff + headless.RetryWindowMS) })
				if e != nil || n != 1 {
					t.Fatal(n, e)
				}
				for time.Now().UnixMilli() <= cutoff {
					time.Sleep(time.Millisecond)
				}
				exec := func(stmt string, vals ...any) {
					t.Helper()
					if e := h.primary.Update(ctx, func(c context.Context, tx storage.Tx) error {
						_, err := tx.Exec(c, stmt, vals...)
						return err
					}); e != nil {
						t.Fatal(e)
					}
				}
				reason := "recovery.control"
				switch tc {
				case "configuration":
					exec("DELETE FROM module_configs WHERE app_id=?", cfg.App)
				case "selection":
					exec(`INSERT INTO module_selections VALUES(?,'foreign','disabled','v1',1,0)`, cfg.App)
				case "control", "reference":
					state := "pending-reconcile"
					if tc == "reference" {
						state = "succeeded"
						reason = "recovery.purge-dependency"
					}
					exec(`INSERT INTO runtime_operations VALUES(?,'preserved','other','example.transform',?,1,?,'test','{"owner_id":"example.transform"}',NULL,1,1)`, cfg.App, core.Identity()+core.Identity(), state)
				case "task":
					o.call("task.grant", args{"expected_revision": "1", "expires_at_ms": decimal(time.Now().Add(time.Hour).UnixMilli())})
					o.call("task.submit", args{"idempotency_key": "pending"})
					reason = "recovery.purge-scope"
				case "schedule":
					o.call("task.schedule", args{"schedule_id": "once", "expression": "0 0 * * *", "timezone": "UTC", "misfire_policy": "skip", "catch_up_limit": 1, "enabled": true, "expected_revision": "0"})
					reason = "recovery.purge-task"
				}
				h.close()
				req := backupRequest(t, root)
				if reason == "recovery.control" {
					if got := refuse(t, "backup", req); got != reason {
						t.Fatal(got)
					}
					missing(t, filepath.Join(req.Bundle, "manifest.json"))
					return
				}
				b := mustRecovery(t, "backup", req)
				dst := newBranch(t, verifyRequest(req, b.Pin))
				dst.PurgeOwner, dst.PurgeCount, dst.PurgeStorage = headless.ModuleID, "1", cfg.StorageID
				if driver == "postgres" {
					t.Setenv("FONS_PRIMARY", testdb.Postgres(t))
				}
				if got := refuse(t, "purge-copy", dst); got != reason {
					t.Fatal(got, reason)
				}
				missing(t, filepath.Join(dst.Root, "workspace.json"))
			})
		}
	}
}
