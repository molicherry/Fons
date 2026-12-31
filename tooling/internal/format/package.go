package format

import (
	"archive/zip"
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

//go:embed assets.json
var inventory []byte

const (
	MaxArchive   = 64 << 20
	MaxManifest  = 32 << 10
	MaxProgram   = 48 << 20
	ManifestName = "manifest.json"
)

type Entry struct {
	Name string `json:"name"`
	Size int    `json:"size"`
	SHA  string `json:"sha256"`
}

type Manifest struct {
	Schema   string  `json:"schema"`
	Tools    string  `json:"tools"`
	Project  Project `json:"project"`
	Platform string  `json:"os"`
	Arch     string  `json:"arch"`
	Compiler string  `json:"compiler"`
	Mod      string  `json:"mod_sha256"`
	Sum      string  `json:"sum_sha256,omitempty"`
	Entries  []Entry `json:"files"`
}

// Payload consists only of individually selected bytes. Project directories,
// runtime data and environment files never become package inputs.
type Payload map[string][]byte

func (p Project) Assets() map[string]string {
	var pins map[string]string
	if err := json.Unmarshal(inventory, &pins); err != nil {
		panic(err)
	}
	if p.Template != "web" {
		for path := range pins {
			if strings.HasPrefix(path, "web/") {
				delete(pins, path)
			}
		}
	}
	return pins
}

func (m Manifest) Program() string { return m.Project.File(m.Platform) }

func (m Manifest) Check() error {
	if err := m.Project.Check(); err != nil {
		return err
	}
	if m.Schema != "fons.package/v1" || m.Compiler != Go || !Digest.MatchString(m.Mod) {
		return errors.New("unknown package or build contract")
	}
	lock, err := m.sdkLock()
	if err != nil {
		return err
	}
	if m.Mod != Hash(lock.mod) || lock.sum != nil && m.Sum != Hash(lock.sum) {
		return errors.New("project lock mismatch")
	}
	wanted := m.Project.Assets()
	wanted[m.Program()] = ""
	// A recompiled editor may change only these four files. The Web runtime
	// and contribution contract stay pinned. OpenWeb verifies the graph.
	if m.Project.Template == "web" {
		for _, name := range []string{"entry.js", "graph.json", "editor.css", "integrity.json"} {
			wanted["web/editor/"+name] = ""
		}
	}
	if m.Project.Template == "plugin" {
		if m.Platform != "wasip1" || m.Arch != "wasm" || m.Sum != "" {
			return errors.New("invalid processor target")
		}
		for _, name := range []string{"plugin.json", "integrity.json", "contracts/input.schema.json", "contracts/output.schema.json"} {
			wanted["plugin/"+name] = ""
		}
	} else if (m.Platform != "linux" && m.Platform != "windows") || m.Arch != "amd64" || !Digest.MatchString(m.Sum) {
		return errors.New("invalid application target")
	}
	if len(wanted) != len(m.Entries) {
		return errors.New("incomplete package")
	}
	prev, total := "", 0
	for _, v := range m.Entries {
		pin, ok := wanted[v.Name]
		if !ok || v.Name <= prev || v.Size < 1 || v.Size > MaxProgram || !Digest.MatchString(v.SHA) || pin != "" && pin != v.SHA {
			return fmt.Errorf("unexpected contents for %q", v.Name)
		}
		prev = v.Name
		total += v.Size
	}
	if total > MaxArchive {
		return errors.New("package expanded size limit")
	}
	return nil
}

func (m Manifest) Entry(name string) Entry {
	for _, e := range m.Entries {
		if e.Name == name {
			return e
		}
	}
	return Entry{}
}

func (m Manifest) Bytes() []byte { b, _ := json.Marshal(m); return b }

func (m *Manifest) Seal(files Payload) error {
	m.Entries = nil
	for n, b := range files {
		m.Entries = append(m.Entries, Entry{n, len(b), Hash(b)})
	}
	slices.SortFunc(m.Entries, func(a, b Entry) int { return strings.Compare(a.Name, b.Name) })
	return m.Check()
}

func (m Manifest) Encode(files Payload) ([]byte, error) {
	if err := m.Check(); err != nil {
		return nil, err
	}
	var out bytes.Buffer
	z := zip.NewWriter(&out)
	add := func(name string, b []byte) error {
		h := zip.FileHeader{Name: name, Method: zip.Deflate}
		h.SetMode(0o600)
		if name == m.Program() && m.Platform == "linux" {
			h.SetMode(0o700)
		}
		w, err := z.CreateHeader(&h)
		if err != nil {
			return err
		}
		_, err = w.Write(b)
		return err
	}
	if err := add(ManifestName, m.Bytes()); err != nil {
		return nil, err
	}
	for _, e := range m.Entries {
		if len(files[e.Name]) != e.Size || Hash(files[e.Name]) != e.SHA {
			return nil, errors.New("payload changed")
		}
		if err := add(e.Name, files[e.Name]); err != nil {
			return nil, err
		}
	}
	if err := z.Close(); err != nil {
		return nil, err
	}
	if out.Len() > MaxArchive {
		return nil, errors.New("package size limit")
	}
	return out.Bytes(), nil
}

func entry(f *zip.File, name string, max int) ([]byte, error) {
	if f.Name != name || !f.Mode().IsRegular() || f.Method != zip.Deflate || f.UncompressedSize64 > uint64(max) {
		return nil, errors.New("unexpected ZIP member")
	}
	r, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	b, err := io.ReadAll(io.LimitReader(r, int64(max)+1))
	if err != nil || len(b) > max || uint64(len(b)) != f.UncompressedSize64 {
		return nil, errors.New("corrupt ZIP member")
	}
	return b, nil
}

// Decode checks the independent digest before interpreting any file names.
func Decode(raw []byte, expected string) (Manifest, Payload, error) {
	var m Manifest
	if len(raw) > MaxArchive || !Digest.MatchString(expected) || Hash(raw) != expected {
		return m, nil, errors.New("untrusted package digest")
	}
	z, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil || len(z.File) < 2 || len(z.File) > 128 {
		return m, nil, errors.New("invalid application package")
	}
	b, err := entry(z.File[0], ManifestName, MaxManifest)
	if err != nil {
		return m, nil, err
	}
	if err = Canonical(b, &m, false); err != nil {
		return m, nil, err
	}
	if err = m.Check(); err != nil {
		return m, nil, err
	}
	if len(m.Entries)+1 != len(z.File) {
		return m, nil, errors.New("unexpected ZIP inventory")
	}
	files := Payload{}
	for i, e := range m.Entries {
		b, err = entry(z.File[i+1], e.Name, e.Size)
		if err != nil || len(b) != e.Size || Hash(b) != e.SHA {
			return m, nil, fmt.Errorf("package mismatch for %s", e.Name)
		}
		files[e.Name] = b
	}
	if m.Project.Template != "plugin" {
		if err := m.Inspect(files[m.Program()]); err != nil {
			return m, nil, err
		}
	}
	return m, files, nil
}

// Expand writes only the fixed, validated inventory under an empty private directory.
func (m Manifest) Expand(dir string, files Payload) error {
	if err := m.Check(); err != nil {
		return err
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		return err
	}
	if err := Write(filepath.Join(dir, ManifestName), m.Bytes(), 0600); err != nil {
		return err
	}
	for _, e := range m.Entries {
		b := files[e.Name]
		if len(b) != e.Size || Hash(b) != e.SHA {
			return errors.New("payload mismatch")
		}
		dest := filepath.Join(dir, e.Name)
		if err := os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
			return err
		}
		mode := os.FileMode(0600)
		if e.Name == m.Program() && m.Platform != "wasip1" {
			mode = 0700
		}
		if err := Write(dest, b, mode); err != nil {
			return err
		}
	}
	return nil
}
