//go:build windows

package local

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

func normalizePlatformPath(path string) (string, error) {
	// Resolve canonical spelling through a handle, including drive/junction
	// aliases. F1 supports case-insensitive local Windows filesystems only.
	probe := path
	missing := false
	if _, err := os.Stat(path); os.IsNotExist(err) {
		probe, missing = filepath.Dir(path), true
	}
	name, err := windows.UTF16PtrFromString(probe)
	if err != nil {
		return "", err
	}
	handle, err := windows.CreateFile(name, windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(handle)
	buf := make([]uint16, 32768)
	n, err := windows.GetFinalPathNameByHandle(handle, &buf[0], uint32(len(buf)), 0)
	if err != nil || n >= uint32(len(buf)) {
		return "", errors.New("cannot resolve canonical Windows storage path")
	}
	canonical := windows.UTF16ToString(buf[:n])
	if strings.HasPrefix(canonical, `\\?\UNC\`) {
		return "", errors.New("network database paths are unsupported")
	}
	canonical = strings.TrimPrefix(canonical, `\\?\`)
	if strings.HasPrefix(canonical, `\\`) {
		return "", errors.New("network database paths are unsupported")
	}
	if missing {
		canonical = filepath.Join(canonical, filepath.Base(path))
	}
	return strings.ToLower(canonical), nil
}

func checkDatabaseFile(path string, _ os.FileInfo) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(windows.Handle(file.Fd()), &info); err != nil {
		return err
	}
	if info.NumberOfLinks != 1 {
		return errors.New("hard-linked database files are unsupported")
	}
	return nil
}

func acquireFile(path string) (*os.File, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, err
	}
	sd, err := windows.SecurityDescriptorFromString(fmt.Sprintf("D:P(A;;GA;;;%s)(A;;GA;;;SY)", user.User.Sid.String()))
	if err != nil {
		return nil, err
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	// No delete sharing: replacing a held lock cannot create a second slot.
	handle, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE,
		&windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: sd},
		windows.OPEN_ALWAYS, windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(handle), path)
	fail := func(err error) (*os.File, error) { _ = file.Close(); return nil, err }
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &info); err != nil {
		return fail(err)
	}
	if info.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DIRECTORY) != 0 || info.NumberOfLinks != 1 {
		return fail(errors.New("instance lock must be a regular file with one link"))
	}
	if err := windows.LockFileEx(handle, windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &windows.Overlapped{}); err != nil {
		if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
			return fail(ErrLocked)
		}
		return fail(err)
	}
	return file, nil
}

func endpoint(database string) string {
	digest := sha256.Sum256([]byte(database))
	return fmt.Sprintf(`\\.\pipe\fons-%x`, digest[:16])
}

func listen(database string) (net.Listener, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, err
	}
	listener, err := winio.ListenPipe(endpoint(database), &winio.PipeConfig{
		SecurityDescriptor: fmt.Sprintf("D:P(A;;GA;;;%s)(A;;GA;;;SY)", user.User.Sid.String()),
		InputBufferSize:    4096, OutputBufferSize: 4096,
	})
	if err != nil {
		return nil, err
	}
	// go-winio v0.6.2 sets FILE_PIPE_REJECT_REMOTE_CLIENTS.
	return authenticatedListener{listener}, nil
}

func dial(ctx context.Context, database string) (net.Conn, error) {
	conn, err := winio.DialPipeContext(ctx, endpoint(database))
	if err != nil {
		return nil, err
	}
	if err := checkPeer(conn, true); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return conn, nil
}

func checkPeer(conn net.Conn, server bool) error {
	file, ok := conn.(interface{ Fd() uintptr })
	if !ok {
		return errors.New("management pipe has no operating-system handle")
	}
	var pid uint32
	var err error
	if server {
		err = windows.GetNamedPipeServerProcessId(windows.Handle(file.Fd()), &pid)
	} else {
		err = windows.GetNamedPipeClientProcessId(windows.Handle(file.Fd()), &pid)
	}
	if err != nil {
		return err
	}
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(process)
	var token windows.Token
	if err := windows.OpenProcessToken(process, windows.TOKEN_QUERY, &token); err != nil {
		return err
	}
	defer token.Close()
	peer, err := token.GetTokenUser()
	if err != nil {
		return err
	}
	current, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	if !peer.User.Sid.Equals(current.User.Sid) && !peer.User.Sid.IsWellKnown(windows.WinLocalSystemSid) {
		return errors.New("management peer has a different operating-system identity")
	}
	return nil
}

func publish(staging, final string) error {
	from, err := windows.UTF16PtrFromString(staging)
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(final)
	if err != nil {
		return err
	}
	// No REPLACE_EXISTING: a concurrent publisher cannot overwrite the winner.
	// Native Windows interruption/storage qualification remains unverified.
	return windows.MoveFileEx(from, to, windows.MOVEFILE_WRITE_THROUGH)
}
