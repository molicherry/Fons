//go:build fons_web || fons_data

package workspace

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"os"
	"path/filepath"
	"testing"

	"fons.dev/fons/internal/local"
	"fons.dev/fons/internal/storage/sqlite"
)

func TestSQLiteOpenFailure(t *testing.T) {
	cfg := Config{App: "startup", Driver: "sqlite"}
	t.Run("cancelled-init", func(t *testing.T) {
		root := t.TempDir()
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := Init(ctx, root, cfg); !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled initialization: %v", err)
		}
		for _, name := range []string{"workspace.json", "workspace.db"} {
			if _, err := os.Lstat(filepath.Join(root, name)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("unexpected %s after cancellation: %v", name, err)
			}
		}
		// A fresh retry must be able to take the same lock.
		if _, err := Init(t.Context(), root, cfg); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("exhausted-term", func(t *testing.T) {
		root := t.TempDir()
		saved, err := Init(t.Context(), root, cfg)
		if err != nil {
			t.Fatal(err)
		}
		uri := sqlite.FileURL(Location(root))
		db, err := sql.Open("sqlite", uri.String())
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		var epoch string
		if err = db.QueryRow("UPDATE fons_ownership SET owner_term=? WHERE slot=1 RETURNING host_epoch", int64(math.MaxInt64)).Scan(&epoch); err != nil {
			t.Fatal(err)
		}
		if h, err := open(t.Context(), root, saved, false, ""); err == nil {
			h.close()
			t.Fatal("opened an exhausted store")
		} else if err.Error() != "ownership term exhausted" {
			t.Fatalf("lost storage failure: %v", err)
		}
		lock, err := local.Acquire(Location(root))
		if err != nil {
			t.Fatal(err)
		}
		defer lock.Close()
		var unchanged bool
		if err = db.QueryRow("SELECT host_epoch=? AND owner_term=? FROM fons_ownership WHERE slot=1", epoch, int64(math.MaxInt64)).Scan(&unchanged); err != nil || !unchanged {
			t.Fatalf("failed restart changed ownership: %t %v", unchanged, err)
		}
	})
}
