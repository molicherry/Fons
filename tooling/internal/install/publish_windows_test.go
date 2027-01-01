package install

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// Use actual NTFS sharing rules. A metadata-only handle does not suffice.
func blockMove(t *testing.T, path string) func() {
	t.Helper()
	name, err := localName(path)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		t.Fatal(err)
	}
	release := func() {
		if h != windows.InvalidHandle {
			if err := windows.CloseHandle(h); err != nil {
				t.Fatal(err)
			}
			h = windows.InvalidHandle
		}
	}
	t.Cleanup(release)
	return release
}

func TestFreshPublication(t *testing.T) {
	for _, tc := range []string{"root", "descendant", "busy", "replaced", "occupied"} {
		t.Run(tc, func(t *testing.T) {
			parent := t.TempDir()
			stage, final := filepath.Join(parent, "stage"), filepath.Join(parent, "application")
			if err := createPrivateDir(stage); err != nil {
				t.Fatal(err)
			}
			original, err := stageInfo(stage)
			if err != nil {
				t.Fatal(err)
			}
			item := filepath.Join(stage, "entry")
			if err := os.WriteFile(item, []byte("kept"), 0600); err != nil {
				t.Fatal(err)
			}
			hold := stage
			if tc == "descendant" {
				hold = item
			}
			release := blockMove(t, hold)
			waits := 0
			m := manager{root: stage, point: func(name string) error {
				waits++
				if name != "publish-root-sharing" && name != "publish-root-access" {
					t.Fatal("unexpected checkpoint")
				}
				if _, err := os.Lstat(final); !os.IsNotExist(err) {
					t.Fatal("premature publication")
				}
				if tc == "busy" {
					return nil
				}
				release()
				switch tc {
				case "replaced":
					if err := moveEntry(stage, filepath.Join(parent, "moved"), 0); err != nil {
						t.Fatal(err)
					}
					return createPrivateDir(stage)
				case "occupied":
					return createPrivateDir(strings.ToUpper(final))
				}
				return nil
			}}
			err = m.publishFresh(original, final)
			if waits == 0 || waits > 6 {
				t.Fatalf("unexpected wait count %d, error %v", waits, err)
			}
			switch tc {
			case "busy":
				if waits != 6 || !(errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, windows.ERROR_ACCESS_DENIED)) {
					t.Fatalf("persistent hold: %d waits, error %v", waits, err)
				}
				if _, err := os.Lstat(final); !os.IsNotExist(err) || !sameStage(stage, original) {
					t.Fatal("moved a busy installation")
				}
			case "replaced":
				if err == nil || sameStage(stage, original) || !sameStage(filepath.Join(parent, "moved"), original) {
					t.Fatal("lost track of original stage")
				}
				if _, err := os.Lstat(final); !os.IsNotExist(err) {
					t.Fatal("published a replacement")
				}
			case "occupied":
				if !errors.Is(err, os.ErrExist) || !sameStage(stage, original) {
					t.Fatal("failed to preserve both directories")
				}
				if err := moveEntry(stage, final, 0); err == nil {
					t.Fatal("move replaced an existing directory")
				}
				if entries, err := os.ReadDir(final); err != nil || len(entries) != 0 {
					t.Fatal("modified a competing installation")
				}
			default:
				if err != nil || !sameStage(final, original) {
					t.Fatalf("failed to publish the original stage: %v", err)
				}
				if b, err := os.ReadFile(filepath.Join(final, "entry")); err != nil || string(b) != "kept" {
					t.Fatal("lost staged file")
				}
			}
		})
	}
}
