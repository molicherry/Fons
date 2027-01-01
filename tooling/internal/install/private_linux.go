package install

import (
	"errors"
	"os"
	"os/exec"
	"syscall"

	"golang.org/x/sys/unix"

	"fons.dev/fons/tools/internal/format"
)

func PrivateMode()                       { unix.Umask(0077) }
func createPrivateDir(path string) error { return os.Mkdir(path, 0700) }
func privateDir(path string) error       { return owned(path, true) }

func owned(path string, dir bool) error {
	s, err := os.Lstat(path)
	if err != nil {
		return err
	}
	st, ok := s.Sys().(*syscall.Stat_t)
	if !ok || st.Uid != uint32(os.Geteuid()) || s.Mode().Perm()&0077 != 0 ||
		dir && !s.IsDir() || !dir && (!s.Mode().IsRegular() || st.Nlink != 1) {
		return errors.New("expected a private owned directory or single-link file")
	}
	return nil
}

func lock(path string, create bool) (*os.File, error) {
	flags := unix.O_RDWR | unix.O_NOFOLLOW | unix.O_CLOEXEC | unix.O_NONBLOCK
	if create {
		flags |= unix.O_CREAT | unix.O_EXCL
	}
	fd, err := unix.Open(path, flags, 0600)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), path)
	if err = unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		f.Close()
		return nil, errors.New("busy storage or maintenance lock")
	}
	s, e := f.Stat()
	t, e2 := os.Lstat(path)
	if e != nil || e2 != nil || !os.SameFile(s, t) || owned(path, false) != nil {
		f.Close()
		return nil, errors.New("unsafe lock")
	}
	return f, nil
}

func inherit(cmd *exec.Cmd, guard *os.File) error {
	// Flock lives on the open file description shared with the child.
	cmd.ExtraFiles = []*os.File{guard}
	return nil
}

func syncDirectory(path string) error {
	d, err := os.Open(path)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

func replace(from, to string) error { return os.Rename(from, to) }

func stageInfo(path string) (os.FileInfo, error) { return os.Lstat(path) }

func (m *manager) publishFresh(staged os.FileInfo, final string) error {
	if !sameStage(m.root, staged) {
		return errors.New("invalid installation stage")
	}
	return format.Publish(m.root, final)
}
