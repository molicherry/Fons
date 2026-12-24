//go:build fons_recovery && fons_data && fons_web && (linux || windows)

package workspace

import (
	"debug/buildinfo"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"testing"
	"time"

	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/plugin/artifact"
	rec "fons.dev/fons/internal/recovery"
)

func TestRecoveryHostProfile(t *testing.T) {
	web := Config{Driver: "sqlite", RuntimePin: "required"}
	data := Config{Driver: "postgres"}
	both := Config{Driver: "sqlite", RuntimePin: "required", Tasks: true}
	for _, tc := range []struct {
		name, path, platform, tags string
		config                     Config
		ok                         bool
	}{
		{"web", "fons-service", "windows", "fons_service,fons_web", web, true},
		{"data", "fons-service", "windows", "fons_service fons_data", data, true},
		{"both", "fons-service", "windows", "fons_service,fons_data,fons_web", both, true},
		{"missing-web", "fons-service", "windows", "fons_service,fons_data", both, false},
		{"missing-data", "fons-service", "windows", "fons_service,fons_web", both, false},
		{"wrong-os", "fons-service", "linux", "fons_service,fons_data", data, false},
		{"wrong-tag", "fons-service", "windows", "fons_data,fons_service_extra", data, false},
		{"missing-features", "fons-service", "windows", "fons_service", Config{Driver: "sqlite"}, false},
		{"foreground", "fons-workspace", "linux", "fons_data,fons_web", both, true},
		{"other-command", "fons-recovery", "windows", "fons_service,fons_web", web, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			info := &buildinfo.BuildInfo{Path: "fons.dev/fons/cmd/" + tc.path, Settings: []debug.BuildSetting{
				{Key: "GOOS", Value: tc.platform}, {Key: "-tags", Value: tc.tags},
			}}
			if e := checkHostProfile(info, tc.config); (e == nil) != tc.ok {
				t.Fatal("unexpected deployment profile", e)
			}
		})
	}
}

// In the SCM test only the owning service can inspect or remove private
// directories. Return a fixed step number to the controller on failure.
func deploymentCopy(t *testing.T, stage *uint32, work, source, tool, host, other, shell string, task args) {
	t.Helper()
	*stage = 60
	bundle, branch := filepath.Join(work, "set"), filepath.Join(work, "branch")
	for _, dir := range []string{bundle, branch} {
		missing(t, dir)
		defer func() {
			if e := os.RemoveAll(dir); e != nil {
				t.Error("private cleanup")
			}
		}()
	}
	key := core.Identity() + core.Identity()
	run := func(action, exe string, extra ...string) RecoveryReport {
		t.Helper()
		args := []string{action, "-bundle", bundle, "-key-id", "test.scm", "-host", exe}
		cmd := exec.CommandContext(t.Context(), tool, append(args, extra...)...)
		cmd.Env = append(os.Environ(), "FONS_RECOVERY_KEY="+key)
		data, e := cmd.Output()
		var result RecoveryReport
		if exe == other {
			var exit *exec.ExitError
			var problem fault.Error
			if !errors.As(e, &exit) || len(data) != 0 || json.Unmarshal(exit.Stderr, &problem) != nil || problem.Code != "NOT_READY" || problem.Reason != "recovery.host-pin" {
				t.Fatal("replacement executable was not rejected by digest")
			}
			return result
		}
		if e != nil || json.Unmarshal(data, &result) != nil || result.Action != action || result.Artifacts != 1 || result.Tasks != 1 || result.TaskEffects != 1 || result.EventEffects != 1 || result.Active != 0 {
			t.Fatal("service offline operation", action, e)
		}
		return result
	}
	*stage = 61
	cut := run("backup", host, "-root", source, "-operation", "service.cut", "-writers-stopped")
	manifest := fileBytes(t, filepath.Join(bundle, rec.ManifestName))
	pin := rec.Digest(fileBytes(t, host))
	var m rec.Manifest
	if cut.Pin != rec.Digest(manifest) || cut.Host != pin || json.Unmarshal(manifest, &m) != nil || m.Framework.Digest != pin || m.Application.Digest != pin || len(m.Artifacts) != 1 || m.Artifacts[0].Digest != shell {
		t.Fatal("service binary or shell mismatch")
	}
	*stage = 62
	run("verify", other, "-pin", cut.Pin)
	if got := run("verify", host, "-pin", cut.Pin); got.Pin != cut.Pin || got.Host != pin {
		t.Fatal("wrong verified cut")
	}
	*stage = 63
	restored := run("restore", host, "-root", branch, "-operation", "service.restore", "-writers-stopped", "-pin", cut.Pin)
	if restored.Host != pin || !restored.RenewGrant || restored.Restored == nil || restored.Restored.Epoch == cut.Original.Epoch || restored.Restored.Lineage == cut.Original.Lineage {
		t.Fatal("restore reused authority")
	}
	*stage = 64
	cfg := readConfig(t, branch)
	if cfg.RuntimePin != shell || cfg.RecoveryLineage != restored.Restored.Lineage {
		t.Fatal("recovered bootstrap")
	}
	if _, e := artifact.LoadFlat(t.Context(), filepath.Join(branch, "web"), shell); e != nil {
		t.Fatal("restored shell")
	}
	h, e := open(t.Context(), branch, cfg, false, "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer h.close()
	o := operator{t, h}
	record := o.call("record.get", args{"record_id": "doc"})
	status := o.call("execution.status", args{})
	if record["text"] != "BEFORE" || record["revision"] != "1" || o.call("task.get", task)["state"] != "succeeded" || status["event_effects"] != "1" || status["task_effects"] != "1" {
		t.Fatal("recovered service contents")
	}
	*stage = 65
	// Only the public manifest goes to the controller.
	if e = os.WriteFile(filepath.Join(work, "manifest-service.json"), manifest, 0600); e != nil {
		t.Fatal(e)
	}
}

// Run the same CLI and readback path with a real foreground deployment.
// The Windows-only test additionally checks SCM and service-owned assets.
func TestDeploymentCopy(t *testing.T) {
	tool, host, other := os.Getenv("FONS_F3_TOOL"), os.Getenv("FONS_F3_HOST"), os.Getenv("FONS_F3_PREVIOUS")
	if tool == "" || host == "" || other == "" {
		t.Skip("requires F3 executable fixtures")
	}
	root := t.TempDir()
	shell := readBuild(t, "web")
	cfg, e := Init(t.Context(), root, Config{App: "service", Driver: "sqlite", Tasks: true, Events: true, RuntimeDir: shell.Path, RuntimePin: shell.Release})
	if e != nil {
		t.Fatal(e)
	}
	o, stop := start(t, root, cfg)
	o.call("task.grant", args{"expected_revision": "1", "expires_at_ms": decimal(time.Now().Add(time.Hour).UnixMilli())})
	task := o.call("task.submit", args{"idempotency_key": "one"})
	o.save("doc", "0", "before")
	o.wait("task.get", task, "state", "succeeded")
	o.wait("event.status", args{"source_id": "primary"}, "acknowledged_sequence", "1")
	stop()
	var step uint32
	deploymentCopy(t, &step, t.TempDir(), root, tool, host, other, shell.Release, task)
}
