//go:build windows

package main

// syncDir is a no-op on Windows: FlushFileBuffers requires a handle with write
// access, which a directory handle obtained with os.Open does not have. File
// data itself is flushed before the rename through the file handle.
func syncDir(path string) error {
	return nil
}
