//go:build linux

package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/local"
)

func TestRestoreRejectsAliasedBootstrapStoragePathsBeforeWriting(t *testing.T) {
	f := createBackupFixture(t)
	ctx := context.Background()
	if err := OfflineBackup(ctx, f.config, f.bundle, "restore-path-fixture"); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"", ".lock", "-wal", "-shm", "-journal", "socket"} {
		t.Run("database"+suffix, func(t *testing.T) {
			dir := t.TempDir()
			real := filepath.Join(dir, "real")
			alias := filepath.Join(dir, "alias")
			if err := os.Mkdir(real, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(real, alias); err != nil {
				t.Fatal(err)
			}
			database := filepath.Join(real, "app.sqlite")
			config := filepath.Join(alias, "app.sqlite"+suffix)
			if suffix == "socket" {
				rel, err := filepath.Rel(real, local.Endpoint(database))
				if err != nil {
					t.Fatal(err)
				}
				config = filepath.Join(alias, rel)
			}
			err := Restore(ctx, f.bundle, config, database)
			if err == nil || fault.Public(err).Code != "INVALID_ARGUMENT" {
				t.Fatalf("aliased bootstrap/storage collision accepted: %v", err)
			}
			if err := filepath.WalkDir(real, func(path string, entry os.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if !entry.IsDir() {
					t.Errorf("rejected restore created storage file %s", path)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestRestoreAllowsDistinctBootstrapThroughDirectoryAlias(t *testing.T) {
	f := createBackupFixture(t)
	ctx := context.Background()
	if err := OfflineBackup(ctx, f.config, f.bundle, "restore-path-positive"); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	real := filepath.Join(dir, "real")
	alias := filepath.Join(dir, "alias")
	if err := os.Mkdir(real, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, alias); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(alias, "bootstrap.json")
	database := filepath.Join(real, "app.sqlite")
	if err := Restore(ctx, f.bundle, config, database); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadConfig(config)
	if err != nil || loaded.Location != database || loaded.AppID != "backup-app" {
		t.Fatalf("valid aliased bootstrap failed: %+v %v", loaded, err)
	}
}
