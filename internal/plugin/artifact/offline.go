//go:build fons_recovery && fons_data && fons_web && (linux || windows)

package artifact

import (
	"io"
	"os"
	"path/filepath"
	"slices"
)

// NewPrivateSet reserves a new offline name without adopting a partial
// directory. The marker that makes it usable is always published last.
func NewPrivateSet(path string) error {
	if err := createPrivateDir(path); err != nil {
		return err
	}
	if err := privateDir(path); err != nil {
		return err
	}
	return syncDirectory(filepath.Dir(path))
}

// OfflineFile uses the same local-file rules as the asset loader, including
// single-link files and refusal of Windows reparse points and alternate streams.
func OfflineFile(root, name string, limit int64) ([]byte, error) {
	if !filepath.IsLocal(name) || filepath.Base(name) != name {
		return nil, badIntegrity()
	}
	dir, err := openFlatDir(root)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	f, err := openFlatFile(dir, name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.Size() <= 0 || st.Size() > limit {
		return nil, badIntegrity()
	}
	data := make([]byte, int(st.Size()))
	if _, err = io.ReadFull(f, data); err != nil {
		return nil, err
	}
	if n, e := f.Read(make([]byte, 1)); n != 0 || e != io.EOF {
		return nil, badIntegrity()
	}
	return data, nil
}

func CheckSet(path string, names []string) error {
	if err := privateDir(path); err != nil {
		return err
	}
	d, err := openFlatDir(path)
	if err != nil {
		return err
	}
	defer d.Close()
	found, err := d.Readdirnames(len(names) + 1)
	if err != nil && err != io.EOF {
		return err
	}
	want := slices.Clone(names)
	slices.Sort(want)
	slices.Sort(found)
	if !slices.Equal(found, want) {
		return badIntegrity()
	}
	return nil
}

// A regular workspace root may inherit a restricted parent ACL. Reject
// symlinks and junctions, without changing the source's permissions.
func CheckRoot(path string) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return badIntegrity()
	}
	if d, err := os.Lstat(path); err != nil || !d.IsDir() {
		return badIntegrity()
	}
	d, err := openFlatDir(path)
	if err != nil {
		return err
	}
	return d.Close()
}
