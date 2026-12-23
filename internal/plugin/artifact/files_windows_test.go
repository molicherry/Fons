//go:build windows && fons_wasm

package artifact

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestWindowsProcessorPrivatePublication(t *testing.T) {
	root := filepath.Join(t.TempDir(), strings.Repeat("a", 125), strings.Repeat("b", 125))
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	if privateDir(root) == nil {
		t.Fatal("inherited ACL accepted as private")
	}
	if err := syncDirectory(root); err != nil {
		t.Fatalf("NTFS directory flush: %v", err)
	}
	stage, err := stageDirectory(root)
	if err != nil {
		t.Fatal(err)
	}
	if err = privateDir(stage); err != nil {
		t.Fatalf("invalid private ACL: %v", err)
	}
	dest := filepath.Join(root, strings.Repeat("d", 64))
	name, err := localName(stage)
	if err != nil {
		t.Fatal(err)
	}
	// NTFS permits metadata-only handles to survive a rename. Request
	// directory listing access so the no-delete sharing mode participates.
	held, err := windows.CreateFile(name, windows.GENERIC_READ,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		t.Fatal(err)
	}
	moveErr := publishDirectory(stage, dest)
	_ = windows.CloseHandle(held)
	if !errors.Is(moveErr, windows.ERROR_SHARING_VIOLATION) && !errors.Is(moveErr, windows.ERROR_ACCESS_DENIED) {
		t.Fatalf("expected sharing conflict for a directory held open for reading, got %v", moveErr)
	}
	if err = publishDirectory(stage, dest); err != nil {
		t.Fatalf("long path publication: %v", err)
	}
	if err = syncDirectory(root); err != nil {
		t.Fatal(err)
	}
	if err = privateDir(dest); err != nil {
		t.Fatal(err)
	}
	other, err := stageDirectory(root)
	if err != nil {
		t.Fatal(err)
	}
	if err = publishDirectory(other, strings.ToUpper(dest)); err == nil {
		t.Fatal("replaced existing case alias")
	}
	if _, err = os.Stat(other); err != nil {
		t.Fatal("lost existing stage")
	}
}

func TestWindowsProcessorAlternateStreamsAndReparsePoints(t *testing.T) {
	root := t.TempDir()
	entry := filepath.Join(root, "processor.wasm")
	if err := os.WriteFile(entry, []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	f, err := openEntry(entry, false)
	if err != nil {
		t.Fatalf("ordinary NTFS stream: %v", err)
	}
	_ = f.Close()
	if err = os.WriteFile(entry+":extra", []byte("hidden"), 0600); err != nil {
		t.Fatal(err)
	}
	if f, err = openEntry(entry, false); err == nil {
		_ = f.Close()
		t.Fatal("accepted alternate stream")
	}
	alias := filepath.Join(t.TempDir(), "reparse")
	if err = os.Symlink(root, alias); err != nil {
		t.Fatal(err)
	}
	if f, err = openEntry(alias, true); err == nil {
		_ = f.Close()
		t.Fatal("followed directory reparse point")
	}
	for _, p := range []string{`\\server\share\pkg`, `\\?\C:\pkg`, `C:\pkg:alias`, `C:\pkg.`, `C:\pkg `, `C:\x\..\pkg`} {
		if _, err = localName(p); err == nil {
			t.Fatalf("unsafe path accepted: %q", p)
		}
	}
}

func TestWindowsProcessorCrossVolumeMove(t *testing.T) {
	from := t.TempDir()
	parent := os.Getenv("FONS_OTHER_VOLUME")
	if parent == "" || strings.EqualFold(filepath.VolumeName(from), filepath.VolumeName(parent)) {
		t.Fatal("a separate local volume is required")
	}
	to, err := os.MkdirTemp(parent, "fons-other-volume-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(to)
	serial := func(dir string) uint32 {
		f, err := openEntry(dir, true)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		var info windows.ByHandleFileInformation
		if err = windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &info); err != nil {
			t.Fatal(err)
		}
		return info.VolumeSerialNumber
	}
	if serial(from) == serial(to) {
		t.Fatal("volume identities coincide")
	}
	stage, err := stageDirectory(from)
	if err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(to, "should-not-publish")
	if err = publishDirectory(stage, dest); err == nil {
		t.Fatal("cross-volume move was accepted")
	}
	if _, err = os.Stat(dest); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("unexpected cross-volume destination")
	}
	if err = privateDir(stage); err != nil {
		t.Fatal("lost original stage", err)
	}
	if err = PublishSet(t.Context(), dest, func(stage string) error {
		if serial(stage) != serial(to) {
			return errors.New("staging on wrong volume")
		}
		return nil
	}); err != nil {
		t.Fatal("same-volume staging", err)
	}
}
