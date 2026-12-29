//go:build linux

package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"fons.dev/fons/internal/local"
)

func TestInitializeRejectsBootstrapSymlinkAndSocketCollisions(t *testing.T) {
	for _, kind := range []string{"symlink-parent", "symlink-file", "socket"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			database := filepath.Join(dir, "app.sqlite")
			config := filepath.Join(dir, "fons.json")
			switch kind {
			case "symlink-parent":
				if err := os.Symlink(dir, filepath.Join(dir, "alias")); err != nil {
					t.Fatal(err)
				}
				config = filepath.Join(dir, "alias", "app.sqlite")
			case "symlink-file":
				if err := os.Symlink(database, config); err != nil {
					t.Fatal(err)
				}
			case "socket":
				config = local.Endpoint(database)
			}
			if err := Initialize(context.Background(), config, Config{Version: BootstrapVersion, AppID: "collision", Database: "sqlite", Location: database}); err == nil {
				t.Fatal("aliased or reserved bootstrap accepted")
			}
			for _, path := range []string{database, database + ".lock", database + "-wal", database + "-shm"} {
				if _, err := os.Lstat(path); !os.IsNotExist(err) {
					t.Fatalf("collision created %s: %v", path, err)
				}
			}
		})
	}
}
