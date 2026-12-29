package format

import "golang.org/x/sys/unix"

// Publish never replaces an existing directory, including an empty one.
func Publish(from, to string) error {
	return unix.Renameat2(unix.AT_FDCWD, from, unix.AT_FDCWD, to, unix.RENAME_NOREPLACE)
}
