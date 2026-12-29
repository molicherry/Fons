//go:build fons_recovery && fons_data && fons_web && (linux || windows)

package workspace

import (
	"path/filepath"
	"testing"

	rec "fons.dev/fons/internal/recovery"
)

func TestIndependentBackupPin(t *testing.T) {
	root := t.TempDir()
	if _, err := Init(t.Context(), root, Config{App: "pin", Driver: "sqlite"}); err != nil {
		t.Fatal(err)
	}
	src := backupRequest(t, root)
	src.PinOut = filepath.Join(t.TempDir(), "trusted")
	r := mustRecovery(t, "backup", src)
	pin := filepath.Join(src.PinOut, rec.ManifestPinName)
	if string(fileBytes(t, pin)) != r.Pin+"\n" {
		t.Fatal("independent digest")
	}
	v := verifyRequest(src, r.Pin)
	wrong := v
	wrong.PinOut = filepath.Join(t.TempDir(), "unused")
	refuse(t, "verify", wrong)
	dst := newBranch(t, wrong)
	refuse(t, "restore", dst)
	missing(t, wrong.PinOut)
	missing(t, dst.Root)
	for _, name := range []string{"occupied", "source", "bundle", "changed", "extra"} {
		t.Run(name, func(t *testing.T) {
			req := src
			req.Bundle = filepath.Join(t.TempDir(), "copy")
			switch name {
			case "occupied":
			case "source":
				req.PinOut = filepath.Join(root, "inside")
			case "bundle":
				req.PinOut = req.Bundle
			default:
				req.PinOut = filepath.Join(t.TempDir(), "other")
				hit := false
				j := recoveryJob{RecoveryRequest: req, checkpoint: func(step string) error {
					if step == "before-manifest" {
						path := rec.ManifestPinName
						if name == "extra" {
							path = "wrong"
						}
						overwrite(t, filepath.Join(req.PinOut, path), []byte("wrong"))
						hit = true
					}
					return nil
				}}
				if _, err := j.run(t.Context(), "backup"); err == nil || !hit {
					t.Fatal("pin mutation", err, hit)
				}
				missing(t, filepath.Join(req.Bundle, rec.ManifestName))
				return
			}
			refuse(t, "backup", req)
			missing(t, req.Bundle)
			if name == "source" {
				missing(t, req.PinOut)
			}
		})
	}
	if string(fileBytes(t, pin)) != r.Pin+"\n" {
		t.Fatal("overwrote pin")
	}
	mustRecovery(t, "verify", v)
}
