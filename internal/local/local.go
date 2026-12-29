// Package local implements fixed-slot process exclusion, authenticated local
// transport, and publication of bootstrap files. The Host releases its Lock only
// after it has stopped admission, drained commits, and closed storage.
package local

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"sync"
)

var ErrLocked = errors.New("application storage is already owned")

// NormalizeDatabase resolves symbolic aliases to a fixed local storage slot.
// Hard-linked database files are unsupported: separate names must not produce
// independent sidecar locks for the same SQLite file.
func NormalizeDatabase(path string) (string, error) {
	if path == "" {
		return "", errors.New("database path is required")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if _, err := os.Lstat(abs); err == nil {
		abs, err = filepath.EvalSymlinks(abs)
		if err != nil {
			return "", fmt.Errorf("resolve database path: %w", err)
		}
		info, err := os.Stat(abs)
		if err != nil {
			return "", err
		}
		if !info.Mode().IsRegular() {
			return "", errors.New("database must be a regular file")
		}
		if err := checkDatabaseFile(abs, info); err != nil {
			return "", err
		}
	} else if os.IsNotExist(err) {
		parent, err := filepath.EvalSymlinks(filepath.Dir(abs))
		if err != nil {
			return "", fmt.Errorf("resolve database parent: %w", err)
		}
		info, err := os.Stat(parent)
		if err != nil || !info.IsDir() {
			return "", errors.New("database parent must be an existing directory")
		}
		abs = filepath.Join(parent, filepath.Base(abs))
	} else {
		return "", err
	}
	return normalizePlatformPath(filepath.Clean(abs))
}

// Lock owns one normalized database slot. Never remove its sidecar lock file:
// unlinking it could let another process lock a different inode concurrently.
type Lock struct {
	mu       sync.Mutex
	database string
	file     *os.File
	listener net.Listener
}

func Acquire(path string) (*Lock, error) {
	database, err := NormalizeDatabase(path)
	if err != nil {
		return nil, err
	}
	file, err := acquireFile(database + ".lock")
	if err != nil {
		return nil, err
	}
	return &Lock{database: database, file: file}, nil
}

func (l *Lock) Database() string { return l.database }

// Listen may be called once per lock, and only a lock holder may remove a stale
// endpoint. Accepted connections have already passed the OS identity check.
func (l *Lock) Listen() (net.Listener, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file == nil {
		return nil, errors.New("application storage lock is closed")
	}
	if l.listener != nil {
		return nil, errors.New("management listener already exists")
	}
	listener, err := listen(l.database)
	if err != nil {
		return nil, err
	}
	l.listener = listener
	return listener, nil
}

func (l *Lock) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file == nil {
		return nil
	}
	if l.listener != nil {
		_ = l.listener.Close()
	}
	err := l.file.Close() // OS releases the process lock with this handle.
	l.file = nil
	return err
}

// Dial authenticates the local server as well as using a protected transport.
func Dial(ctx context.Context, dbPath string) (net.Conn, error) {
	database, err := NormalizeDatabase(dbPath)
	if err != nil {
		return nil, err
	}
	return dial(ctx, database)
}

// Endpoint returns the endpoint for a normalized path; callers with arbitrary
// paths must first call NormalizeDatabase (Dial and Acquire do so themselves).
func Endpoint(dbPath string) string { return endpoint(dbPath) }

// PublishFile publishes a new immutable bootstrap file without overwriting an
// existing name. A sync failure after rename is returned as an error even when
// the final name is visible; callers must inspect it rather than assume rollback.
func PublishFile(path string, data []byte, perm fs.FileMode) error {
	parent, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		return err
	}
	path = filepath.Join(parent, filepath.Base(path))
	tmp, err := os.CreateTemp(parent, ".fons-publish-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	if err := tmp.Chmod(perm.Perm()); err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return publish(tmp.Name(), path)
}

type authenticatedListener struct{ net.Listener }

func (l authenticatedListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if err := checkPeer(conn, false); err != nil {
			_ = conn.Close()
			continue
		}
		return conn, nil
	}
}
