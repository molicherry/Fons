package app

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"fons.dev/fons/examples/headless"
	"fons.dev/fons/internal/control"
	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/local"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/storage/sqlite"
)

type backupFixture struct {
	config, source, bundle    string
	own                       storage.Ownership
	window, operation, unused string
	input                     json.RawMessage
}

func createBackupFixture(t *testing.T) backupFixture {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	f := backupFixture{config: filepath.Join(dir, "bootstrap.json"), source: filepath.Join(dir, "app.sqlite"), bundle: filepath.Join(dir, "bundle"), input: json.RawMessage(`{"record_id":"r-1","expected_revision":"0","text":"  ab中 c  "}`)}
	if err := Initialize(ctx, f.config, Config{Version: BootstrapVersion, AppID: "backup-app", Database: "sqlite", Location: f.source}); err != nil {
		t.Fatal(err)
	}
	lock, err := local.Acquire(f.source)
	if err != nil {
		t.Fatal(err)
	}
	db, err := sqlite.Open(ctx, f.source, "backup-app", false)
	if err != nil {
		_ = lock.Close()
		t.Fatal(err)
	}
	defer func() { _ = db.Close(); _ = lock.Close() }()
	f.own = db.Ownership()
	// Keep an idle SQLite connection open, with automatic checkpoints disabled.
	// No writer/Host remains active during OfflineBackup, but committed WAL
	// frames cannot disappear merely because the test closed its Store handle.
	idle, err := sql.Open("sqlite", f.source)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := idle.Conn(ctx)
	if err != nil {
		_ = idle.Close()
		t.Fatal(err)
	}
	if _, err = conn.ExecContext(ctx, "PRAGMA wal_autocheckpoint=0"); err != nil {
		t.Fatal(err)
	}
	if _, err = conn.ExecContext(ctx, "BEGIN"); err != nil {
		t.Fatal(err)
	}
	var pinnedEpoch string
	if err = conn.QueryRowContext(ctx, "SELECT host_epoch FROM fons_ownership").Scan(&pinnedEpoch); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = conn.ExecContext(context.Background(), "ROLLBACK"); _ = conn.Close(); _ = idle.Close() })
	repo := sqlite.NewControl(db)
	w, err := repo.Window(ctx, nil, headless.CommandID)
	if err != nil {
		t.Fatal(err)
	}
	f.window = w.WindowEpoch
	issued := time.Now().UnixMilli()
	f.operation = fmt.Sprintf("%s.%013d.%032x", f.window, issued, 1)
	f.unused = fmt.Sprintf("%s.%013d.%032x", f.window, issued, 2)
	engine, err := core.NewEngine(db, repo, headless.NewCommand(), core.Options{Queries: headless.Queries(), Repositories: headless.Repositories(), IdempotencyScope: "deployment:local", Policy: func(context.Context, string, json.RawMessage) error { return nil }})
	if err != nil {
		t.Fatal(err)
	}
	engine.SetReady(true)
	if _, err = engine.Invoke(ctx, f.operation, f.input); err != nil {
		t.Fatal(err)
	}
	if err = repo.Observe(ctx, control.Observation{ModuleID: headless.ModuleID, HostEpoch: f.own.HostEpoch, Generation: "old-generation", State: "ready", SelectionRevision: 1, ConfigRevision: 1}); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestBackupIncludesUncheckpointedWALAndRestoreChangesIdentities(t *testing.T) {
	f := createBackupFixture(t)
	ctx := context.Background()
	info, err := os.Stat(f.source + "-wal")
	if err != nil || info.Size() == 0 {
		t.Fatalf("fixture has no uncheckpointed WAL: %v", err)
	}
	mainOnly, err := sql.Open("sqlite", snapshotDSN(f.source, true)+"&immutable=1")
	if err != nil {
		t.Fatal(err)
	}
	var mainCount int
	err = mainOnly.QueryRowContext(ctx, "SELECT count(*) FROM example_transform_records").Scan(&mainCount)
	_ = mainOnly.Close()
	if err != nil || mainCount != 0 {
		t.Fatalf("positive control must prove main-file copy omits committed fact: count=%d err=%v", mainCount, err)
	}
	if err = OfflineBackup(ctx, f.config, f.bundle, "backup-001"); err != nil {
		t.Fatal(err)
	}
	m, _, err := verifiedBundle(ctx, f.bundle)
	if err != nil {
		t.Fatal(err)
	}
	if m.KeyRefs == nil || len(m.KeyRefs) != 0 || m.SourceCount != 1 {
		t.Fatal("wrong backup scope")
	}
	dest := t.TempDir()
	config := filepath.Join(dest, "restored.json")
	location := filepath.Join(dest, "restored.sqlite")
	if err = Restore(ctx, f.bundle, config, location); err != nil {
		t.Fatal(err)
	}
	c, err := LoadConfig(config)
	canonical, canonicalErr := local.NormalizeDatabase(location)
	if err != nil || canonicalErr != nil || c.AppID != "backup-app" || c.Location != canonical {
		t.Fatalf("restored bootstrap: %+v %v", c, err)
	}
	ro, conn, err := openSnapshot(ctx, location, true)
	if err != nil {
		t.Fatal(err)
	}
	var lineage, epoch, window, identity string
	var term int64
	if err = conn.QueryRowContext(ctx, "SELECT owner_lineage,owner_term,host_epoch,storage_identity FROM fons_ownership").Scan(&lineage, &term, &epoch, &identity); err != nil {
		t.Fatal(err)
	}
	if lineage == f.own.OwnerLineage || epoch == f.own.HostEpoch || term != 1 || identity != f.own.StorageIdentity {
		t.Fatalf("restoration reused authority or changed dataset identity: lineage=%s term=%d epoch=%s identity=%s", lineage, term, epoch, identity)
	}
	if err = conn.QueryRowContext(ctx, "SELECT window_epoch FROM fons_idempotency_windows").Scan(&window); err != nil || window == f.window {
		t.Fatalf("restoration reused command window: %q %v", window, err)
	}
	var observations, receipts, facts int
	if err = conn.QueryRowContext(ctx, "SELECT count(*) FROM module_observations").Scan(&observations); err != nil {
		t.Fatal(err)
	}
	if err = conn.QueryRowContext(ctx, "SELECT count(*) FROM fons_command_receipts").Scan(&receipts); err != nil {
		t.Fatal(err)
	}
	if err = conn.QueryRowContext(ctx, "SELECT count(*) FROM example_transform_records").Scan(&facts); err != nil {
		t.Fatal(err)
	}
	if observations != 0 || receipts != 1 || facts != 1 {
		t.Fatalf("restored facts/receipts/observations: %d/%d/%d", facts, receipts, observations)
	}
	_ = conn.Close()
	_ = ro.Close()
	lock, err := local.Acquire(location)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	db, err := sqlite.Open(ctx, location, c.AppID, false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = db.Migrate(ctx, db.Ownership().HostEpoch, migrations()); err != nil {
		t.Fatal(err)
	}
	repo := sqlite.NewControl(db)
	if err = seed(ctx, repo); err != nil {
		t.Fatal(err)
	}
	denied := false
	engine, err := core.NewEngine(db, repo, headless.NewCommand(), core.Options{Queries: headless.Queries(), Repositories: headless.Repositories(), IdempotencyScope: "deployment:local", Policy: func(context.Context, string, json.RawMessage) error {
		if denied {
			return fault.New("FORBIDDEN", "test.revoked")
		}
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	engine.SetReady(true)
	result, err := engine.Result(ctx, f.operation, json.RawMessage(`{"record_id":"r-1"}`))
	if err != nil {
		t.Fatal(err)
	}
	var value struct{ RecordID, Text, Revision string }
	if err = json.Unmarshal(result.Value, &value); err != nil || value.Text != "AB中 C" || value.Revision != "1" {
		t.Fatalf("retained receipt: %s %v", result.Value, err)
	}
	if _, err = engine.Invoke(ctx, f.operation, f.input); err != nil {
		t.Fatalf("retained old-window receipt should replay under current access: %v", err)
	}
	if _, err = engine.Invoke(ctx, f.unused, json.RawMessage(`{"record_id":"r-2","expected_revision":"0","text":"new"}`)); fault.Public(err).Reason != "operation.epoch-expired" {
		t.Fatalf("missing old-window operation executed: %v", err)
	}
	denied = true
	if _, err = engine.Result(ctx, f.operation, json.RawMessage(`{"record_id":"r-1"}`)); fault.Public(err).Code != "FORBIDDEN" {
		t.Fatalf("historical receipt bypassed current access: %v", err)
	}
	if err = db.Read(ctx, func(ctx context.Context, tx storage.Tx) error {
		return tx.QueryRow(ctx, "SELECT count(*) FROM example_transform_records").Scan(&facts)
	}); err != nil || facts != 1 {
		t.Fatalf("old-window retry changed business facts: %d %v", facts, err)
	}
}

func TestBackupRefusesOnlineAndNonemptyDirectory(t *testing.T) {
	f := createBackupFixture(t)
	ctx := context.Background()
	lock, err := local.Acquire(f.source)
	if err != nil {
		t.Fatal(err)
	}
	err = OfflineBackup(ctx, f.config, f.bundle, "online-attempt")
	_ = lock.Close()
	if fault.Public(err).Code != "NOT_READY" {
		t.Fatalf("backup bypassed Host exclusion: %v", err)
	}
	if _, err = os.Stat(f.bundle); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("online backup created bundle")
	}
	if err = os.Mkdir(f.bundle, 0700); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(f.bundle, "keep")
	if err = os.WriteFile(marker, []byte("preserve"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = OfflineBackup(ctx, f.config, f.bundle, "nonempty"); fault.Public(err).Code != "CONFLICT" {
		t.Fatalf("overwrote nonempty bundle: %v", err)
	}
	if data, err := os.ReadFile(marker); err != nil || string(data) != "preserve" {
		t.Fatal("changed existing backup contents")
	}
	if _, err = os.Stat(filepath.Join(f.bundle, backupManifestFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("failed backup published complete manifest")
	}
}

func TestRestorePreflightRejectsTamperingBeforeDestinationWrites(t *testing.T) {
	f := createBackupFixture(t)
	ctx := context.Background()
	if err := OfflineBackup(ctx, f.config, f.bundle, "backup-preflight"); err != nil {
		t.Fatal(err)
	}
	manifestBytes, err := os.ReadFile(filepath.Join(f.bundle, backupManifestFile))
	if err != nil {
		t.Fatal(err)
	}
	databaseBytes, err := os.ReadFile(filepath.Join(f.bundle, backupDatabase))
	if err != nil {
		t.Fatal(err)
	}
	for _, variant := range []string{"missing-manifest", "bad-hash", "wrong-app", "wrong-release", "wrong-schema", "missing-database", "extra-wal", "database-checksum-lie", "altered-table-with-original-ledger", "incompatible-binding"} {
		t.Run(variant, func(t *testing.T) {
			bundle := filepath.Join(t.TempDir(), "bundle")
			if err := os.Mkdir(bundle, 0700); err != nil {
				t.Fatal(err)
			}
			var m backupManifest
			if err := json.Unmarshal(manifestBytes, &m); err != nil {
				t.Fatal(err)
			}
			data := append([]byte(nil), databaseBytes...)
			switch variant {
			case "bad-hash":
				m.SHA256[backupDatabase] = fmt.Sprintf("%064x", 0)
			case "wrong-app":
				m.AppID = "other-app"
			case "wrong-release":
				m.BuiltinRelease = "sha256:" + fmt.Sprintf("%064x", 0)
			case "wrong-schema":
				m.SchemaLocks[0].Checksum = fmt.Sprintf("%064x", 0)
			case "database-checksum-lie":
				data = []byte("not a SQLite database")
				h := sha256.Sum256(data)
				m.SHA256[backupDatabase] = hex.EncodeToString(h[:])
			case "altered-table-with-original-ledger", "incompatible-binding":
				candidate := filepath.Join(t.TempDir(), "candidate.sqlite")
				if err := os.WriteFile(candidate, data, 0600); err != nil {
					t.Fatal(err)
				}
				db, conn, err := openSnapshot(ctx, candidate, false)
				if err != nil {
					t.Fatal(err)
				}
				statement := "ALTER TABLE example_transform_records ADD COLUMN undeclared TEXT"
				if variant == "incompatible-binding" {
					statement = "UPDATE extension_bindings SET provider_id='unavailable-provider'"
				}
				_, err = conn.ExecContext(ctx, statement)
				_ = conn.Close()
				_ = db.Close()
				if err != nil {
					t.Fatal(err)
				}
				data, err = os.ReadFile(candidate)
				if err != nil {
					t.Fatal(err)
				}
				h := sha256.Sum256(data)
				m.SHA256[backupDatabase] = hex.EncodeToString(h[:])
			}
			encoded, err := json.Marshal(m)
			if err != nil {
				t.Fatal(err)
			}
			if variant != "missing-manifest" {
				if err = os.WriteFile(filepath.Join(bundle, backupManifestFile), encoded, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if variant != "missing-database" {
				if err = os.WriteFile(filepath.Join(bundle, backupDatabase), data, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if variant == "extra-wal" {
				if err = os.WriteFile(filepath.Join(bundle, backupDatabase+"-wal"), []byte("unhashed"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			dest := filepath.Join(t.TempDir(), "destination")
			if err = Restore(ctx, bundle, filepath.Join(dest, "bootstrap.json"), filepath.Join(dest, "app.sqlite")); err == nil {
				t.Fatal("invalid bundle restored")
			}
			if _, err = os.Stat(dest); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("failed read-only preflight wrote destination: %v", err)
			}
		})
	}
	unchanged, err := os.ReadFile(filepath.Join(f.bundle, backupDatabase))
	if err != nil || string(unchanged) != string(databaseBytes) {
		t.Fatal("restore preflight changed source bundle")
	}
}

func TestRestoreRefusesExistingDestination(t *testing.T) {
	f := createBackupFixture(t)
	ctx := context.Background()
	if err := OfflineBackup(ctx, f.config, f.bundle, "backup-existing"); err != nil {
		t.Fatal(err)
	}
	dest := t.TempDir()
	existing := filepath.Join(dest, "owned.sqlite")
	if err := os.WriteFile(existing, []byte("preserve"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Restore(ctx, f.bundle, filepath.Join(dest, "new.json"), existing); fault.Public(err).Code != "CONFLICT" {
		t.Fatalf("existing destination was overwritten: %v", err)
	}
	data, err := os.ReadFile(existing)
	if err != nil || string(data) != "preserve" {
		t.Fatal("destination changed")
	}
	if _, err = os.Stat(existing + ".lock"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("existing-destination preflight created lock")
	}
}
