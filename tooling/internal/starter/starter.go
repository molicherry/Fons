// Package starter materializes independent sources. Its inputs are embedded in
// the developer CLI and are absent from applications and the installer.
package starter

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"fons.dev/fons/tools/internal/format"
)

//go:embed files
var files embed.FS

//go:embed proxy.json
var proxyLock []byte

func VerifyKit(share string) error {
	var modules map[string]string
	if err := json.Unmarshal(proxyLock, &modules); err != nil {
		return err
	}
	sources := ui()
	for path, digest := range modules {
		sources["proxy/"+path] = digest
	}
	for path, pin := range sources {
		actual, err := format.FileHash(filepath.Join(share, path), 80<<20)
		if err != nil || actual != pin {
			return fmt.Errorf("missing or changed kit input %s", path)
		}
	}
	return nil
}

func template(name string) []byte {
	b, err := files.ReadFile("files/" + name + ".tmpl")
	if err != nil {
		panic(err)
	}
	return b
}

func Locks(p format.Project) (mod, sum []byte) {
	if p.Template == "plugin" {
		return []byte("module " + p.Module + "\n\ngo 1.26.0\n"), nil
	}
	return bytes.Replace(template("go.mod"), []byte("MODULE"), []byte(p.Module), 1), template("go.sum")
}

func Generate(p format.Project) error {
	if err := p.Check(); err != nil {
		return err
	}
	dir, err := os.MkdirTemp(".", ".starter-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	mod, sum := Locks(p)
	out := map[string][]byte{
		"go.mod": mod, "fons.json": append(data, '\n'),
		".gitignore":     []byte("/dist/\n/ui/node_modules/\n/ui/dist/\n/.env\n*.db*\n*.log\n"),
		".gitattributes": []byte("* text=auto eol=lf\n"),
	}
	sources := []string{"plugin/main.go", "plugin/main_test.go"}
	if p.Template != "plugin" {
		out["go.sum"] = sum
		sources = []string{"app/main.go", "app/records.go", "app/records_test.go"}
		if p.Template == "minimal" {
			sources = append(sources, "minimal/policy.go")
		} else {
			sources = append(sources, "headless/policy.go")
		}
		if p.Template == "web" {
			sources = append(sources, "web/browser.go")
		} else {
			sources = append(sources, "app/local.go")
		}
	}
	for _, src := range sources {
		body := template(src)
		if src == "web/browser.go" {
			body = []byte(strings.NewReplacer("RUNTIME_PIN", format.Runtime, "EDITOR_PIN", format.Editor).Replace(string(body)))
		}
		out[filepath.Base(src)] = body
	}
	if p.Template == "web" {
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		if err = copyUI(filepath.Join(filepath.Dir(filepath.Dir(exe)), "share"), dir); err != nil {
			return err
		}
	}
	for name, body := range out {
		if err = format.Write(filepath.Join(dir, name), body, 0600); err != nil {
			return err
		}
	}
	if err = format.Publish(dir, p.ID); err != nil {
		return fmt.Errorf("need a new project directory: %w", err)
	}
	return nil
}

func Load() (format.Project, error) {
	var p format.Project
	b, err := format.Read("fons.json", 4096)
	if err != nil {
		return p, err
	}
	if err = format.Canonical(b, &p, true); err != nil {
		return p, fmt.Errorf("invalid fons.json: %w", err)
	}
	if err = p.Check(); err != nil {
		return p, err
	}
	mod, sum := Locks(p)
	for file, locked := range map[string][]byte{"go.mod": mod, "go.sum": sum} {
		data, err := format.Read(file, 64<<10)
		if locked == nil && os.IsNotExist(err) {
			continue
		}
		if err != nil || locked == nil || !bytes.Equal(data, locked) {
			return p, fmt.Errorf("%s differs from the offline lock", file)
		}
	}
	for _, name := range []string{"vendor", "go.work"} {
		if _, err := os.Lstat(name); !os.IsNotExist(err) {
			return p, errors.New("use a standalone project without vendor or go.work")
		}
	}
	return p, nil
}

type integrityEntry struct {
	Size string `json:"size"`
	SHA  string `json:"sha256"`
}

func Processor(p format.Project, wasm []byte) (format.Payload, error) {
	if len(wasm) > 8<<20 || !bytes.HasPrefix(wasm, []byte("\x00asm\x01\x00\x00\x00")) {
		return nil, errors.New("invalid wasm binary")
	}
	manifest := map[string]any{
		"schema": "fons.plugin/v1", "id": p.ID, "version": fmt.Sprintf("1.0.%d", p.Revision-1), "kinds": []string{"processor-wasm"},
		"requires": map[string]any{"host_api": map[string]string{"min": "1.0.0", "max_exclusive": "2.0.0"}, "processor_abi": p.SDK},
		"contributions": []any{map[string]any{"id": "normalize", "kind": "processor-wasm",
			"contract": map[string]string{"id": "example.transform.normalize", "version": "1.0.0"},
			"entry":    "processor.wasm", "input_schema": "contracts/input.schema.json", "output_schema": "contracts/output.schema.json"}},
	}
	b, err := json.Marshal(manifest)
	if err != nil {
		return nil, err
	}
	schema := template("text.schema.json")
	files := format.Payload{"plugin/processor.wasm": wasm, "plugin/plugin.json": b, "plugin/contracts/input.schema.json": schema, "plugin/contracts/output.schema.json": schema}
	pins := map[string]integrityEntry{}
	for path, body := range files {
		pins[strings.TrimPrefix(path, "plugin/")] = integrityEntry{strconv.Itoa(len(body)), format.Hash(body)}
	}
	data, err := json.Marshal(map[string]any{"schema": "fons.integrity/v1", "files": pins})
	if err != nil {
		return nil, err
	}
	files["plugin/integrity.json"] = data
	return files, nil
}
