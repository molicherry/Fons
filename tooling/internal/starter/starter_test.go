package starter

import (
	"bytes"
	"go/format"
	"io/fs"
	"os"
	"strings"
	"testing"

	product "fons.dev/fons/tools/internal/format"
)

func TestGeneratedGoFormatted(t *testing.T) {
	err := fs.WalkDir(files, "files", func(path string, d fs.DirEntry, err error) error {
		if err != nil || !strings.HasSuffix(path, ".go.tmpl") {
			return err
		}
		b, err := files.ReadFile(path)
		if err != nil {
			return err
		}
		formatted, err := format.Source(b)
		if err != nil {
			return err
		}
		if !bytes.Equal(b, formatted) {
			t.Errorf("gofmt %s", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestModuleAndLock(t *testing.T) {
	t.Chdir(t.TempDir())
	p := product.Project{Schema: product.ProjectSchema, ID: "sender", Module: "example.net/sender", Template: "headless", Revision: 1, SDK: product.SDK}
	if err := Generate(p); err != nil {
		t.Fatal(err)
	}
	if Generate(p) == nil {
		t.Fatal("overwrite")
	}
	t.Chdir("sender")
	got, err := Load()
	if err != nil || p != got {
		t.Fatal(got, err)
	}
	mod, sum := got.Locks()
	if bytes.Contains(mod, []byte("replace ")) || !bytes.Contains(sum, []byte(product.Module+" "+product.Version+" "+product.Sum+"\n")) {
		t.Fatal("SDK lock")
	}
	if err = os.WriteFile("go.sum", append(sum, '\n'), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = Load(); err == nil {
		t.Fatal("ignored go.sum drift")
	}
}
