//go:build fons_wasm && (linux || windows)

package plugin_test

import (
	"os"
	"path/filepath"
	"testing"

	"fons.dev/fons/internal/control"
	"fons.dev/fons/internal/fault"
)

func TestReactivationRevalidatesReleaseAndAuthority(t *testing.T) {
	f := setup(t)
	generation := func() string {
		status, err := f.manager.Status(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return status.(object)["observations"].(map[string]control.PluginObservation)[lookup].Generation
	}
	// Keep a second provider live, as in a pipeline reactivation.
	for _, kind := range []string{"trim", "lookup"} {
		c := build(t, kind)
		f.apply(c, "")
		if kind == "lookup" {
			f.apply(grant("1", "A"), "")
		}
		f.apply(object{"action": "activate", "plugin_id": c["plugin_id"], "release": c["release"], "expected_revision": "1"}, "")
	}
	f.apply(bind("1", lookup), "")
	before := generation()
	f.apply(object{"action": "disable", "plugin_id": lookup, "expected_revision": "2"}, "")
	state, err := f.repo.Registry(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	pin := state.Plugins[lookup].Release
	activate := func(want string) {
		f.apply(object{"action": "activate", "plugin_id": lookup, "release": pin, "expected_revision": "3"}, want)
	}
	path := filepath.Join(f.root, pin[7:], "processor.wasm")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	raw[len(raw)-1] ^= 1
	if err = os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	activate("DEPENDENCY_BLOCKED")
	raw[len(raw)-1] ^= 1
	if err = os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	f.apply(grant("2"), "")
	activate("FORBIDDEN")
	f.apply(grant("3", "B"), "")
	activate("")
	if after := generation(); before == "" || after == "" || before == after {
		t.Fatal("stale generation")
	}
	if _, err = f.invoke("all", f.id(), "A", "0", "private"); fault.Public(err).Code != "FORBIDDEN" {
		t.Fatal("old grant survived", err)
	}
	f.assertFacts(0, 0)
	if _, err = f.invoke("all", f.id(), "B", "0", "new"); err != nil {
		t.Fatal("current grant", err)
	}
	f.assertFacts(1, 1)
}
