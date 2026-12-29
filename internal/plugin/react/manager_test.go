//go:build fons_web && (linux || windows)

package react

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"fons.dev/fons/internal/control"
	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/plugin/artifact"
	"fons.dev/fons/internal/storage/sqlite"
)

func must(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}
func code(t *testing.T, e error, want string) {
	t.Helper()
	if e == nil || fault.Public(e).Code != want {
		t.Fatalf("wanted %s, got %v", want, e)
	}
}
func encode(x any) []byte {
	v, e := json.Marshal(x)
	if e != nil {
		panic(e)
	}
	return v
}
func writeRelease(t *testing.T, files map[string][]byte) (string, string) {
	t.Helper()
	root := t.TempDir()
	index := map[string]any{}
	for name, value := range files {
		must(t, os.WriteFile(filepath.Join(root, name), value, 0600))
		index[name] = map[string]string{"size": fmt.Sprint(len(value)), "sha256": fmt.Sprintf("%x", sha256.Sum256(value))}
	}
	raw := encode(map[string]any{"schema": "fons.integrity/v1", "files": index})
	must(t, os.WriteFile(filepath.Join(root, "integrity.json"), raw, 0600))
	return root, fmt.Sprintf("sha256:%x", sha256.Sum256(raw))
}
func fixture(files map[string][]byte, plugin bool) map[string][]byte {
	chunks := map[string]any{}
	edges := []map[string]any{}
	var imports = []string{}
	if plugin {
		imports = []string{"@fons/web"}
		edges = append(edges, map[string]any{"path": "@fons/web", "kind": "import-statement", "external": true})
	}
	for name, b := range files {
		if strings.HasSuffix(name, ".js") {
			chunks[name] = map[string]any{"bytes": len(b), "inputs": []string{"index.tsx"}, "imports": imports, "exports": []string{"activate"}}
		}
	}
	files["graph.json"] = encode(map[string]any{"schema": "fons.web-build/v1", "esbuild": "0.28.2", "chunks": chunks, "inputs": map[string]any{"index.tsx": map[string]any{"bytes": 100, "imports": edges}}})
	return files
}
func runtime(t *testing.T) (string, string) {
	f := map[string][]byte{"shell.js": []byte("export {}"), "theme.css": []byte("body{}"), "runtime.json": encode(map[string]any{"schema": "fons.runtime/v1", "versions": versions, "imports": shared})}
	for _, v := range shared {
		f[v] = []byte("export {}")
	}
	return writeRelease(t, fixture(f, false))
}
func profile() Profile {
	return Profile{APIs: map[string]string{"example.workspace.get": "1.0.0", "example.transform.put": "1.0.0"}, Slots: map[string]Slot{"workspace.editor": {"1.0.0", []string{"example.workspace.get", "example.transform.put"}}, "workspace.inspector": {"1.0.0", []string{"example.workspace.get"}}}}
}
func pluginFiles(t *testing.T) map[string][]byte {
	raw, e := os.ReadFile("../../../examples/web/editor/plugin.json")
	must(t, e)
	return fixture(map[string][]byte{"entry.js": []byte(`import {useTheme} from "@fons/web";export async function activate(){return {useTheme}}`), "plugin.json": raw, "editor.css": []byte(".fe-card{}")}, true)
}
func TestIndependentBuilds(t *testing.T) {
	if os.Getenv("FONS_WEB_BUILDS") == "" {
		if os.Getenv("FONS_F2_ACCEPT") == "1" {
			t.Fatal("Web acceptance needs independent builds")
		}
		t.Skip("build both React projects first")
	}
	for _, piece := range []string{"editor", "inspector"} {
		var v struct{ Release, Path string }
		raw, e := os.ReadFile("../../../examples/web/" + piece + "/dist/pin.json")
		must(t, e)
		must(t, json.Unmarshal(raw, &v))
		b, e := artifact.ReadFlat(t.Context(), v.Path, v.Release)
		must(t, e)
		_, e = checkPlugin(b, "fons-example."+piece, profile())
		must(t, e)
	}
}

func TestGraphAndManifest(t *testing.T) {
	for _, pair := range [][2]string{
		{`"react": "19.3.1"`, `"react": "18.4.0"`}, {"example.workspace.get", "example.unlisted.get"}, {"editor.css", "../editor.css"},
		{"\"type\": \"object\"", "\"$ref\": \"https://invalid.example/schema\""},
		{"\"schema\":", "\"schema\":\"duplicate\",\"schema\":"}, {"\"schema\":", "\"alien\":1,\"schema\":"},
	} {
		files := pluginFiles(t)
		changed := strings.Replace(string(files["plugin.json"]), pair[0], pair[1], 1)
		if changed == string(files["plugin.json"]) {
			t.Fatal(pair)
		}
		files["plugin.json"] = []byte(changed)
		path, pin := writeRelease(t, files)
		b, e := artifact.ReadFlat(t.Context(), path, pin)
		must(t, e)
		if _, e = checkPlugin(b, "fons-example.editor", profile()); e == nil {
			t.Fatal(pair)
		}
	}
	for _, statement := range []string{`import x from "react/private";`, `import "https://example.test/another.js";`, `const u="react"; import(u);`, `export * from "./copy.js";`} {
		files := pluginFiles(t)
		files["entry.js"] = append([]byte(statement), files["entry.js"]...)
		path, pin := writeRelease(t, fixture(files, true))
		b, e := artifact.ReadFlat(t.Context(), path, pin)
		must(t, e)
		if _, e = checkPlugin(b, "fons-example.editor", profile()); e == nil {
			t.Fatal(statement)
		}
	}
}
func TestRolloutAndIntegrity(t *testing.T) {
	ctx := t.Context()
	db, e := sqlite.Open(ctx, filepath.Join(t.TempDir(), "control.db"), "demo", true)
	must(t, e)
	defer db.Close()
	must(t, db.Migrate(ctx, db.Ownership().HostEpoch, append(sqlite.ControlMigrations(), Migrations()...)))
	must(t, sqlite.NewControl(db).Seed(ctx, control.Seed{}))
	gate := core.NewAdmission(db)
	d, e := gate.Attach("primary", db)
	must(t, e)
	store := filepath.Join(t.TempDir(), "web")
	host, pin := runtime(t)
	manager, e := Open(ctx, gate, d, profile(), store, host, pin)
	must(t, e)
	const id = "fons-example.editor"
	files := pluginFiles(t)
	p1, l1 := writeRelease(t, files)
	files["editor.css"] = []byte(".fe-card{display:flex}")
	p2, l2 := writeRelease(t, files)
	add := Change{"first", "install", id, l1, 0, p1}
	must(t, manager.Apply(ctx, add))
	must(t, manager.Apply(ctx, add))
	must(t, manager.Apply(ctx, Change{"activate", "activate", id, l1, 0, ""}))
	m, e := manager.Manifest(ctx, "alice", 1)
	must(t, e)
	if len(m.Plugins) != 1 {
		t.Fatal(m)
	}
	old := map[string]string{"workspace.editor": "1"}
	must(t, m.Expect("workspace.editor", old))
	must(t, manager.Apply(ctx, Change{"second", "install", id, l2, 0, p2}))
	code(t, manager.Apply(ctx, Change{"bad", "activate", id, l2, 0, ""}), "CONFLICT")
	must(t, manager.Apply(ctx, Change{"upgrade", "activate", id, l2, 1, ""}))
	newer, e := manager.Manifest(ctx, "alice", 1)
	must(t, e)
	code(t, newer.Expect("workspace.editor", old), "STALE_PLAN")
	must(t, manager.Apply(ctx, Change{"rollback", "activate", id, l1, 2, ""}))
	again, e := manager.Manifest(ctx, "alice", 1)
	must(t, e)
	if again.Revision == m.Revision || again.Plugins[0].Generation == m.Plugins[0].Generation {
		t.Fatal("generation reused")
	}
	code(t, again.Expect("workspace.editor", old), "STALE_PLAN")
	code(t, manager.Apply(ctx, Change{"rollback", "disable", id, l1, 3, ""}), "CONFLICT")
	restart, e := Open(ctx, gate, d, profile(), store, "", pin)
	must(t, e)
	restored, e := restart.Manifest(ctx, "alice", 1)
	must(t, e)
	if restored.Plugins[0].Generation == again.Plugins[0].Generation {
		t.Fatal("generation survived restart")
	}
	b, e := restart.Asset(ctx, l1, "entry.js")
	must(t, e)
	b[0] ^= 1
	must(t, os.WriteFile(filepath.Join(store, l1[7:], "entry.js"), b, 0600))
	if data, e := restart.Asset(ctx, l1, "entry.js"); data != nil || e == nil {
		t.Fatal("corrupt bytes returned")
	}
	restart, e = Open(ctx, gate, d, profile(), store, "", pin)
	must(t, e)
	blocked, e := restart.Manifest(ctx, "alice", 1)
	must(t, e)
	if len(blocked.Plugins) != 0 {
		t.Fatal("reopened corrupt release")
	}
	must(t, restart.Apply(ctx, Change{"rescue", "activate", id, l2, 3, ""}))
	must(t, restart.Apply(ctx, Change{"stop", "disable", id, l2, 4, ""}))
}
