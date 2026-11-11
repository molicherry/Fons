//go:build linux

package local

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"
)

func normalizePlatformPath(path string) (string, error) { return path, nil }

func checkDatabaseFile(_ string, info os.FileInfo) error {
	if stat, ok := info.Sys().(*syscall.Stat_t); !ok || stat.Nlink != 1 {
		return errors.New("hard-linked database files are unsupported")
	}
	return nil
}

func acquireFile(path string) (*os.File, error) {
	fd, err := unix.Open(path, unix.O_CREAT|unix.O_RDWR|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open instance lock: %w", err)
	}
	file := os.NewFile(uintptr(fd), path)
	fail := func(err error) (*os.File, error) { _ = file.Close(); return nil, err }
	var stat unix.Stat_t
	if err := unix.Fstat(fd, &stat); err != nil {
		return fail(err)
	}
	if stat.Mode&unix.S_IFMT != unix.S_IFREG || stat.Nlink != 1 || stat.Uid != uint32(os.Geteuid()) || stat.Mode&0o077 != 0 {
		return fail(errors.New("instance lock must be a private, owned regular file with one link"))
	}
	if err := unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		if errors.Is(err, unix.EWOULDBLOCK) || errors.Is(err, unix.EAGAIN) {
			return fail(ErrLocked)
		}
		return fail(err)
	}
	// Refuse a sidecar replaced between open and lock acquisition.
	opened, err := file.Stat()
	if err != nil {
		return fail(err)
	}
	current, err := os.Lstat(path)
	if err != nil || !os.SameFile(opened, current) {
		return fail(errors.New("instance lock path changed during acquisition"))
	}
	return file, nil
}

func endpoint(database string) string {
	digest := sha256.Sum256([]byte(database))
	return filepath.Join(filepath.Dir(database), fmt.Sprintf(".fons-%x", digest[:8]), "control.sock")
}

func privateDirectory(path string) error {
	if err := os.Mkdir(path, 0o700); err != nil && !os.IsExist(err) {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm() != 0o700 || stat.Uid != uint32(os.Geteuid()) {
		return errors.New("management directory must be private (0700), owned, and not a symbolic link")
	}
	return nil
}

func listen(database string) (net.Listener, error) {
	path := endpoint(database)
	// Linux sockaddr_un.sun_path is 108 bytes, including the terminating NUL.
	if len(path) >= 108 {
		return nil, errors.New("management socket path exceeds the Linux 107-byte limit; use a shorter database location")
	}
	if err := privateDirectory(filepath.Dir(path)); err != nil {
		return nil, err
	}
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSocket == 0 {
			return nil, errors.New("stale management endpoint is not a socket")
		}
		if err := os.Remove(path); err != nil {
			return nil, err
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		_ = listener.Close()
		return nil, err
	}
	return authenticatedListener{listener}, nil
}

func dial(ctx context.Context, database string) (net.Conn, error) {
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", endpoint(database))
	if err != nil {
		return nil, err
	}
	if err := checkPeer(conn, true); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return conn, nil
}

func checkPeer(conn net.Conn, _ bool) error {
	unixConn, ok := conn.(*net.UnixConn)
	if !ok {
		return errors.New("management channel is not a Unix socket")
	}
	raw, err := unixConn.SyscallConn()
	if err != nil {
		return err
	}
	var peer *unix.Ucred
	var credentialError error
	if err := raw.Control(func(fd uintptr) {
		peer, credentialError = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
	}); err != nil {
		return err
	}
	if credentialError != nil {
		return credentialError
	}
	if peer == nil || peer.Uid != uint32(os.Geteuid()) {
		return errors.New("management peer has a different operating-system identity")
	}
	return nil
}

func publish(staging, final string) error {
	if err := unix.Renameat2(unix.AT_FDCWD, staging, unix.AT_FDCWD, final, unix.RENAME_NOREPLACE); err != nil {
		return err
	}
	parent, err := os.Open(filepath.Dir(final))
	if err != nil {
		return fmt.Errorf("publication visible but parent open failed; reconcile destination: %w", err)
	}
	defer parent.Close()
	if err := parent.Sync(); err != nil {
		return fmt.Errorf("publication visible but parent sync failed; reconcile destination: %w", err)
	}
	return nil
}
