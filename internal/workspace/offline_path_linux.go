//go:build fons_recovery && fons_data && fons_web && linux

package workspace

import (
	"os"
	"syscall"

	rec "fons.dev/fons/internal/recovery"
)

// Opening and closing an unrelated descriptor can release POSIX file
// locks held by SQLite in this process. Inspect the path without an open.
func recoveryDatabaseInfo(path string) (os.FileInfo, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.Mode().IsRegular() || st.Nlink != 1 {
		return nil, rec.Invalid("sqlite-path")
	}
	return info, nil
}
