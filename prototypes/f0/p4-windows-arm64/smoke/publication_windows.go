//go:build windows

package main

import (
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

func publishDirectory(staging, final string) error {
	from, err := windows.UTF16PtrFromString(staging)
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(final)
	if err != nil {
		return err
	}
	// Do not use REPLACE_EXISTING: releases are immutable. WRITE_THROUGH asks
	// the Windows API to complete its flush work; it is not power-loss proof.
	return windows.MoveFileEx(from, to, windows.MOVEFILE_WRITE_THROUGH)
}

func publicationDurability() map[string]any {
	return map[string]any{
		"status":              "blocked",
		"mechanism":           "file Sync then MoveFileEx without REPLACE_EXISTING and with MOVEFILE_WRITE_THROUGH",
		"scope":               "API completion and atomic visibility are probed; durable directory publication still needs a native interruption/storage experiment",
		"power_loss_survival": "blocked",
	}
}

func occupiedPublicationProbe(root string) (map[string]any, error) {
	staging := filepath.Join(root, "occupied-staging")
	final := filepath.Join(root, "occupied-release")
	if err := os.Mkdir(staging, 0o700); err != nil {
		return nil, err
	}
	path, err := windows.UTF16PtrFromString(staging)
	if err != nil {
		return nil, err
	}
	// Deliberately deny FILE_SHARE_DELETE while holding the source directory.
	handle, err := windows.CreateFile(path, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return nil, err
	}
	err = publishDirectory(staging, final)
	windows.CloseHandle(handle)
	if err == nil {
		return nil, fmt.Errorf("publication unexpectedly succeeded despite a handle denying delete sharing")
	}
	if _, statErr := os.Stat(staging); statErr != nil {
		return nil, fmt.Errorf("failed publication lost the staging directory: %w", statErr)
	}
	if _, statErr := os.Stat(final); !os.IsNotExist(statErr) {
		return nil, fmt.Errorf("failed publication exposed a final directory")
	}
	if err := publishDirectory(staging, final); err != nil {
		return nil, fmt.Errorf("publication still failed after the occupying handle closed: %w", err)
	}
	return map[string]any{"status": "passed", "expected": "deny-delete handle refuses rename; retry after close succeeds", "occupied_rename_refused": true}, nil
}
