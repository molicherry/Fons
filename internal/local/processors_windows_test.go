//go:build windows && fons_wasm

package local

import (
	"os"
	"path/filepath"
	"testing"

	"fons.dev/fons/internal/plugin/artifact"
	"golang.org/x/sys/windows"
)

func TestWindowsProcessorFilesDenyOtherAccount(t *testing.T) {
	token := windowsTestLogon(t, os.Getenv("FONS_WINDOWS_TEST_USERNAME"), os.Getenv("FONS_WINDOWS_TEST_PASSWORD"))
	defer token.Close()
	dir := filepath.Join(t.TempDir(), "artifacts")
	err := artifact.PublishSet(t.Context(), dir, func(stage string) error {
		return os.WriteFile(filepath.Join(stage, "private"), []byte("owner"), 0600)
	})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "private")
	if b, err := os.ReadFile(path); err != nil || string(b) != "owner" {
		t.Fatal(err)
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	impersonatedOpenDenied(t, token, name, windows.GENERIC_READ)
}
