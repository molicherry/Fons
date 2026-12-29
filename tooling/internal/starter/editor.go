package starter

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"fons.dev/fons/tools/internal/format"
)

//go:embed frontend.json
var uiLock []byte

func ui() map[string]string {
	var pins map[string]string
	if err := json.Unmarshal(uiLock, &pins); err != nil {
		panic(err)
	}
	return pins
}

func copyUI(share, dir string) error {
	for name, expected := range ui() {
		data, err := format.Read(filepath.Join(share, name), 1<<20)
		if err != nil || format.Hash(data) != expected {
			return fmt.Errorf("invalid kit source %s", name)
		}
		dest := filepath.Join(dir, name)
		if err = os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
			return err
		}
		if err = format.Write(dest, data, 0600); err != nil {
			return err
		}
	}
	return nil
}

func CheckUI() (bool, error) {
	changed := false
	for name, pin := range ui() {
		actual, err := format.FileHash(name, 1<<20)
		if err != nil {
			return false, err
		}
		if actual == pin {
			continue
		}
		if name != "ui/index.tsx" && name != "ui/editor.css" {
			return false, fmt.Errorf("changed Web lock %s", name)
		}
		changed = true
	}
	if changed {
		if _, err := exec.LookPath("node"); err != nil {
			return false, errors.New("edited UI needs Node 24")
		}
		for _, name := range []string{"typescript/bin/tsc", "@fons/web/build.mjs", "esbuild/package.json"} {
			if _, err := os.Stat(filepath.Join("ui/node_modules", name)); err != nil {
				return false, errors.New("edited UI needs npm ci --prefix ui --ignore-scripts")
			}
		}
	}
	return changed, nil
}

// Editor invokes only local build tools and never follows a path from pin.json.
func Editor(temp string, env []string, files format.Payload) error {
	changed, err := CheckUI()
	if err != nil || !changed {
		return err
	}
	dest := filepath.Join(temp, "editor")
	for _, args := range [][]string{{"node_modules/typescript/bin/tsc", "--noEmit"}, {"build.mjs", dest}} {
		cmd := exec.Command("node", args...)
		cmd.Dir, cmd.Env, cmd.Stderr = "ui", env, os.Stderr
		if err := cmd.Run(); err != nil {
			return err
		}
	}
	data, err := format.Read(filepath.Join(dest, "pin.json"), 8192)
	if err != nil {
		return err
	}
	var pin struct{ Release string }
	if json.Unmarshal(data, &pin) != nil || !strings.HasPrefix(pin.Release, "sha256:") || !format.Digest.MatchString(pin.Release[7:]) {
		return errors.New("bad editor build pin")
	}
	root := filepath.Join(dest, pin.Release[7:])
	index, err := format.Read(filepath.Join(root, "integrity.json"), 8192)
	if err != nil || format.Hash(index) != pin.Release[7:] {
		return errors.New("editor index mismatch")
	}
	var table struct {
		Schema string
		Files  map[string]integrityEntry
	}
	if json.Unmarshal(index, &table) != nil || table.Schema != "fons.integrity/v1" || len(table.Files) != 4 {
		return errors.New("editor file inventory")
	}
	for _, name := range []string{"entry.js", "editor.css", "graph.json", "plugin.json"} {
		b, err := format.Read(filepath.Join(root, name), 2<<20)
		if err != nil || table.Files[name] != (integrityEntry{strconv.Itoa(len(b)), format.Hash(b)}) {
			return errors.New("editor build mismatch")
		}
		files["web/editor/"+name] = b
	}
	files["web/editor/integrity.json"] = index
	return nil
}
