package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"fons.dev/fons/examples/headless"
	"fons.dev/fons/internal/control"
	"fons.dev/fons/internal/jsonwire"
	"fons.dev/fons/internal/local"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/storage/sqlite"
)

// These tests replay actual persisted operations through the CLI and offline
// maintenance path. A parser/backend mock cannot detect lost durable states.
func TestOfflineMigrationReplaysActualDurableState(t *testing.T) {
	for _, state := range []string{"succeeded", "failed", "pending-reconcile", "staged"} {
		t.Run(state, func(t *testing.T) {
			ctx := context.Background()
			dir := t.TempDir()
			config := filepath.Join(dir, "fons.json")
			database := filepath.Join(dir, "app.db")
			call := func(args ...string) (int, controlwireResult) {
				t.Helper()
				var out, diag bytes.Buffer
				args = append(args, "--config", config, "--json")
				code := Run(ctx, args, nil, &out, &diag)
				r := response(t, &out)
				var op control.Operation
				if r.OK {
					if err := json.Unmarshal(r.Result, &op); err != nil {
						t.Fatal(err)
					}
				}
				return code, controlwireResult{ok: r.OK, operation: op}
			}
			if code, _ := call("init", "--app-id", "offline-replay", "--database", "sqlite", "--location", database); code != 0 {
				t.Fatalf("init exit=%d", code)
			}
			prepare := func(fn func(*sqlite.Store, *sqlite.ControlRepository)) {
				t.Helper()
				lock, err := local.Acquire(database)
				if err != nil {
					t.Fatal(err)
				}
				db, err := sqlite.Open(ctx, lock.Database(), "offline-replay", false)
				if err != nil {
					_ = lock.Close()
					t.Fatal(err)
				}
				fn(db, sqlite.NewControl(db))
				if err := db.Close(); err != nil {
					t.Fatal(err)
				}
				if err := lock.Close(); err != nil {
					t.Fatal(err)
				}
			}
			id := "offline-" + state
			if state == "failed" {
				prepare(func(db *sqlite.Store, _ *sqlite.ControlRepository) {
					if err := db.Write(ctx, db.Ownership().HostEpoch, func(ctx context.Context, tx storage.Tx) error {
						_, err := tx.Exec(ctx, "UPDATE schema_migrations SET checksum=? WHERE owner=?", string(bytes.Repeat([]byte{'0'}, 64)), headless.ModuleID)
						return err
					}); err != nil {
						t.Fatal(err)
					}
				})
			} else if state != "succeeded" {
				prepare(func(_ *sqlite.Store, repo *sqlite.ControlRepository) {
					digest, err := jsonwire.Digest(map[string]string{"kind": "database.migrate", "source_id": "primary", "owner": headless.ModuleID})
					if err != nil {
						t.Fatal(err)
					}
					if _, created, err := repo.StageMaintenance(ctx, id, "database.migrate", headless.ModuleID, digest); err != nil || !created {
						t.Fatalf("stage created=%v err=%v", created, err)
					}
					if state == "pending-reconcile" {
						if _, err := repo.FinishOperation(ctx, id, state, "migration-unconfirmed", "COMMIT_UNKNOWN"); err != nil {
							t.Fatal(err)
						}
					}
				})
			}
			args := []string{"database", "migrate", "--source", "primary", "--owner", headless.ModuleID, "--operation-id", id, "--offline"}
			if state == "failed" {
				if code, r := call(args...); code == 0 || r.ok {
					t.Fatalf("broken checksum accepted: code=%d result=%+v", code, r)
				}
			}
			for range 2 {
				code, r := call(args...)
				wantCode := 0
				if state == "failed" {
					wantCode = 1
				} else if state != "succeeded" {
					wantCode = 6
				}
				if code != wantCode || !r.ok || r.operation.State != state || r.operation.OperationID != id || r.operation.Effective != (state == "succeeded") {
					t.Fatalf("durable %s replay: code=%d want=%d result=%+v", state, code, wantCode, r)
				}
			}
			prepare(func(db *sqlite.Store, repo *sqlite.ControlRepository) {
				op, err := repo.Operation(ctx, id)
				if err != nil {
					t.Fatal(err)
				}
				if op.State != state || op.Effective != (state == "succeeded") {
					t.Fatalf("CLI disagrees with durable state: %+v", op)
				}
				if state == "failed" {
					if err := db.Read(ctx, func(ctx context.Context, tx storage.Tx) error {
						var checksum string
						if err := tx.QueryRow(ctx, "SELECT checksum FROM schema_migrations WHERE owner=?", headless.ModuleID).Scan(&checksum); err != nil {
							return err
						}
						if checksum != string(bytes.Repeat([]byte{'0'}, 64)) {
							t.Fatalf("replay silently changed incompatible checksum %s", checksum)
						}
						return nil
					}); err != nil {
						t.Fatal(err)
					}
				}
			})
		})
	}
}

type controlwireResult struct {
	ok        bool
	operation control.Operation
}
