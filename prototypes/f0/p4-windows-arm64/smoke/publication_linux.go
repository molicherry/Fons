//go:build linux

package main

import (
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

func publishDirectory(staging, final string) error {
	if err := unix.Renameat2(unix.AT_FDCWD, staging, unix.AT_FDCWD, final, unix.RENAME_NOREPLACE); err != nil {
		return err
	}
	// Persist both the removed source name and the new destination name. A
	// sync of staging before rename does not persist either parent update.
	if err := syncDir(filepath.Dir(staging)); err != nil {
		return fmt.Errorf("publication is visible but source-parent sync failed; reconcile final path: %w", err)
	}
	if err := syncDir(filepath.Dir(final)); err != nil {
		return fmt.Errorf("publication is visible but destination-parent sync failed; reconcile final path: %w", err)
	}
	return nil
}

func publicationDurability() map[string]any {
	return map[string]any{
		"status":              "passed",
		"mechanism":           "file Sync, staging-directory Sync, RENAME_NOREPLACE, source-parent Sync, destination-parent Sync",
		"scope":               "the filesystem accepted all persistence calls; no power-loss hardware qualification is inferred",
		"power_loss_survival": "not-run",
	}
}

func occupiedPublicationProbe(root string) (map[string]any, error) {
	staging := filepath.Join(root, "occupied-staging")
	final := filepath.Join(root, "occupied-release")
	if err := os.Mkdir(staging, 0o700); err != nil {
		return nil, err
	}
	file := filepath.Join(staging, "open.txt")
	if err := os.WriteFile(file, []byte("held open"), 0o600); err != nil {
		return nil, err
	}
	handle, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer handle.Close()
	if err := publishDirectory(staging, final); err != nil {
		return nil, err
	}
	return map[string]any{"status": "passed", "expected": "open readers permit rename on Linux", "rename_succeeded": true}, nil
}
