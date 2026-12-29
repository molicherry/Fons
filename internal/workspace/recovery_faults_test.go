//go:build fons_recovery && fons_data && fons_web && (linux || windows)

package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/fault"
	rec "fons.dev/fons/internal/recovery"
	"fons.dev/fons/internal/testdb"
)

func missing(t *testing.T, path string) {
	t.Helper()
	if _, e := os.Lstat(path); !errors.Is(e, os.ErrNotExist) {
		t.Fatalf("unexpected publication at %q: %v", filepath.Base(path), e)
	}
}
func refuse(t *testing.T, action string, r RecoveryRequest) string {
	t.Helper()
	_, e := RunRecovery(t.Context(), action, r)
	if e == nil {
		t.Fatalf("%s accepted invalid input", action)
	}
	return fault.Public(e).Reason
}
func fileBytes(t *testing.T, path string) []byte {
	t.Helper()
	b, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	return b
}
func overwrite(t *testing.T, path string, b []byte) {
	t.Helper()
	if e := os.WriteFile(path, b, 0600); e != nil {
		t.Fatal(e)
	}
}

func TestRecoveryManifestFailures(t *testing.T) {
	root := t.TempDir()
	cfg, e := Init(t.Context(), root, Config{App: "matrix", Driver: "sqlite", Tasks: true})
	if e != nil {
		t.Fatal(e)
	}
	r := backupRequest(t, root)
	op, stop := start(t, root, cfg)
	op.save("a", "0", "not public")
	stop()
	bad := r
	bad.Stopped = false
	refuse(t, "backup", bad)
	missing(t, r.Bundle)
	bad = r
	bad.Bundle = filepath.Join(root, "nested")
	refuse(t, "backup", bad)
	missing(t, bad.Bundle)
	report := mustRecovery(t, "backup", r)
	refuse(t, "backup", r)
	verify := verifyRequest(r, report.Pin)
	target := newBranch(t, verify)
	file := filepath.Join(r.Bundle, rec.ManifestName)
	body := fileBytes(t, file)
	sealedPath := filepath.Join(r.Bundle, snapshotName(cfg.StorageID))
	encrypted := fileBytes(t, sealedPath)
	if strings.Contains(string(encrypted), "NOT PUBLIC") || strings.Contains(string(body), os.Getenv("FONS_RECOVERY_KEY")) {
		t.Fatal("plaintext")
	}
	for _, tc := range []struct {
		name   string
		change func(*rec.Manifest)
	}{
		{"missing-keys", func(m *rec.Manifest) { m.Keys = nil }},
		{"key-version", func(m *rec.Manifest) { m.Keys[0].ID = "another" }},
		{"state", func(m *rec.Manifest) { m.State = "pending" }},
		{"source", func(m *rec.Manifest) { m.Sources = nil }},
		{"source-alias", func(m *rec.Manifest) { m.Sources = append(m.Sources, m.Sources[0]) }},
		{"release", func(m *rec.Manifest) { m.Application.Digest = rec.Digest(nil) }},
		{"path", func(m *rec.Manifest) { *m.Sources[0].Snapshot = "../workspace.db" }},
		{"wrong-ledger", func(m *rec.Manifest) { m.Sources[0].Schema[0].Steps[0].Checksum = strings.Repeat("0", 64) }},
		{"mismatch-owner", func(m *rec.Manifest) { m.Sources[0].Owner.Lineage = core.Identity() }},
		{"term", func(m *rec.Manifest) { m.Owner.Term = -1 }},
		{"writers", func(m *rec.Manifest) { m.Maintenance.Writers = nil }},
		{"window", func(m *rec.Manifest) { m.Retention.Commands++ }},
		{"file", func(m *rec.Manifest) { m.Files[0].Size++ }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var m rec.Manifest
			if e := json.Unmarshal(body, &m); e != nil {
				t.Fatal(e)
			}
			tc.change(&m)
			tampered := encoded(m)
			overwrite(t, file, tampered)
			defer overwrite(t, file, body)
			attempt := target
			attempt.Pin = rec.Digest(tampered)
			refuse(t, "restore", attempt)
			missing(t, target.Root)
		})
	}
	for _, tc := range []string{"wrong-secret", "missing-secret", "bad-pin", "wrong-key-id", "bad-host", "extra-file", "missing-snapshot", "snapshot-bit", "hardlink", "nested-target"} {
		t.Run(tc, func(t *testing.T) {
			req := target
			switch tc {
			case "wrong-secret":
				t.Setenv("FONS_RECOVERY_KEY", core.Identity()+core.Identity())
			case "missing-secret":
				t.Setenv("FONS_RECOVERY_KEY", "")
			case "bad-pin":
				req.Pin = rec.Digest(nil)
			case "wrong-key-id":
				req.KeyID = "old"
			case "bad-host":
				req.Host = file
			case "extra-file":
				other := filepath.Join(req.Bundle, "unexpected")
				overwrite(t, other, []byte("other"))
				defer os.Remove(other)
			case "missing-snapshot":
				if e := os.Remove(sealedPath); e != nil {
					t.Fatal(e)
				}
				defer overwrite(t, sealedPath, encrypted)
			case "snapshot-bit":
				b := fileBytes(t, sealedPath)
				b[len(b)/2] ^= 1
				overwrite(t, sealedPath, b)
				defer overwrite(t, sealedPath, encrypted)
			case "hardlink":
				link := filepath.Join(t.TempDir(), "alias")
				if e := os.Link(sealedPath, link); e != nil {
					t.Fatal(e)
				}
				defer os.Remove(link)
			case "nested-target":
				req.Root = filepath.Join(r.Bundle, "untrusted")
			}
			refuse(t, "restore", req)
			missing(t, req.Root)
		})
	}
	mustRecovery(t, "verify", verify)
	mustRecovery(t, "restore", target)
	if body := fileBytes(t, filepath.Join(target.Root, "recovery.json")); strings.Contains(string(body), os.Getenv("FONS_RECOVERY_KEY")) {
		t.Fatal("key leaked")
	}
}

func TestRecoveryRunningTask(t *testing.T) {
	ctx := t.Context()
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			if driver == "postgres" {
				t.Setenv("FONS_PRIMARY", testdb.Postgres(t))
			}
			root := t.TempDir()
			v, e := Init(ctx, root, Config{App: "replay", Driver: driver, Tasks: true, Events: true})
			if e != nil {
				t.Fatal(e)
			}
			r := backupRequest(t, root)
			h, e := open(ctx, root, v, false, "")
			if e != nil {
				t.Fatal(e)
			}
			o := operator{t, h}
			o.call("task.grant", args{"expected_revision": "1", "expires_at_ms": decimal(time.Now().Add(time.Hour).UnixMilli())})
			o.save("one", "0", "record")
			id := o.call("task.submit", args{"idempotency_key": "counter"})
			claim, e := h.queue().Claim(ctx)
			if e != nil || claim == nil {
				t.Fatal("claim", e)
			}
			h.close()
			if reason := refuse(t, "backup", r); reason != "recovery.outbox-not-drained" {
				t.Fatal(reason)
			}
			missing(t, r.Bundle)
			// A fresh Host drains the committed event. No task service is
			// started, so the interrupted attempt remains in the snapshot.
			h, e = open(ctx, root, v, false, "")
			if e != nil {
				t.Fatal(e)
			}
			if _, e = h.pumpEvents(ctx); e != nil {
				t.Fatal(e)
			}
			h.close()
			src := mustRecovery(t, "backup", r)
			if src.Active != 1 || src.TaskEffects != 0 {
				t.Fatal("claim lost")
			}
			if driver == "postgres" {
				t.Setenv("FONS_PRIMARY", testdb.Postgres(t))
			}
			target := newBranch(t, verifyRequest(r, src.Pin))
			mustRecovery(t, "restore", target)
			fresh, stop := start(t, target.Root, readConfig(t, target.Root))
			defer stop()
			fresh.wait("task.get", id, "state", "blocked")
			fresh.reject("task.resume", id, "FORBIDDEN")
			if result := fresh.call("execution.status", args{}); result["task_effects"] != "0" || result["grant_revision"] != "3" {
				t.Fatal(result)
			}
			if e = fresh.h.queue().RunLocal(ctx, *claim, counterEffect); e == nil {
				t.Fatal("old attempt executed")
			}
			fresh.call("task.grant", args{"expected_revision": "3", "expires_at_ms": decimal(time.Now().Add(time.Hour).UnixMilli())})
			fresh.call("task.resume", id)
			fresh.wait("task.get", id, "state", "succeeded")
			if result := fresh.call("execution.status", args{}); result["task_effects"] != "1" || result["event_effects"] != "1" {
				t.Fatal(result)
			}
		})
	}
}

func TestInterruptedRecovery(t *testing.T) {
	if cut := os.Getenv("FONS_TEST_RECOVERY_CUT"); cut != "" {
		var req RecoveryRequest
		if e := json.Unmarshal([]byte(os.Getenv("FONS_TEST_RECOVERY_ARGS")), &req); e != nil {
			t.Fatal(e)
		}
		job := recoveryJob{RecoveryRequest: req, checkpoint: func(s string) error {
			if s == cut {
				os.Exit(84)
			}
			return nil
		}}
		_, e := job.run(t.Context(), os.Getenv("FONS_TEST_RECOVERY_ACTION"))
		t.Fatal("missing stop point", cut, e)
	}
	root := t.TempDir()
	v, e := Init(t.Context(), root, Config{App: "cut", Driver: "sqlite", Sources: true})
	if e != nil {
		t.Fatal(e)
	}
	t.Setenv("FONS_SOURCE_EXTRA", testdb.Postgres(t))
	o, stop := start(t, root, v)
	o.call("source.register", args{"source_id": "extra", "connection_ref": "FONS_SOURCE_EXTRA", "operation_id": "register"})
	o.bind(records.Owner, records.ID, "extra", "1")
	o.save("doc", "0", "test")
	stop()
	r := backupRequest(t, root)
	backup := mustRecovery(t, "backup", r)
	cut := func(t *testing.T, req RecoveryRequest, action, at string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestInterruptedRecovery$")
		cmd.Env = append(os.Environ(), "FONS_TEST_RECOVERY_ACTION="+action, "FONS_TEST_RECOVERY_CUT="+at, "FONS_TEST_RECOVERY_ARGS="+string(encoded(req)))
		out, e := cmd.CombinedOutput()
		var exit *exec.ExitError
		if !errors.As(e, &exit) || exit.ExitCode() != 84 {
			t.Fatalf("cut %s: %s %v", at, out, e)
		}
	}
	for _, point := range []string{"snapshot/primary", "snapshot/extra", "before-manifest"} {
		t.Run(point, func(t *testing.T) {
			req := r
			req.Bundle = filepath.Join(t.TempDir(), "incomplete")
			req.PinOut = filepath.Join(t.TempDir(), "receipt")
			cut(t, req, "backup", point)
			if point == "before-manifest" {
				pin := strings.TrimSpace(string(fileBytes(t, filepath.Join(req.PinOut, rec.ManifestPinName))))
				refuse(t, "verify", verifyRequest(req, pin))
			} else {
				missing(t, req.PinOut)
			}
			missing(t, filepath.Join(req.Bundle, rec.ManifestName))
			refuse(t, "backup", req)
			t.Logf("A11-03 cut=%s exit=84 manifest=false reuse=false", point)
		})
	}
	t.Run("manifest-published", func(t *testing.T) {
		req := r
		req.Bundle = filepath.Join(t.TempDir(), "lost")
		req.PinOut = filepath.Join(t.TempDir(), "receipt")
		cut(t, req, "backup", "manifest-published")
		pin := strings.TrimSpace(string(fileBytes(t, filepath.Join(req.PinOut, rec.ManifestPinName))))
		refuse(t, "verify", verifyRequest(req, ""))
		refuse(t, "backup", req)
		mustRecovery(t, "verify", verifyRequest(req, pin))
		t.Log("A11 reply backup exit=84 external_pin=true reuse=false")
	})
	verify := verifyRequest(r, backup.Pin)
	t.Run("bootstrap-published", func(t *testing.T) {
		t.Setenv("FONS_SOURCE_EXTRA", testdb.Postgres(t))
		dst := newBranch(t, verify)
		cut(t, dst, "restore", "bootstrap-published")
		got := mustRecovery(t, "check-restore", dst)
		if got.Action != "restore" || got.Restored == nil || got.Operation != dst.Operation || got.Pin != backup.Pin {
			t.Fatal("lost restore result")
		}
		checkPublished(t, dst, got)
		refuse(t, "restore", dst)
		t.Log("A11 reply restore exit=84 verified=true reuse=false")
	})
	for _, point := range []string{"stage/primary", "stage/extra", "rotated", "commit/extra", "commit/primary", "before-bootstrap"} {
		t.Run(point, func(t *testing.T) {
			t.Setenv("FONS_SOURCE_EXTRA", testdb.Postgres(t))
			dest := newBranch(t, verify)
			cut(t, dest, "restore", point)
			missing(t, filepath.Join(dest.Root, "workspace.json"))
			refuse(t, "restore", dest)
			refuse(t, "check-restore", dest)
			t.Logf("A11-04 cut=%s exit=84 bootstrap=false reuse=false", point)
			if _, e := Init(t.Context(), dest.Root, Config{App: v.App, Driver: "sqlite"}); e == nil {
				t.Fatal("partial restore adopted")
			}
			mustRecovery(t, "verify", verify)
		})
	}
	// A new set of targets still works after all simulated crashes.
	t.Setenv("FONS_SOURCE_EXTRA", testdb.Postgres(t))
	dst := newBranch(t, verify)
	mustRecovery(t, "restore", dst)
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if e := Serve(ctx, r.Bundle, "", io.Discard); e == nil || ctx.Err() != nil {
		t.Fatal("backup became a workspace")
	}
}
