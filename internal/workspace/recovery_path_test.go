//go:build fons_recovery && fons_data && fons_web && (linux || windows)

package workspace

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	rec "fons.dev/fons/internal/recovery"
)

func TestRecoveryDatabasePath(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	if _, err := Init(ctx, root, Config{App: "paths", Driver: "sqlite"}); err != nil {
		t.Fatal(err)
	}
	r := backupRequest(t, root)
	base := mustRecovery(t, "backup", r)
	verify := verifyRequest(r, base.Pin)
	dst := newBranch(t, verify)
	report := mustRecovery(t, "restore", dst)
	for _, op := range []string{"backup", "check-restore"} {
		req := dst
		if op == "backup" {
			req = r
			req.Bundle = filepath.Join(t.TempDir(), "copy")
		}
		path := Location(req.Root)
		t.Run(op+"-links", func(t *testing.T) {
			extra := filepath.Join(t.TempDir(), "link")
			if err := os.Link(path, extra); err != nil {
				t.Fatal(err)
			}
			refuse(t, op, req)
			if err := os.Remove(extra); err != nil {
				t.Fatal(err)
			}
		})
		if runtime.GOOS == "linux" {
			t.Run(op+"-alias", func(t *testing.T) {
				other := filepath.Join(t.TempDir(), "elsewhere.db")
				if err := os.Rename(path, other); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(other, path); err != nil {
					t.Fatal(err)
				}
				refuse(t, op, req)
				missing(t, other+".lock")
				if err := os.Rename(other, path); err != nil {
					t.Fatal(err)
				}
			})
		}
	}
	// Force eager identity capture on Windows before the path is reused.
	t.Run("identity", func(t *testing.T) {
		path := Location(dst.Root)
		job := recoveryJob{RecoveryRequest: dst}
		g, err := job.acquire()
		if err != nil {
			t.Fatal(err)
		}
		defer g.Close()
		original := filepath.Join(t.TempDir(), "original")
		if err = os.Rename(path, original); err != nil {
			t.Fatal(err)
		}
		overwrite(t, path, fileBytes(t, original))
		if job.checkDatabase() == nil {
			t.Fatal("identity followed a replacement")
		}
		if err = os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err = os.Rename(original, path); err != nil {
			t.Fatal(err)
		}
	})
	checkPublished(t, dst, report)
	if runtime.GOOS == "linux" {
		// Linux permits renaming an open database. Its old descriptor
		// still responds to Ping on a replaced path.
		for _, phase := range []string{"before-manifest", "commit/primary", "before-bootstrap"} {
			t.Run(phase, func(t *testing.T) {
				action, req := "restore", newBranch(t, verify)
				marker := filepath.Join(req.Root, "workspace.json")
				if phase == "before-manifest" {
					action, req = "backup", r
					req.Bundle = filepath.Join(t.TempDir(), "second")
					marker = filepath.Join(req.Bundle, rec.ManifestName)
				}
				replaced := false
				path := Location(req.Root)
				old := filepath.Join(t.TempDir(), "saved")
				job := recoveryJob{RecoveryRequest: req, checkpoint: func(step string) error {
					if step == phase {
						if e := os.Rename(path, old); e != nil {
							t.Fatal(e)
						}
						overwrite(t, path, fileBytes(t, old))
						replaced = true
					}
					return nil
				}}
				if _, err := job.run(t.Context(), action); err == nil || !replaced {
					t.Fatal("replaced database published", phase, err)
				}
				missing(t, marker)
				if err := os.Rename(old, path); err != nil {
					t.Fatal(err)
				}
				if action == "restore" {
					refuse(t, "check-restore", req)
				}
			})
		}
	}
	mustRecovery(t, "verify", verify)
	checkPublished(t, dst, report)
}
