//go:build fons_web && (linux || windows)

package react

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"fons.dev/fons/internal/control"
	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/storage/sqlite"
)

type powerCut struct {
	storage.Database
	point string
}

func (c *powerCut) Write(ctx context.Context, epoch string, fn func(context.Context, storage.Tx) error) error {
	if c.point == "published" {
		os.Exit(81)
	}
	e := c.Database.Write(ctx, epoch, fn)
	if e == nil && c.point == "installed" {
		os.Exit(82)
	}
	return e
}

func openUI(t *testing.T, root, runtimeDir, pin string) (*Manager, *powerCut) {
	t.Helper()
	ctx := t.Context()
	db, e := sqlite.Open(ctx, filepath.Join(root, "control.db"), "demo", runtimeDir != "")
	must(t, e)
	t.Cleanup(func() { db.Close() })
	must(t, db.Migrate(ctx, db.Ownership().HostEpoch, append(sqlite.ControlMigrations(), Migrations()...)))
	must(t, sqlite.NewControl(db).Seed(ctx, control.Seed{}))
	trap := &powerCut{Database: db}
	gate := core.NewAdmission(trap)
	d, e := gate.Attach("primary", trap)
	must(t, e)
	m, e := Open(ctx, gate, d, profile(), filepath.Join(root, "web"), runtimeDir, pin)
	must(t, e)
	return m, trap
}

func TestWebInterruptedInstall(t *testing.T) {
	const id = "fons-example.editor"
	ctx := t.Context()
	if point := os.Getenv("FONS_UI_STOP"); point != "" {
		m, db := openUI(t, os.Getenv("FONS_UI_ROOT"), "", os.Getenv("FONS_UI_RUNTIME"))
		db.point = point
		must(t, m.Apply(ctx, Change{"install", "install", id, os.Getenv("FONS_UI_RELEASE"), 0, os.Getenv("FONS_UI_PATH")}))
		t.Fatal("missed stop")
	}
	for _, point := range []string{"published", "installed"} {
		t.Run(point, func(t *testing.T) {
			root := t.TempDir()
			host, pin := runtime(t)
			path, release := writeRelease(t, pluginFiles(t))
			_, db := openUI(t, root, host, pin)
			must(t, db.Close())
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestWebInterruptedInstall$")
			cmd.Env = append(os.Environ(), "FONS_UI_ROOT="+root, "FONS_UI_RUNTIME="+pin, "FONS_UI_RELEASE="+release, "FONS_UI_PATH="+path, "FONS_UI_STOP="+point)
			b, e := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(e, &exit) || exit.ExitCode() != map[string]int{"published": 81, "installed": 82}[point] {
				t.Fatalf("child: %v %s", e, b)
			}
			m, _ := openUI(t, root, "", pin)
			entries, e := m.Status(ctx)
			must(t, e)
			if point == "published" && len(entries) != 0 || point == "installed" && (len(entries) != 1 || entries[0].State != "installed") {
				t.Fatal(entries)
			}
			manifest, e := m.Manifest(ctx, "test", 1)
			must(t, e)
			if len(manifest.Plugins) != 0 {
				t.Fatal("implicitly activated")
			}
			result, e := m.Collect(ctx)
			must(t, e)
			if result.Removed != 0 {
				t.Fatal(result)
			}
			now := time.Now().Add(Retention + time.Minute)
			m.now = func() time.Time { return now }
			result, e = m.Collect(ctx)
			must(t, e)
			if point == "published" && result.Removed != 1 || point == "installed" && result.Retained != 2 {
				t.Fatal(result)
			}
			must(t, m.Apply(ctx, Change{"install", "install", id, release, 0, path}))
			must(t, m.Apply(ctx, Change{"enable", "activate", id, release, 0, ""}))
			if _, e := m.Asset(ctx, release, "entry.js"); e != nil {
				t.Fatal(e)
			}
		})
	}
}

func TestRetentionAndRelease(t *testing.T) {
	const id = "fons-example.editor"
	ctx := t.Context()
	root := t.TempDir()
	host, pin := runtime(t)
	m, db := openUI(t, root, host, pin)
	files := pluginFiles(t)
	path, l1 := writeRelease(t, files)
	files["editor.css"] = []byte(".fe-card{display:grid}")
	next, l2 := writeRelease(t, files)
	now := time.Now().Add(time.Minute)
	m.now = func() time.Time { return now }
	must(t, m.Apply(ctx, Change{"add1", "install", id, l1, 0, path}))
	must(t, m.Apply(ctx, Change{"first", "activate", id, l1, 0, ""}))
	now = now.Add(Retention * 2)
	must(t, m.Apply(ctx, Change{"add2", "install", id, l2, 0, next}))
	must(t, m.Apply(ctx, Change{"second", "activate", id, l2, 1, ""}))
	retire := Change{"retire", "retire", id, l1, 2, ""}
	now = now.Add(Retention - time.Millisecond)
	code(t, m.Apply(ctx, retire), "CONFLICT")
	data, e := m.Asset(ctx, l1, "entry.js")
	must(t, e)
	if len(data) == 0 {
		t.Fatal("missing old asset")
	}
	status, e := m.Status(ctx)
	must(t, e)
	for _, s := range status {
		if s.Release == l1 && s.Retained != now.UnixMilli()+1 {
			t.Fatal(s)
		}
	}
	must(t, db.Close())
	m, db = openUI(t, root, "", pin)
	m.now = func() time.Time { return now }
	code(t, m.Apply(ctx, retire), "CONFLICT")
	now = now.Add(time.Millisecond)
	code(t, m.Apply(ctx, Change{"current", "retire", id, l2, 2, ""}), "CONFLICT")
	code(t, m.Apply(ctx, Change{"stale", "retire", id, l1, 1, ""}), "CONFLICT")
	before, e := m.Collect(ctx)
	must(t, e)
	if before.Retained != 3 || before.Removed != 0 {
		t.Fatal(before)
	}
	must(t, m.Apply(ctx, retire))
	must(t, m.Apply(ctx, retire))
	_, e = m.Asset(ctx, l1, "entry.js")
	code(t, e, "NOT_FOUND")
	must(t, db.Close())
	m, _ = openUI(t, root, "", pin)
	m.now = func() time.Time { return now }
	must(t, m.Apply(ctx, Change{"off", "disable", id, l2, 2, ""}))
	code(t, m.Apply(ctx, Change{"protected", "retire", id, l2, 3, ""}), "CONFLICT")
	result, e := m.Collect(ctx)
	must(t, e)
	if result.Removed != 1 || result.Retained != 2 {
		t.Fatal(result)
	}
	if _, e := os.Lstat(filepath.Join(root, "web", l1[7:])); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("release still present", e)
	}
	for _, pair := range [][2]string{{l2, "entry.js"}, {pin, "shell.js"}} {
		_, e = m.Asset(ctx, pair[0], pair[1])
		must(t, e)
	}
	// Old retirement replay must not touch a separately reinstalled pin.
	must(t, m.Apply(ctx, Change{"reinstall", "install", id, l1, 0, path}))
	must(t, m.Apply(ctx, retire))
	must(t, m.Apply(ctx, Change{"back", "activate", id, l1, 3, ""}))
}
