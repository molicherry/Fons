// Package install selects a single immutable program and its private writable
// data generation. Only one root-local rename makes a new selection visible.
package install

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"

	"fons.dev/fons/tools/internal/format"
)

const (
	schema     = "fons.install/v1"
	stateFile  = "state.json"
	configFile = "config.json"
	database   = "app.db"
	limit      = 64
)

var (
	generation = regexp.MustCompile(`^[a-f0-9]{32}$`)
	reference  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	invalid    = errors.New("invalid installation record")
)

type release struct {
	Project  format.Project `json:"project"`
	Package  string         `json:"package_sha256"`
	Manifest string         `json:"manifest_sha256"`
	Program  string         `json:"program_sha256"`
	Editor   string         `json:"editor_sha256,omitempty"`
}

type slot struct {
	ID        string  `json:"id"`
	Action    string  `json:"action"`
	Release   release `json:"release"`
	Web       int64   `json:"web_revision,omitempty"`
	Initial   string  `json:"initial_data_sha256"`
	Sealed    string  `json:"retained_data_sha256,omitempty"`
	Rollback  string  `json:"rollback,omitempty"`
	Source    string  `json:"source,omitempty"`
	Reference string  `json:"reconciliation,omitempty"`
}

type state struct {
	Schema    string `json:"schema"`
	Platform  string `json:"platform"`
	Selection string `json:"selection"`
	Removed   int    `json:"removed_through"`
	Slots     []slot `json:"generations"`
}
type envelope struct {
	State state  `json:"state"`
	SHA   string `json:"sha256"`
}

func id() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func (s state) installed() bool { return len(s.Slots) > s.Removed }
func (s state) current() *slot  { return &s.Slots[len(s.Slots)-1] }
func (s state) find(key string) *slot {
	for i := range s.Slots {
		if s.Slots[i].ID == key {
			return &s.Slots[i]
		}
	}
	return nil
}
func (s state) check() error {
	if s.Schema != schema || s.Platform != runtime.GOOS || !generation.MatchString(s.Selection) ||
		len(s.Slots) == 0 || len(s.Slots) > limit || s.Removed < 0 || s.Removed > len(s.Slots) {
		return invalid
	}
	seen := map[string]slot{}
	for i, v := range s.Slots {
		r := v.Release
		p := r.Project
		if !generation.MatchString(v.ID) || seen[v.ID].ID != "" || p.Check() != nil || p.Template == "plugin" ||
			!format.Digest.MatchString(r.Manifest) || !format.Digest.MatchString(r.Program) || !format.Digest.MatchString(r.Package) ||
			!format.Digest.MatchString(v.Initial) || v.Reference != "" && !reference.MatchString(v.Reference) {
			return invalid
		}
		if p.Template == "web" {
			if v.Web < 1 || v.Web > limit || !format.Digest.MatchString(r.Editor) {
				return invalid
			}
		} else if v.Web != 0 || r.Editor != "" {
			return invalid
		}
		if i == len(s.Slots)-1 && s.installed() {
			if v.Sealed != "" || v.ID != s.Selection {
				return invalid
			}
		} else if !format.Digest.MatchString(v.Sealed) {
			return invalid
		}
		if i == 0 {
			if v.Action != "install" || v.Source != "" || v.Rollback != "" || v.Reference != "" || v.Web > 1 {
				return invalid
			}
		} else {
			prev := s.Slots[i-1]
			old := prev.Release.Project
			if p.ID != old.ID || p.Module != old.Module || p.Template != old.Template || p.SDK != old.SDK {
				return invalid
			}
			if i == s.Removed && v.Action != "reinstall" {
				return invalid
			}
			switch v.Action {
			case "upgrade":
				expectedWeb := prev.Web
				if prev.Release.Editor != r.Editor {
					expectedWeb++
				}
				if v.Web != expectedWeb || prev.Release.Program == r.Program {
					return invalid
				}
				if v.Rollback != prev.ID || v.Source != prev.ID || p.Revision != old.Revision+1 || v.Reference != "" {
					return invalid
				}
			case "rollback":
				src, ok := seen[v.Source]
				if !ok || prev.Rollback != v.Source || src.Release != r || v.Rollback != src.Rollback || v.Web != src.Web ||
					(prev.Sealed != prev.Initial) != (v.Reference != "") {
					return invalid
				}
			case "reinstall":
				if i > s.Removed || r != prev.Release || v.Source != prev.ID || v.Rollback != "" || v.Reference != "" || v.Web != prev.Web {
					return invalid
				}
			default:
				return invalid
			}
		}
		seen[v.ID] = v
	}
	if !s.installed() && seen[s.Selection].ID != "" {
		return invalid
	}
	return nil
}

func (s state) bytes() []byte {
	data, _ := json.Marshal(s)
	b, _ := json.Marshal(envelope{s, format.Hash(data)})
	return b
}
func load(root string) (state, error) {
	name := filepath.Join(root, stateFile)
	if err := owned(name, false); err != nil {
		return state{}, err
	}
	raw, err := format.Read(name, 128<<10)
	if err != nil {
		return state{}, err
	}
	var e envelope
	if format.Canonical(raw, &e, false) != nil || string(e.State.bytes()) != string(raw) {
		return state{}, invalid
	}
	return e.State, e.State.check()
}

func slotDir(root, key string) string { return filepath.Join(root, "slots", key) }
func dataDir(root, key string) string { return filepath.Join(slotDir(root, key), "data") }
func codeDir(root, key string) string { return filepath.Join(slotDir(root, key), "code") }

// Commit reports separately whether rename already happened. A sync error
// after publication must never trigger cleanup of the selected generation.
func (m *manager) commit(s state) error {
	if err := s.check(); err != nil {
		return err
	}
	tmp := filepath.Join(m.root, ".state-"+id())
	if err := format.Write(tmp, s.bytes(), 0600); err != nil {
		return err
	}
	defer os.Remove(tmp)
	if err := m.checkpoint("before-publish"); err != nil {
		return err
	}
	if err := replace(tmp, filepath.Join(m.root, stateFile)); err != nil {
		return fmt.Errorf("publish selection: %w", err)
	}
	m.published = true
	if err := m.checkpoint("after-publish"); err != nil {
		return err
	}
	if err := syncDirectory(m.root); err != nil {
		return fmt.Errorf("selection published, verify status before retry: %w", err)
	}
	return nil
}
