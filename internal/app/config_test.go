package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/local"
)

func TestInitializeRejectsStoragePathCollisionsBeforeCreatingFiles(t *testing.T) {
	for _, suffix := range []string{"", ".lock", "-wal", "-shm", "-journal"} {
		t.Run("database"+suffix, func(t *testing.T) {
			dir := t.TempDir()
			database := filepath.Join(dir, "app.sqlite")
			config := database + suffix
			err := Initialize(context.Background(), config, Config{Version: BootstrapVersion, AppID: "collision", Database: "sqlite", Location: database})
			if err == nil || fault.Public(err).Code != "INVALID_ARGUMENT" {
				t.Fatalf("colliding bootstrap accepted: %v", err)
			}
			entries, err := os.ReadDir(dir)
			if err != nil || len(entries) != 0 {
				t.Fatalf("collision created storage files: %v %v", entries, err)
			}
		})
	}
}

func TestInitializeSeparateBootstrapIsReadableAndIdempotent(t *testing.T) {
	dir := t.TempDir()
	config := filepath.Join(dir, "config", "fons.json")
	database := filepath.Join(dir, "data", "app.sqlite")
	c := Config{Version: BootstrapVersion, AppID: "separate", Database: "sqlite", Location: database}
	for i := 0; i < 2; i++ {
		if err := Initialize(context.Background(), config, c); err != nil {
			t.Fatal(err)
		}
		loaded, err := LoadConfig(config)
		canonical, canonicalErr := local.NormalizeDatabase(database)
		if err != nil || canonicalErr != nil || loaded.AppID != c.AppID || loaded.Location != canonical {
			t.Fatalf("invalid bootstrap after init: %+v %v", loaded, err)
		}
	}
}
