//go:build fons_web && (linux || windows)

package artifact

import (
	"golang.org/x/sys/unix"
	"os"
	"syscall"
)

func openFlatDir(path string) (*os.File, error) {
	fd, e := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if e != nil {
		return nil, badIntegrity()
	}
	return os.NewFile(uintptr(fd), path), nil
}
func openFlatFile(parent *os.File, name string) (*os.File, error) {
	var st unix.Stat_t
	dir := int(parent.Fd())
	if unix.Fstatat(dir, name, &st, unix.AT_SYMLINK_NOFOLLOW) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1 {
		return nil, badIntegrity()
	}
	fd, e := unix.Openat(dir, name, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if e != nil {
		return nil, badIntegrity()
	}
	f := os.NewFile(uintptr(fd), name)
	info, e := f.Stat()
	if e != nil || !info.Mode().IsRegular() || info.Sys().(*syscall.Stat_t).Nlink != 1 {
		f.Close()
		return nil, badIntegrity()
	}
	return f, nil
}
