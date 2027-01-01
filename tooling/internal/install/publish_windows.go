package install

import (
	"errors"
	"os"
	"time"

	"golang.org/x/sys/windows"
)

// Stat the handle before the first move. Lstat can defer the Windows file ID
// lookup until SameFile, when the original name may already have changed.
func stageInfo(path string) (os.FileInfo, error) {
	dir, err := openEntry(path, true)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	return dir.Stat()
}

// Even after both probes exited, a reader without delete sharing can block
// the root move. Repeat only this no-replace move, never an application
// launch, migration, selection change or flush. At most 630 ms of backoff.
func (m *manager) publishFresh(staged os.FileInfo, final string) error {
	for delay := 10 * time.Millisecond; ; delay *= 2 {
		if !sameStage(m.root, staged) {
			return errors.New("invalid installation stage")
		}
		if _, err := os.Lstat(final); !os.IsNotExist(err) {
			if err == nil {
				return os.ErrExist
			}
			return err
		}
		// Absence is just a preflight check. The move itself must exclude
		// replacement even when a competitor wins after the check.
		err := moveEntry(m.root, final, 0)
		if err == nil || delay > 320*time.Millisecond {
			return err
		}
		var point string
		switch err {
		case windows.ERROR_ACCESS_DENIED:
			point = "publish-root-access"
		case windows.ERROR_SHARING_VIOLATION:
			point = "publish-root-sharing"
		default:
			return err
		}
		if stop := m.checkpoint(point); stop != nil {
			return stop
		}
		time.Sleep(delay)
	}
}
