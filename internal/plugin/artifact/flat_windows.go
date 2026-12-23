//go:build fons_web && (linux || windows)

package artifact

import (
	"os"
	"path/filepath"
)

func openFlatDir(path string) (*os.File, error) { return openEntry(path, true) }
func openFlatFile(parent *os.File, name string) (*os.File, error) {
	return openEntry(filepath.Join(parent.Name(), name), false)
}
