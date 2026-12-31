package format

import (
	"bytes"
	"debug/buildinfo"
	_ "embed"
	"errors"
	"fmt"
	"strings"
)

//go:embed go.mod.tmpl
var goMod []byte

//go:embed go.sum.tmpl
var goSum []byte

// Each archive must identify one complete lock. Never merge dependency
// sets across versions, including when verifying a retained rollback slot.
type sdkLock struct {
	mod, sum          []byte
	version, checksum string
}

func (p Project) originalLock() sdkLock {
	mod, sum := p.Locks()
	return sdkLock{mod, sum, Version, Sum}
}

func (p Project) Locks() (mod, sum []byte) {
	if p.Template == "plugin" {
		return []byte("module " + p.Module + "\n\ngo 1.26.0\n"), nil
	}
	return bytes.Replace(goMod, []byte("MODULE"), []byte(p.Module), 1), bytes.Clone(goSum)
}

// Inspect verifies the actual program in addition to its package metadata.
// This is a consistency check on trusted code, not publisher authentication.
func (m Manifest) Inspect(program []byte) error {
	lock, err := m.sdkLock()
	if err != nil {
		return err
	}
	p := m.Project
	info, err := buildinfo.Read(bytes.NewReader(program))
	if err != nil || info.GoVersion != Go || info.Main.Path != p.Module || info.Path != p.Module || info.Main.Replace != nil {
		return errors.New("unexpected Go program identity")
	}
	settings := map[string]string{}
	for _, v := range info.Settings {
		settings[v.Key] = v.Value
	}
	tag := ""
	if p.Template == "web" {
		tag = "fons_web"
	}
	if settings["GOOS"] != m.Platform || settings["GOARCH"] != "amd64" || settings["CGO_ENABLED"] != "0" ||
		settings["GOAMD64"] != "v1" || settings["-tags"] != tag || settings["-trimpath"] != "true" || settings["-buildmode"] != "exe" {
		return errors.New("unexpected build settings")
	}
	versions := map[string]string{}
	for line := range strings.Lines(string(lock.mod)) {
		values := strings.Fields(strings.TrimPrefix(line, "require "))
		if len(values) > 1 && strings.HasPrefix(values[1], "v") {
			versions[values[0]] = values[1]
		}
	}
	sums := map[string]string{}
	for line := range strings.Lines(string(lock.sum)) {
		fields := strings.Fields(line)
		if len(fields) == 3 {
			sums[fields[0]+" "+fields[1]] = fields[2]
		}
	}
	sdk, sqlite := false, false
	for _, dep := range info.Deps {
		pair := dep.Path + " " + dep.Version
		if dep.Replace != nil || dep.Sum == "" || versions[dep.Path] != dep.Version || sums[pair] != dep.Sum || dep.Path == "github.com/tetratelabs/wazero" ||
			p.Template != "web" && strings.HasPrefix(dep.Path, "github.com/tdewolff/") {
			return fmt.Errorf("dependency outside starter lock: %s", dep.Path)
		}
		if dep.Path == Module {
			sdk = dep.Version == lock.version && dep.Sum == lock.checksum
		}
		if dep.Path == "modernc.org/sqlite" {
			sqlite = true
		}
	}
	if !sdk || !sqlite {
		return errors.New("application must link the pinned public SDK and SQLite driver")
	}
	return nil
}
