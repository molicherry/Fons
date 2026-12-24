//go:build fons_recovery && fons_data && fons_web && windows

package workspace

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"

	rec "fons.dev/fons/internal/recovery"
)

// Keep a real NTFS handle open across the operation. A sharing violation
// must not be treated as evidence that a protected file is absent.
func occupyRecoveryFile(t *testing.T, path string) func() {
	t.Helper()
	data := fileBytes(t, path)
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	release := func() {
		if h != windows.InvalidHandle {
			if err := windows.CloseHandle(h); err != nil {
				t.Fatal(err)
			}
			h = windows.InvalidHandle
			if !bytes.Equal(data, fileBytes(t, path)) {
				t.Fatal("changed occupied file")
			}
		}
	}
	t.Cleanup(release)
	if _, err = os.ReadFile(path); !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		t.Fatal("no sharing violation", err)
	}
	return release
}

func TestRecoveryFileSharing(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	if _, err := Init(ctx, root, Config{App: "occupied", Driver: "sqlite"}); err != nil {
		t.Fatal(err)
	}
	r := backupRequest(t, root)
	r.PinOut = filepath.Join(t.TempDir(), "trusted")
	interfere := func(req RecoveryRequest, action, point, dir, name, marker string) {
		t.Helper()
		var release func()
		job := recoveryJob{RecoveryRequest: req, checkpoint: func(step string) error {
			if step == point {
				release = occupyRecoveryFile(t, filepath.Join(dir, name))
			}
			return nil
		}}
		if _, err := job.run(ctx, action); err == nil || release == nil {
			t.Fatal("publication was not blocked", action, err)
		}
		release()
		missing(t, marker)
		refuse(t, action, req)
		missing(t, marker)
	}
	interfere(r, "backup", "before-manifest", r.PinOut, rec.ManifestPinName, filepath.Join(r.Bundle, rec.ManifestName))
	r.Bundle = filepath.Join(t.TempDir(), "backup")
	r.PinOut = filepath.Join(t.TempDir(), "trusted")
	r.Operation = "backup.2"
	pin := mustRecovery(t, "backup", r).Pin
	v := verifyRequest(r, pin)
	partial := newBranch(t, v)
	interfere(partial, "restore", "before-bootstrap", partial.Root, rec.PublicationName, filepath.Join(partial.Root, "workspace.json"))
	dst := newBranch(t, v)
	report := mustRecovery(t, "restore", dst)
	for _, name := range []string{"workspace.json", "recovery.intent", "recovery.json", rec.PublicationName} {
		t.Run(name, func(t *testing.T) {
			release := occupyRecoveryFile(t, filepath.Join(dst.Root, name))
			refuse(t, "check-restore", dst)
			release()
			checkPublished(t, dst, report)
		})
	}
	mustRecovery(t, "verify", v)
}
