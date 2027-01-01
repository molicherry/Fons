package install

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"fons.dev/fons/tools/internal/format"
)

func packaged(t *testing.T, path string) Request {
	t.Helper()
	pin, err := format.FileHash(path, format.MaxArchive)
	if err != nil {
		t.Fatal(err)
	}
	return Request{Package: path, SHA: pin}
}

func TestInterruptedProcess(t *testing.T) {
	point := os.Getenv("FONS_TEST_STOP")
	if point == "" {
		t.Skip("subprocess only")
	}
	q := packaged(t, os.Getenv("FONS_TEST_R2"))
	q.Root, q.Expect, q.Action = os.Getenv("FONS_TEST_ROOT"), os.Getenv("FONS_TEST_SELECTION"), "upgrade"
	if point == "removing" {
		q.Action, q.Package, q.SHA = "uninstall", "", ""
	}
	_, err := execute(q, func(name string) error {
		if name == point {
			os.Exit(91)
		}
		return nil
	})
	t.Fatalf("missed %s, error %v", point, err)
}

// The native qualification runner supplies two independently built applications.
// Each child exits without defers, leaving the actual files a restart will see.
func TestProcessRecovery(t *testing.T) {
	if os.Getenv("FONS_TEST_R1") == "" {
		t.Skip("requires actual releasebook archives")
	}
	PrivateMode()
	for _, point := range []string{"after-copy", "after-migration", "before-publish", "after-publish", "removing"} {
		t.Run(point, func(t *testing.T) {
			q := packaged(t, os.Getenv("FONS_TEST_R1"))
			q.Action, q.Root = "install", filepath.Join(t.TempDir(), "application")
			first, err := execute(q, func(name string) error {
				switch name {
				case "publish-root-access", "publish-root-sharing":
					t.Log(name)
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			child := exec.Command(os.Args[0], "-test.run=^TestInterruptedProcess$")
			child.Env = append(os.Environ(), "FONS_TEST_ROOT="+q.Root, "FONS_TEST_SELECTION="+first.Selection, "FONS_TEST_STOP="+point)
			out, err := child.CombinedOutput()
			var stopped *exec.ExitError
			if !errors.As(err, &stopped) || stopped.ExitCode() != 91 {
				t.Fatalf("interruption %s %v %s", point, err, out)
			}
			current, err := Execute(Request{Action: "status", Root: q.Root})
			if err != nil {
				t.Fatal(err)
			}
			switch point {
			case "after-publish":
				if current.Selection == first.Selection || current.Revision != 2 || !current.Installed || current.Unselected != 0 {
					t.Fatal(current)
				}
				restored, err := Execute(Request{Action: "rollback", Root: q.Root, Expect: current.Selection})
				if err != nil || restored.Package != first.Package {
					t.Fatal(restored, err)
				}
			case "removing":
				if current.Installed || !current.Pending || current.Data != first.Data {
					t.Fatal(current)
				}
				done, err := Execute(Request{Action: "uninstall", Root: q.Root, Expect: current.Selection})
				if err != nil || done.Pending || done.Data != first.Data {
					t.Fatal(done, err)
				}
				q.Expect = done.Selection
				restored, err := Execute(q)
				if err != nil || !restored.Installed || restored.Package != first.Package {
					t.Fatal(restored, err)
				}
			default:
				if current.Selection != first.Selection || current.Data != first.Data || current.Unselected != 1 {
					t.Fatal(current)
				}
				next := packaged(t, os.Getenv("FONS_TEST_R2"))
				next.Action, next.Root, next.Expect = "upgrade", q.Root, current.Selection
				updated, err := Execute(next)
				if err != nil || updated.Revision != 2 || updated.Unselected != 1 {
					t.Fatal(updated, err)
				}
			}
		})
	}
}

func TestPrivateStagePublication(t *testing.T) {
	parent := t.TempDir()
	stage, final := filepath.Join(parent, "stage"), filepath.Join(parent, "application")
	if err := createPrivateDir(stage); err != nil {
		t.Fatal(err)
	}
	original, err := stageInfo(stage)
	if err != nil {
		t.Fatal(err)
	}
	m := manager{root: stage, point: func(string) error {
		t.Fatal("retried a non-transient failure")
		return nil
	}}
	if err := createPrivateDir(final); err != nil {
		t.Fatal(err)
	}
	if err := m.publishFresh(original, final); err == nil || !sameStage(stage, original) {
		t.Fatal("overwrote an existing directory or lost the original stage")
	}
	if err := os.Remove(final); err != nil {
		t.Fatal(err)
	}
	saved := filepath.Join(parent, "saved")
	if err := os.Rename(stage, saved); err != nil {
		t.Fatal(err)
	}
	if err := createPrivateDir(stage); err != nil {
		t.Fatal(err)
	}
	if err := m.publishFresh(original, final); err == nil || sameStage(stage, original) {
		t.Fatal("accepted a different private directory")
	}
	if _, err := os.Lstat(final); !os.IsNotExist(err) {
		t.Fatal("published the wrong directory")
	}
	m.root, m.point = saved, nil
	if err := m.publishFresh(original, final); err != nil || !sameStage(final, original) {
		t.Fatalf("failed to publish original stage: %v", err)
	}
}

func TestNoInvalidCombinations(t *testing.T) {
	key := id()
	hash := format.Hash(nil)
	for _, q := range []Request{
		{Action: "unknown", Root: "."},
		{Action: "run", Root: ".", Expect: key},
		{Action: "install", Root: ".", Package: "x"},
		{Action: "upgrade", Root: ".", Package: "x", SHA: hash, Reference: "a", Reconciled: hash},
		{Action: "uninstall", Root: ".", SHA: hash},
		{Action: "rollback", Root: ".", Reconciled: hash},
		{Action: "rollback", Root: ".", Reconciled: hash, Reference: "../a"},
		{Action: "rollback", Root: ".", Reference: "a"},
	} {
		if q.check() == nil {
			t.Errorf("accepted %+v", q)
		}
	}
}

func TestCopiedWebDirectoriesArePrivate(t *testing.T) {
	base := t.TempDir()
	source := filepath.Join(base, "data")
	if err := createPrivateDir(source); err != nil {
		t.Fatal(err)
	}
	if err := format.Write(filepath.Join(source, database), make([]byte, 128), 0600); err != nil {
		t.Fatal(err)
	}
	dirs := []string{database + ".web", filepath.Join(database+".web", format.Hash(nil))}
	for _, name := range dirs {
		if err := createPrivateDir(filepath.Join(source, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := format.Write(filepath.Join(source, dirs[1], "entry.js"), []byte("export {}"), 0600); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(base, "copy")
	if _, err := snapshot(source, dest); err != nil {
		t.Fatal(err)
	}
	for _, name := range dirs {
		if err := privateDir(filepath.Join(dest, name)); err != nil {
			t.Fatal(err)
		}
	}
}
