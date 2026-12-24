//go:build fons_recovery && fons_data && fons_web && (linux || windows)

package workspace

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/testdb"
)

type buildPin struct {
	Release string `json:"release"`
	Path    string `json:"path"`
}

func readBuild(t *testing.T, project string) (p buildPin) {
	t.Helper()
	if os.Getenv("FONS_WEB_BUILDS") != "1" {
		t.Skip("set FONS_WEB_BUILDS=1 after building the shell and both plugins")
	}
	if e := json.Unmarshal(fileBytes(t, filepath.Join("../..", project, "dist", "pin.json")), &p); e != nil {
		t.Fatal(e)
	}
	return
}

func changeRelease(o operator, p buildPin, name, action, rev string) args {
	o.t.Helper()
	a := args{"operation_id": "test." + action + "." + name + "." + rev, "action": action, "plugin_id": "fons-example." + name, "release": p.Release, "expected_revision": rev}
	if action == "install" {
		a["path"] = p.Path
	}
	return o.call("web.change", a)
}

func TestRecoveryWebBindings(t *testing.T) {
	shell := readBuild(t, "web")
	editor := readBuild(t, "examples/web/editor")
	for _, driver := range []string{"sqlite", "postgres"} {
		for _, kind := range []string{"missing", "extra", "provider", "disabled"} {
			t.Run(driver+"/"+kind, func(t *testing.T) {
				if driver == "postgres" {
					t.Setenv("FONS_PRIMARY", testdb.Postgres(t))
				}
				root := t.TempDir()
				cfg, e := Init(t.Context(), root, Config{App: "slots", Driver: driver, RuntimePin: shell.Release, RuntimeDir: shell.Path})
				if e != nil {
					t.Fatal(e)
				}
				o, stop := start(t, root, cfg)
				changeRelease(o, editor, "editor", "install", "0")
				changeRelease(o, editor, "editor", "activate", "0")
				var stmt string
				switch kind {
				case "missing":
					stmt = `DELETE FROM extension_bindings WHERE extension_id='workspace.editor'`
				case "extra":
					stmt = `INSERT INTO extension_bindings VALUES('slots','unknown.slot','1.0.0','unbound',1,1)`
				case "provider":
					stmt = `UPDATE extension_bindings SET provider_id='other' WHERE extension_id='workspace.editor'`
				case "disabled":
					changeRelease(o, editor, "editor", "disable", "1")
					stmt = `UPDATE extension_bindings SET provider_id='fons-example.editor' WHERE extension_id='workspace.editor'`
				}
				if e = o.h.primary.Update(t.Context(), func(ctx context.Context, tx storage.Tx) error {
					_, e := tx.Exec(ctx, stmt)
					return e
				}); e != nil {
					t.Fatal(e)
				}
				stop()
				backup := backupRequest(t, root)
				if reason := refuse(t, "backup", backup); reason != "recovery.web-binding" {
					t.Fatal(reason)
				}
				missing(t, filepath.Join(backup.Bundle, "manifest.json"))
			})
		}
	}
}

func TestRecoveryWebInventory(t *testing.T) {
	shell := readBuild(t, "web")
	editor := readBuild(t, "examples/web/editor")
	inspector := readBuild(t, "examples/web/inspector")
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			if driver == "postgres" {
				t.Setenv("FONS_PRIMARY", testdb.Postgres(t))
			}
			t.Setenv("FONS_SOURCE_EXTRA", testdb.Postgres(t))
			root := t.TempDir()
			cfg, e := Init(t.Context(), root, Config{App: "studio", Driver: driver, RuntimePin: shell.Release, RuntimeDir: shell.Path, Sources: true, Tasks: true, Events: true})
			if e != nil {
				t.Fatal(e)
			}
			r := backupRequest(t, root)
			o, stop := start(t, root, cfg)
			o.call("source.register", args{"source_id": "extra", "connection_ref": "FONS_SOURCE_EXTRA", "operation_id": "extra.1"})
			o.bind(records.Owner, records.ID, "extra", "1")
			o.save("doc", "0", "web")
			o.wait("event.status", args{"source_id": "extra"}, "acknowledged_sequence", "1")
			for n, p := range map[string]buildPin{"editor": editor, "inspector": inspector} {
				changeRelease(o, p, n, "install", "0")
				changeRelease(o, p, n, "activate", "0")
			}
			before := changeRelease(o, inspector, "inspector", "disable", "1")
			stop()
			if e := os.Mkdir(filepath.Join(root, "web", "orphan"), 0700); e != nil {
				t.Fatal(e)
			}
			original := filepath.Join(root, "web", inspector.Release[7:], "entry.js")
			data := fileBytes(t, original)
			if e := os.Remove(original); e != nil {
				t.Fatal(e)
			}
			bad := r
			bad.Bundle = filepath.Join(t.TempDir(), "broken")
			refuse(t, "backup", bad)
			missing(t, filepath.Join(bad.Bundle, "manifest.json"))
			overwrite(t, original, data)
			b := mustRecovery(t, "backup", r)
			if b.Artifacts != 3 {
				t.Fatal("release count", b.Artifacts)
			}
			missing(t, filepath.Join(r.Bundle, "web", "orphan"))
			v := verifyRequest(r, b.Pin)
			dst := newBranch(t, v)
			blocked := dst
			blocked.PurgeOwner, blocked.PurgeStorage, blocked.PurgeCount = "example.transform", cfg.StorageID, "1"
			if reason := refuse(t, "purge-copy", blocked); reason != "recovery.purge-scope" {
				t.Fatal(reason)
			}
			missing(t, dst.Root)
			if driver == "postgres" {
				t.Setenv("FONS_PRIMARY", testdb.Postgres(t))
			}
			t.Setenv("FONS_SOURCE_EXTRA", testdb.Postgres(t))
			for _, pin := range []buildPin{shell, editor, inspector} {
				dir := filepath.Join(r.Bundle, "web", pin.Release[7:])
				f := filepath.Join(dir, "integrity.json")
				index := fileBytes(t, f)
				overwrite(t, f, append(index, ' '))
				refuse(t, "verify", v)
				refuse(t, "restore", dst)
				missing(t, dst.Root)
				if e := os.Remove(f); e != nil {
					t.Fatal(e)
				}
				refuse(t, "restore", dst)
				missing(t, dst.Root)
				overwrite(t, f, index)
			}
			mustRecovery(t, "restore", dst)
			current := readConfig(t, dst.Root)
			o, stop = start(t, dst.Root, current)
			if after := o.call("web.status", args{}); !reflect.DeepEqual(before, after) {
				t.Fatal("selection changed", before, after)
			}
			o.reject("web.change", args{"action": "activate", "plugin_id": "fons-example.inspector", "release": inspector.Release, "operation_id": "stale.toggle", "expected_revision": "1"}, "CONFLICT")
			status := changeRelease(o, inspector, "inspector", "activate", "2")
			for _, s := range status["plugins"].([]any) {
				if s.(args)["state"] != "ready" {
					t.Fatal(s)
				}
			}
			if o.call("record.get", args{"record_id": "doc"})["revision"] != "1" {
				t.Fatal("wrong restored source")
			}
			stop()
			if e := os.Remove(filepath.Join(dst.Root, "web", editor.Release[7:], "entry.js")); e != nil {
				t.Fatal(e)
			}
			if h, e := open(t.Context(), dst.Root, current, false, "127.0.0.1:0"); e == nil {
				h.close()
				t.Fatal("corrupt restored release admitted")
			}
		})
	}
}
