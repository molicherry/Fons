package install

import (
	"errors"
	"os"
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// Root creation sets a protected, inheritable owner/SYSTEM DACL.
func PrivateMode() {}

func owned(path string, dir bool) error {
	f, err := openEntry(path, dir)
	if err != nil {
		return err
	}
	return f.Close()
}

func lock(path string, create bool) (*os.File, error) {
	name, err := localName(path)
	if err != nil {
		return nil, err
	}
	mode := uint32(windows.OPEN_EXISTING)
	if create {
		mode = windows.CREATE_NEW
	}
	// No sharing. A Host already holding its database sidecar conflicts with
	// this open, and an inherited maintenance handle survives parent death.
	h, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, mode,
		windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, errors.Join(errors.New("busy or unavailable lock"), err)
	}
	var info windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(h, &info) != nil || info.NumberOfLinks != 1 ||
		info.FileAttributes&(windows.FILE_ATTRIBUTE_DIRECTORY|windows.FILE_ATTRIBUTE_REPARSE_POINT) != 0 || !defaultStreamOnly(h) {
		windows.CloseHandle(h)
		return nil, errors.New("unsafe lock")
	}
	return os.NewFile(uintptr(h), path), nil
}

func inherit(cmd *exec.Cmd, guard *os.File) error {
	if err := windows.SetHandleInformation(windows.Handle(guard.Fd()), windows.HANDLE_FLAG_INHERIT, windows.HANDLE_FLAG_INHERIT); err != nil {
		return err
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{AdditionalInheritedHandles: []syscall.Handle{syscall.Handle(guard.Fd())}}
	return nil
}

func replace(from, to string) error {
	return moveEntry(from, to, windows.MOVEFILE_REPLACE_EXISTING)
}

func moveEntry(from, to string, flags uint32) error {
	a, err := localName(from)
	if err != nil {
		return err
	}
	b, err := localName(to)
	if err != nil {
		return err
	}
	return windows.MoveFileEx(a, b, windows.MOVEFILE_WRITE_THROUGH|flags)
}
