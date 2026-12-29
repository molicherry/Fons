package install

import (
	"errors"
	"os"
	"path/filepath"
	"slices"

	"fons.dev/fons/tools/internal/format"
)

func (m *manager) pending() (bool, error) {
	for _, v := range m.state.Slots[:m.state.Removed] {
		if err := checkSlot(m.root, v.ID); err != nil {
			return false, err
		}
		if _, err := os.Lstat(codeDir(m.root, v.ID)); err == nil {
			return true, nil
		} else if !os.IsNotExist(err) {
			return false, err
		}
	}
	return false, nil
}

func exists(path string) bool { _, err := os.Lstat(path); return !os.IsNotExist(err) }

func (m *manager) uninstall(digest string) error {
	s := &m.state
	// Refuse a busy retained copy as well as a running selection.
	for i, v := range s.Slots {
		if err := checkSlot(m.root, v.ID); err != nil {
			return err
		}
		code := codeDir(m.root, v.ID)
		if i < s.Removed && !exists(code) {
			continue
		}
		if i != len(s.Slots)-1 {
			hold, err := storageLock(m.root, v.ID)
			if err != nil {
				return err
			}
			defer hold.Close()
		}
		if err := owned(code, true); err != nil {
			return err
		}
		if i < s.Removed && !exists(filepath.Join(code, format.ManifestName)) {
			entries, err := os.ReadDir(code)
			if err != nil || len(entries) != 0 {
				return errors.New("unknown remaining files")
			}
			continue
		}
		if _, err := verifyCode(code, v.Release, i < s.Removed, false); err != nil {
			return err
		}
	}
	if s.installed() {
		s.current().Sealed = digest
		s.Removed = len(s.Slots)
		s.Selection = id()
		if err := m.commit(*s); err != nil {
			return err
		}
	}
	// The tombstone is durable before any program file disappears. Keep
	// manifests until the last managed entry has been removed.
	for _, v := range s.Slots {
		dir := codeDir(m.root, v.ID)
		if !exists(dir) {
			continue
		}
		manifest := filepath.Join(dir, format.ManifestName)
		if exists(manifest) {
			p, err := verifyCode(dir, v.Release, true, false)
			if err != nil {
				return err
			}
			var paths []string
			for name := range codeInventory(p.manifest) {
				if name != format.ManifestName {
					paths = append(paths, name)
				}
			}
			slices.Sort(paths)
			slices.Reverse(paths)
			for _, name := range paths {
				if err := os.Remove(filepath.Join(dir, name)); err != nil && !os.IsNotExist(err) {
					return err
				}
				if err := m.checkpoint("removing"); err != nil {
					return err
				}
			}
			if err := syncDirectory(dir); err != nil {
				return err
			}
			if err := os.Remove(manifest); err != nil {
				return err
			}
		}
		if err := os.Remove(dir); err != nil {
			return err
		}
		if err := syncDirectory(filepath.Dir(dir)); err != nil {
			return err
		}
	}
	return nil
}
