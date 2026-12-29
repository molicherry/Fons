package format

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProject(t *testing.T) {
	p := Project{ProjectSchema, "ledger", "example.org/ledger", "headless", 1, SDK}
	if err := p.Check(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "..", "..\\x", "test.", "test/ok", "a-", "con", "lpt1", "prn", "NUL", "0a", "dev:ads", "app ", "a\n", strings.Repeat("a", 49)} {
		if Name(bad) {
			t.Errorf("accepted %q", bad)
		}
	}
	for _, bad := range []string{"fons.dev/fons", "fons.dev/fons/internal/app", "example.org", "a/b", "example.org/test/../other", "a.org/com9", "a.org//other"} {
		p.Module = bad
		if p.Check() == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestCanonical(t *testing.T) {
	var v struct {
		ID string `json:"id"`
	}
	for _, b := range []string{`{"id":"a","id":"b"}`, `{"id":"b","more":0}`, `{"ID":"b"}`, `{"id":"b"}null`, `{"id":"\u0062"}`} {
		if Canonical([]byte(b), &v, true) == nil {
			t.Errorf("accepted %q", b)
		}
	}
	if err := Canonical([]byte(" { \"id\" : \"b\" }\n"), &v, true); err != nil {
		t.Fatal(err)
	}
	if Canonical([]byte(" { \"id\" : \"b\" }\n"), &v, false) == nil {
		t.Fatal("noncanonical disk record")
	}
}

func TestManifestIsAllowlisted(t *testing.T) {
	p := Project{ProjectSchema, "inbox", "example.org/inbox", "minimal", 1, SDK}
	m := Manifest{Schema: "fons.package/v1", Tools: Candidate, Project: p, Platform: "linux", Arch: "amd64", Compiler: Go, Mod: Hash(nil), Sum: Hash(nil)}
	mod, sum := p.Locks()
	m.Mod, m.Sum = Hash(mod), Hash(sum)
	if m.Check() == nil {
		t.Fatal("incomplete package")
	}
	data, _ := json.Marshal(m)
	if _, _, err := Decode(data, Hash(data)); err == nil {
		t.Fatal("plain JSON is not a package")
	}
	for name := range p.Assets() {
		if !strings.HasPrefix(name, "notices/") {
			t.Fatal("non-Web starter acquired UI")
		}
	}
}

func TestNoOverwrite(t *testing.T) {
	dir := t.TempDir()
	from, to := filepath.Join(dir, "stage"), filepath.Join(dir, "destination")
	if err := os.Mkdir(from, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(to, 0700); err != nil {
		t.Fatal(err)
	}
	if Publish(from, to) == nil {
		t.Fatal("overwrote an empty directory")
	}
	if err := Publish(from, filepath.Join(dir, "new")); err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(dir, "new", "file")
	if err := Write(f, []byte("first"), 0600); err != nil {
		t.Fatal(err)
	}
	if Write(f, []byte("second"), 0600) == nil {
		t.Fatal("overwrote file")
	}
	if _, err := Read(f, 4); err == nil {
		t.Fatal("unbounded metadata")
	}
}
