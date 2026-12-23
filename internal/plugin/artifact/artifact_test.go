//go:build fons_wasm && (linux || windows)

package artifact_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"fons.dev/fons/examples/headless"
	"fons.dev/fons/internal/plugin/artifact"
	"fons.dev/fons/internal/plugin/wasm"
)

func file(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestLocalArtifactPublication(t *testing.T) {
	profile := headless.ProcessorSpec().Profile
	dir := filepath.Join(t.TempDir(), "source")
	python, goExe := "python3", "go"
	if runtime.GOOS == "windows" {
		python, goExe = "python", "go.exe"
	}
	cmd := exec.Command(python, "../../../scripts/build-processor.py", "lookup", dir)
	cmd.Env = append(cmd.Environ(), "FONS_GO="+filepath.Join(runtime.GOROOT(), "bin", goExe))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v %s", err, out)
	}
	var req map[string]string
	if err = json.Unmarshal(out, &req); err != nil {
		t.Fatal(err)
	}
	id, release := req["plugin_id"], req["release"]
	read := func(r string) (*artifact.Bundle, error) { return artifact.Read(t.Context(), profile, id, r, dir) }
	b, err := read(release)
	if err != nil || !b.Configurable || !b.Queries || b.MayPlan {
		t.Fatalf("invalid local profile: %v", err)
	}
	root := filepath.Join(t.TempDir(), "private")
	if err = b.Publish(t.Context(), profile, root); err != nil {
		t.Fatal(err)
	}
	if err = b.Publish(t.Context(), profile, root); err != nil {
		t.Fatal(err)
	}
	assertInvalid := func(t *testing.T, pin string) {
		t.Helper()
		if _, e := read(pin); e == nil {
			t.Fatal("unsafe bundle accepted")
		}
	}
	t.Run("unapproved pin", func(t *testing.T) { assertInvalid(t, "sha256:"+strings.Repeat("0", 64)) })
	t.Run("unlisted file", func(t *testing.T) {
		p := filepath.Join(dir, "extra")
		if err := os.WriteFile(p, []byte("x"), 0600); err != nil {
			t.Fatal(err)
		}
		defer os.Remove(p)
		assertInvalid(t, release)
	})
	t.Run("case alias", func(t *testing.T) {
		path := filepath.Join(dir, "plugin.json")
		temp := filepath.Join(dir, "case-temp")
		upper := filepath.Join(dir, "PLUGIN.JSON")
		if err := os.Rename(path, temp); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(temp, upper); err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := os.Rename(upper, temp); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(temp, path); err != nil {
				t.Fatal(err)
			}
		}()
		assertInvalid(t, release)
	})
	path := filepath.Join(dir, "processor.wasm")
	for _, kind := range []string{"symlink", "hardlink", "oversized"} {
		t.Run(kind, func(t *testing.T) {
			other := filepath.Join(t.TempDir(), "original")
			if err := os.Rename(path, other); err != nil {
				t.Fatal(err)
			}
			defer os.Rename(other, path)
			var e error
			switch kind {
			case "hardlink":
				e = os.Link(other, path)
			case "symlink":
				e = os.Symlink(other, path)
			case "oversized":
				if e = os.WriteFile(path, nil, 0600); e == nil {
					e = os.Truncate(path, wasm.MaxModuleBytes+1)
				}
			}
			if e != nil {
				t.Fatal(e)
			}
			defer os.Remove(path)
			assertInvalid(t, release)
		})
	}
	t.Run("pin covers unmodified integrity bytes", func(t *testing.T) {
		p := filepath.Join(dir, "integrity.json")
		original := file(t, p)
		defer os.WriteFile(p, original, 0600)
		data := append(original, '\n')
		if err := os.WriteFile(p, data, 0600); err != nil {
			t.Fatal(err)
		}
		assertInvalid(t, release)
		if _, err := read(fmt.Sprintf("sha256:%x", sha256.Sum256(data))); err != nil {
			t.Fatal(err)
		}
	})
	for _, tc := range []struct{ name, old, new string }{
		{"parent path", "processor.wasm", "../processor.wasm"},
		{"unsupported ABI", "processor/v1", "processor/v9"},
		{"unknown field", `"schema":`, `"grant":true,"schema":`},
		{"duplicate key", `"schema":`, `"schema":"x","schema":`},
		{"unregistered query", "example.transform.get", "example.transform.put"},
		{"wrong kind", "processor-wasm", "native-go"},
		{"incompatible host", `"2.0.0"`, `"1.0.0"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Recompute the operator pin to reach semantic validation.
			p := filepath.Join(dir, "plugin.json")
			list := filepath.Join(dir, "integrity.json")
			original, integrity := file(t, p), file(t, list)
			defer os.WriteFile(p, original, 0600)
			defer os.WriteFile(list, integrity, 0600)
			data := bytes.Replace(original, []byte(tc.old), []byte(tc.new), 1)
			if bytes.Equal(data, original) {
				t.Fatal("invalid test substitution")
			}
			var v map[string]any
			if err := json.Unmarshal(integrity, &v); err != nil {
				t.Fatal(err)
			}
			v["files"].(map[string]any)["plugin.json"] = map[string]string{"size": fmt.Sprint(len(data)), "sha256": fmt.Sprintf("%x", sha256.Sum256(data))}
			updated, _ := json.Marshal(v)
			if err := os.WriteFile(list, updated, 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, data, 0600); err != nil {
				t.Fatal(err)
			}
			assertInvalid(t, fmt.Sprintf("sha256:%x", sha256.Sum256(updated)))
		})
	}
	if err = os.WriteFile(path, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	assertInvalid(t, release)
	stored, err := artifact.Load(t.Context(), profile, root, id, release)
	if err != nil || !bytes.Equal(b.Module, stored.Module) {
		t.Fatalf("source mutated installed bytes: %v", err)
	}
	if err = os.WriteFile(filepath.Join(root, release[7:], "processor.wasm"), []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = artifact.Load(t.Context(), profile, root, id, release); err == nil {
		t.Fatal("tampering ignored")
	}
	if err = b.Publish(t.Context(), profile, root); err == nil {
		t.Fatal("silently overwrote immutable object")
	}
}
