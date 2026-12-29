//go:build linux && (fons_wasm || fons_web)

package artifact

import (
	"os"
	"syscall"

	"fons.dev/fons/internal/fault"
	"golang.org/x/sys/unix"
)

func syncDirectory(path string) error {
	d, err := os.Open(path)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

func privateDir(path string) error {
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return fault.New("FORBIDDEN", "plugin.private-directory")
	}
	return nil
}

func createPrivateDir(path string) error { return os.Mkdir(path, 0700) }
func publishDirectory(stage, dest string) error {
	return unix.Renameat2(unix.AT_FDCWD, stage, unix.AT_FDCWD, dest, unix.RENAME_NOREPLACE)
}
