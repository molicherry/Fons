//go:build fons_wasm && (linux || windows)

package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/local"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/storage/sqlite"
)

func processorFixture(t *testing.T) backupFixture {
	t.Helper()
	// Leave the original pinned reader open so both the business commit and
	// the optional migration are absent from a naive main-file copy.
	f := createBackupFixture(t)
	ctx := t.Context()
	lock, err := local.Acquire(f.source)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	db, err := sqlite.Open(ctx, lock.Database(), "backup-app", false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	r, err := release()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = sqlite.OpenProcessors(ctx, db, migrations(), seedFor(r), false); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestProcessorBackupIncludesWALAndValidatesEmptySet(t *testing.T) {
	f := processorFixture(t)
	ctx := t.Context()
	if info, err := os.Stat(f.source + "-wal"); err != nil || info.Size() == 0 {
		t.Fatal("missing uncheckpointed WAL")
	}
	pin, err := BackupPinned(ctx, f.config, f.bundle, "v2", "")
	if err != nil {
		t.Fatal(err)
	}
	m, _, err := verifiedBundle(ctx, f.bundle)
	if err != nil {
		t.Fatal(err)
	}
	var index processorIndex
	if json.Unmarshal(m.Processors, &index) != nil || index.Records != 1 || index.Receipts != 1 || index.Artifacts == nil || len(index.Artifacts) != 0 || index.StorageID != f.own.StorageIdentity || m.Version != processorBackupVersion {
		t.Fatalf("inconsistent index: %+v", index)
	}
	dest := t.TempDir()
	config := filepath.Join(dest, "new.json")
	report, err := RestorePinned(ctx, "restore", f.bundle, config, "new.db", "", pin)
	if err != nil || report.Epoch == index.Epoch || report.StorageID != index.StorageID || report.Schema != 2 || report.Artifacts != 0 {
		t.Fatalf("%+v %v", report, err)
	}
	if err := OfflineBackup(ctx, config, filepath.Join(dest, "again"), "new"); err != nil {
		t.Fatal(err)
	}
}

func TestProcessorRestoreRejectsWrongSetBeforeTouchingDestination(t *testing.T) {
	f := processorFixture(t)
	ctx := t.Context()
	if err := OfflineBackup(ctx, f.config, f.bundle, "copy"); err != nil {
		t.Fatal(err)
	}
	manifest := filepath.Join(f.bundle, backupManifestFile)
	good, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	for _, variant := range []string{"unknown", "extra", "wrong-count", "wrong-owner", "missing-index", "empty-null", "path", "missing-root", "symlink-root", "downgrade", "extra-ledger"} {
		t.Run(variant, func(t *testing.T) {
			var m map[string]any
			if err := json.Unmarshal(good, &m); err != nil {
				t.Fatal(err)
			}
			p := m["processors"].(map[string]any)
			root := filepath.Join(f.bundle, backupArtifacts)
			switch variant {
			case "extra":
				extra := filepath.Join(root, "unregistered")
				if err := os.Mkdir(extra, 0700); err != nil {
					t.Fatal(err)
				}
				defer os.Remove(extra)
			case "unknown":
				p["unrecognized"] = false
			case "wrong-count":
				p["receipts"] = "0"
			case "wrong-owner":
				p["host_epoch"] = "substituted"
			case "missing-index":
				delete(m, "processors")
			case "empty-null":
				p["artifacts"] = nil
			case "path":
				p["artifacts"] = []map[string]string{{"artifact_ref": "../outside"}}
			case "missing-root", "symlink-root":
				aside := filepath.Join(t.TempDir(), "other")
				if err := os.Rename(root, aside); err != nil {
					t.Fatal(err)
				}
				defer os.Rename(aside, root)
				if variant == "symlink-root" {
					if err := os.Symlink(aside, root); err != nil {
						t.Fatal(err)
					}
					defer os.Remove(root)
				}
			case "downgrade":
				m["version"] = backupVersion
			case "extra-ledger":
				m["schema_locks"] = append(m["schema_locks"].([]any), m["schema_locks"].([]any)[0])
			}
			edited, _ := json.Marshal(m)
			if err := os.WriteFile(manifest, edited, 0600); err != nil {
				t.Fatal(err)
			}
			dest := filepath.Join(t.TempDir(), "no-output")
			// Even a new outer pin cannot bless an index contradicting the DB.
			if _, err := RestorePinned(ctx, "restore", f.bundle, filepath.Join(dest, "bootstrap"), "app.db", "", backupPin(edited)); err == nil {
				t.Fatal("accepted bad set")
			}
			if _, err := os.Stat(dest); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("created output before preflight")
			}
		})
	}
}

type cutAfterTree struct{ backupFiles }

func (cutAfterTree) transfer(ctx context.Context, from, to string, exact bool) error {
	if err := os.Mkdir(to, 0700); err != nil {
		return err
	}
	return context.Canceled
}

func TestProcessorRestoreCutOrCollisionNeverPublishesDanglingReferences(t *testing.T) {
	f := processorFixture(t)
	ctx := t.Context()
	if err := OfflineBackup(ctx, f.config, f.bundle, "cut"); err != nil {
		t.Fatal(err)
	}
	m, data, err := verifiedBundle(ctx, f.bundle)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	db := filepath.Join(dir, "app.db")
	config := filepath.Join(dir, "bootstrap")
	for _, bad := range []string{db + ".plugins", filepath.Join(db+".plugins", "file"), filepath.Join(f.bundle, "config")} {
		if err := Restore(ctx, f.bundle, bad, db); fault.Public(err).Code != "INVALID_ARGUMENT" {
			t.Fatal("configuration collision", bad, err)
		}
	}
	if err := OfflineBackup(ctx, f.config, filepath.Join(f.source+".plugins", "bundle"), "inside"); fault.Public(err).Code != "INVALID_ARGUMENT" {
		t.Fatal("artifact root collision", err)
	}
	m.layout.files = cutAfterTree{m.layout.files}
	if err = restoreVerified(ctx, f.bundle, config, db, m, data, restoreOptions{}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err = Restore(ctx, f.bundle, config, db); fault.Public(err).Code != "CONFLICT" {
		t.Fatal("overwrote artifact remnant", err)
	}
	for _, name := range []string{db, config} {
		if _, err := os.Stat(name); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("published %s", name)
		}
	}
}

func TestUpgradeRefusesPendingAndRollbackPreservesIt(t *testing.T) {
	f := processorFixture(t)
	ctx := t.Context()
	// The real previous executable is exercised by tests/f2a/recovery.py.
	// A distinct release pin also isolates the nonterminal-operation guard.
	from := "sha256:" + strings.Repeat("e", 64)
	lock, err := local.Acquire(f.source)
	if err != nil {
		t.Fatal(err)
	}
	store, err := sqlite.Open(ctx, lock.Database(), "backup-app", false)
	if err != nil {
		t.Fatal(err)
	}
	err = store.Write(ctx, store.Ownership().HostEpoch, func(ctx context.Context, tx storage.Tx) error {
		if _, e := tx.Exec(ctx, "UPDATE module_selections SET release=?", from); e != nil {
			return e
		}
		_, e := tx.Exec(ctx, `INSERT INTO runtime_operations VALUES ('backup-app','op','plugin.bind','example.transform.normalize',?,1,'running','desired-committed','{}',NULL,1,1)`, strings.Repeat("b", 64))
		return e
	})
	_ = store.Close()
	_ = lock.Close()
	if err != nil {
		t.Fatal(err)
	}
	pin, err := BackupPinned(ctx, f.config, f.bundle, "pending", from)
	if err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(t.TempDir(), "target", "bootstrap")
	if _, err = RestorePinned(ctx, "upgrade", f.bundle, config, "app.db", from, pin); fault.Public(err).Reason != "upgrade.pending" {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Dir(config)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("created upgrade target")
	}
	report, err := RestorePinned(ctx, "rollback", f.bundle, config, "app.db", from, pin)
	if err != nil || report.Pending != 1 || report.Release != from {
		t.Fatalf("%+v %v", report, err)
	}
}
