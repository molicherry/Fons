//go:build linux

package local

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSymbolicAliasesAndHardlinkRefusal(t *testing.T) {
	dir := shortDirectory(t)
	real := filepath.Join(dir, "real")
	if err := os.Mkdir(real, 0o700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(dir, "alias")
	if err := os.Symlink(real, alias); err != nil {
		t.Fatal(err)
	}
	database := filepath.Join(real, "app.sqlite")
	lock, err := Acquire(database)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if _, err := Acquire(filepath.Join(alias, "app.sqlite")); !errors.Is(err, ErrLocked) {
		t.Fatalf("parent symlink alias bypassed lock: %v", err)
	}
	if err := os.WriteFile(database, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "file-alias.sqlite")
	if err := os.Symlink(database, link); err != nil {
		t.Fatal(err)
	}
	if _, err := Acquire(link); !errors.Is(err, ErrLocked) {
		t.Fatalf("file symlink alias bypassed lock: %v", err)
	}
	hard := filepath.Join(dir, "hard.sqlite")
	if err := os.Link(database, hard); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{database, hard} {
		if _, err := Acquire(path); err == nil || !strings.Contains(err.Error(), "hard-linked") {
			t.Fatalf("hardlinked database accepted (%s): %v", path, err)
		}
	}
}

func TestRefuseSymlinkOrBroadInstanceLock(t *testing.T) {
	dir := shortDirectory(t)
	database := filepath.Join(dir, "app.sqlite")
	other := filepath.Join(dir, "other")
	if err := os.WriteFile(other, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, database+".lock"); err != nil {
		t.Fatal(err)
	}
	if _, err := Acquire(database); err == nil {
		t.Fatal("symbolic lock accepted")
	}
	if err := os.Remove(database + ".lock"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(database+".lock", nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(database+".lock", 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Acquire(database); err == nil {
		t.Fatal("nonprivate lock accepted")
	}
}

func TestChannelPermissionsAndStaleEndpoint(t *testing.T) {
	database := filepath.Join(shortDirectory(t), "app.sqlite")
	lock, err := Acquire(database)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	path := Endpoint(lock.Database())
	if err := os.Mkdir(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	stale, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	stale.SetUnlinkOnClose(false)
	_ = stale.Close()
	listener, err := lock.Listen()
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	for p, want := range map[string]os.FileMode{filepath.Dir(path): 0o700, path: 0o600} {
		info, err := os.Stat(p)
		if err != nil || info.Mode().Perm() != want {
			t.Fatalf("path %s must have mode %o; info=%v err=%v", p, want, info, err)
		}
	}
}

func TestChannelRejectsUnsafeDirectoryAndLongPath(t *testing.T) {
	dir := shortDirectory(t)
	database := filepath.Join(dir, "app.sqlite")
	lock, err := Acquire(database)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	private := filepath.Dir(Endpoint(lock.Database()))
	if err := os.Mkdir(private, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(private, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := lock.Listen(); err == nil {
		t.Fatal("broad management directory accepted")
	}
	if err := os.Remove(private); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir, private); err != nil {
		t.Fatal(err)
	}
	if _, err := lock.Listen(); err == nil {
		t.Fatal("symbolic management directory accepted")
	}
	longDir := filepath.Join(dir, strings.Repeat("x", 95))
	if err := os.Mkdir(longDir, 0o700); err != nil {
		t.Fatal(err)
	}
	longLock, err := Acquire(filepath.Join(longDir, "app.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer longLock.Close()
	if _, err := longLock.Listen(); err == nil || !strings.Contains(err.Error(), "107-byte") {
		t.Fatalf("long socket path not rejected explicitly: %v", err)
	}
}
