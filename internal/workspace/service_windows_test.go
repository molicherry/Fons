//go:build windows && fons_recovery && fons_data && fons_web

package workspace

import (
	"bufio"
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"

	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/local"
	"fons.dev/fons/internal/plugin/artifact"
	rec "fons.dev/fons/internal/recovery"
	"fons.dev/fons/internal/storage/sqlite"
)

// Test-only controller counterpart. SCM starts this copy of the test
// binary as the actual deployment identity. Only it may publish or read
// the protected artifact directory. It retains no open Host while idle.
type scmSetup struct {
	t        *testing.T
	dir, pin string
}

func (f scmSetup) Execute(_ []string, requests <-chan svc.ChangeRequest, changes chan<- svc.Status) (bool, uint32) {
	changes <- svc.Status{State: svc.StartPending, WaitHint: 15000, CheckPoint: 1}
	user, e := windows.GetCurrentProcessToken().GetTokenUser()
	if e != nil || !user.User.Sid.IsWellKnown(windows.WinLocalServiceSid) {
		return true, 51
	}
	root := filepath.Join(f.dir, "state")
	private := filepath.Join(root, "web")
	if _, e = os.Lstat(private); !errors.Is(e, os.ErrNotExist) {
		return true, 52
	}
	defer os.RemoveAll(private)
	ctx := f.t.Context()
	cfg, e := Init(ctx, root, Config{App: "service", Driver: "sqlite", Tasks: true, Events: true, RuntimeDir: filepath.Join(f.dir, "shell"), RuntimePin: f.pin})
	if e != nil {
		return true, 53
	}
	var task args
	if !f.t.Run("seed", func(t *testing.T) {
		h, e := open(t.Context(), root, cfg, false, "127.0.0.1:0")
		if e != nil {
			t.Fatal(e)
		}
		defer h.close()
		o := operator{t, h}
		o.call("task.grant", args{"expected_revision": "1", "expires_at_ms": decimal(time.Now().Add(time.Hour).UnixMilli())})
		task = o.call("task.submit", args{"idempotency_key": "one"})
		o.save("doc", "0", "before")
	}) {
		return true, 54
	}
	running := svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	changes <- running
	timer := time.NewTimer(2 * time.Minute)
	defer timer.Stop()
	for {
		select {
		case <-timer.C:
			return true, 55
		case req, ok := <-requests:
			if !ok {
				return true, 56
			}
			if req.Cmd == svc.Interrogate {
				changes <- running
			}
			if req.Cmd != svc.Stop && req.Cmd != svc.Shutdown {
				continue
			}
			changes <- svc.Status{State: svc.StopPending, WaitHint: 20000, CheckPoint: 1}
			if !f.t.Run("readback", func(t *testing.T) {
				h, e := open(t.Context(), root, cfg, false, "127.0.0.1:0")
				if e != nil {
					t.Fatal(e)
				}
				defer h.close()
				fresh := operator{t, h}
				status := fresh.call("execution.status", args{})
				if fresh.call("task.get", task)["state"] != "succeeded" || status["task_effects"] != "1" || status["event_effects"] != "1" {
					t.Fatal("state after SCM restart")
				}
			}) {
				return true, 57
			}
			step := uint32(58)
			if !f.t.Run("offline", func(t *testing.T) {
				deploymentCopy(t, &step, filepath.Join(f.dir, "offline"), root,
					filepath.Join(f.dir, "recovery.exe"), filepath.Join(f.dir, "service.exe"),
					filepath.Join(f.dir, "workspace.exe"), f.pin, task)
			}) {
				return true, step
			}
			return false, 0
		}
	}
}

func TestNativeSCM(t *testing.T) {
	if params := flag.Args(); len(params) == 3 && params[0] == "fixture" {
		exe, e := os.Executable()
		if e != nil {
			t.Fatal(e)
		}
		dir := filepath.Dir(exe)
		if filepath.Base(exe) != "setup.exe" || !strings.HasPrefix(filepath.Base(dir), "FonsTest-") || !artifact.IsRelease(params[2]) {
			t.Fatal("invalid test fixture")
		}
		if e = svc.Run(params[1], scmSetup{t, dir, params[2]}); e != nil {
			t.Fatal(e)
		}
		return
	}
	binary := os.Getenv("FONS_F3_SERVICE")
	if binary == "" {
		t.Skip("requires opt-in temporary SCM service on an isolated Windows host")
	}
	ctx := t.Context()
	base := os.Getenv("ProgramData")
	if !filepath.IsAbs(base) || !filepath.IsAbs(binary) {
		t.Fatal("expected absolute paths")
	}
	dir, e := os.MkdirTemp(base, "FonsTest-")
	if e != nil {
		t.Fatal(e)
	}
	defer func() {
		if e := os.RemoveAll(dir); e != nil {
			t.Error("service fixture cleanup", e)
		}
	}()
	acl := func(args ...string) {
		t.Helper()
		p := exec.CommandContext(ctx, filepath.Join(os.Getenv("SystemRoot"), "System32", "icacls.exe"), args...)
		if e := p.Run(); e != nil {
			t.Fatal("temporary service ACL", e)
		}
	}
	user, e := windows.GetCurrentProcessToken().GetTokenUser()
	if e != nil {
		t.Fatal(e)
	}
	acl(dir, "/inheritance:r", "/grant:r", "*"+user.User.Sid.String()+":(OI)(CI)(F)", "*S-1-5-18:(OI)(CI)(F)")
	exe := filepath.Join(dir, "service.exe")
	if e = os.WriteFile(exe, fileBytes(t, binary), 0700); e != nil {
		t.Fatal(e)
	}
	for name, env := range map[string]string{"recovery.exe": "FONS_F3_TOOL", "workspace.exe": "FONS_F3_HOST"} {
		path := os.Getenv(env)
		if !filepath.IsAbs(path) {
			t.Fatal("missing offline fixture", env)
		}
		if e = os.WriteFile(filepath.Join(dir, name), fileBytes(t, path), 0700); e != nil {
			t.Fatal(e)
		}
	}
	offline := filepath.Join(dir, "offline")
	if e = os.Mkdir(offline, 0700); e != nil {
		t.Fatal(e)
	}
	root := filepath.Join(dir, "state")
	shell := readBuild(t, "web")
	setupExe := filepath.Join(dir, "setup.exe")
	self, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(setupExe, fileBytes(t, self), 0700); e != nil {
		t.Fatal(e)
	}
	if e = os.CopyFS(filepath.Join(dir, "shell"), os.DirFS(shell.Path)); e != nil {
		t.Fatal(e)
	}
	if e = os.Mkdir(root, 0700); e != nil {
		t.Fatal(e)
	}
	// Pre-create only the sidecar to let the controller check the real
	// instance lock independently. This does not create a database.
	g, e := local.Acquire(Location(root))
	if e != nil {
		t.Fatal(e)
	}
	if e = g.Close(); e != nil {
		t.Fatal(e)
	}
	listen, e := net.Listen("tcp4", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	address := listen.Addr().String()
	if e = listen.Close(); e != nil {
		t.Fatal(e)
	}
	m, e := mgr.Connect()
	if e != nil {
		t.Fatal(e)
	}
	defer m.Disconnect()
	register := func(name, path string, argv ...string) *mgr.Service {
		t.Helper()
		installed, e := m.CreateService(name, path, mgr.Config{
			StartType: mgr.StartManual, ErrorControl: mgr.ErrorNormal, ServiceStartName: `NT AUTHORITY\LocalService`,
			SidType: windows.SERVICE_SID_TYPE_UNRESTRICTED,
		}, argv...)
		if e != nil {
			t.Fatal("temporary service registration", e)
		}
		return installed
	}
	removeService := func(installed *mgr.Service) {
		t.Helper()
		if st, e := installed.Query(); e == nil && st.State != svc.Stopped {
			_, _ = installed.Control(svc.Stop)
			deadline := time.Now().Add(12 * time.Second)
			for time.Now().Before(deadline) {
				st, e = installed.Query()
				if e != nil || st.State == svc.Stopped {
					break
				}
				time.Sleep(100 * time.Millisecond)
			}
		}
		if e := installed.Delete(); e != nil {
			t.Error("service removal", e)
		}
		if e := installed.Close(); e != nil {
			t.Error(e)
		}
	}
	name := "FonsTest-" + core.Identity()
	setupName := name + "-setup"
	setup := register(setupName, setupExe, "-test.run=^TestNativeSCM$", "fixture", setupName, shell.Release)
	defer removeService(setup)
	installed := register(name, exe, "-name", name, "-root", root, "-listen", address)
	defer removeService(installed)
	for _, id := range []string{name, setupName} {
		sid, _, _, e := windows.LookupSID("", `NT SERVICE\`+id)
		if e != nil {
			t.Fatal("service SID", e)
		}
		principal := "*" + sid.String()
		acl(dir, "/grant", principal+":(OI)(CI)(RX)")
		acl(root, "/grant", principal+":(OI)(CI)(M)")
		acl(Location(root)+".lock", "/grant", principal+":(M)")
		if id == setupName {
			acl(offline, "/grant", principal+":(OI)(CI)(M)")
		}
	}
	wait := func(installed *mgr.Service, want svc.State, limit time.Duration) {
		t.Helper()
		end := time.Now().Add(limit)
		for time.Now().Before(end) {
			st, e := installed.Query()
			if e != nil {
				t.Fatal(e)
			}
			if st.State == svc.Stopped && (want != svc.Stopped || st.Win32ExitCode != 0 || st.ServiceSpecificExitCode != 0) {
				t.Fatalf("SCM exit win32=%d service=%d", st.Win32ExitCode, st.ServiceSpecificExitCode)
			}
			if st.State == want {
				return
			}
			time.Sleep(25 * time.Millisecond)
		}
		t.Fatal("SCM transition deadline", want)
	}
	if e = setup.Start(); e != nil {
		t.Fatal(e)
	}
	wait(setup, svc.Running, 20*time.Second)
	if _, e = artifact.LoadFlat(ctx, filepath.Join(root, "web"), shell.Release); e == nil {
		t.Fatal("controller could load private service artifacts")
	}
	// A worker can hold the writer lock when the controller prepares the
	// busy-stop case. Bound only this fixture's lock acquisition. Keep
	// BEGIN IMMEDIATE and ROLLBACK on one connection across the SCM call.
	url := sqlite.FileURL(Location(root))
	query := url.Query()
	query.Set("mode", "rw")
	query.Add("_pragma", "busy_timeout(1000)")
	url.RawQuery = query.Encode()
	pool, e := sql.Open("sqlite", url.String())
	if e != nil {
		t.Fatal(e)
	}
	defer pool.Close()
	db, e := pool.Conn(ctx)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	var timeout int
	if e = db.QueryRowContext(ctx, "PRAGMA busy_timeout").Scan(&timeout); e != nil || timeout != 1000 {
		t.Fatal("SCM controller busy timeout", timeout, e)
	}
	durations := []int64{}
	for i := range 2 {
		if e = installed.Start(); e != nil {
			t.Fatal(e)
		}
		wait(installed, svc.Running, 20*time.Second)
		if g, e := local.Acquire(Location(root)); !errors.Is(e, local.ErrLocked) {
			if g != nil {
				g.Close()
			}
			t.Fatal("service not holding the instance lock", e)
		}
		deadline := time.Now().Add(8 * time.Second)
		for {
			var n int
			e = db.QueryRowContext(ctx, "SELECT increments+(SELECT COALESCE(SUM(saved),0) FROM example_event_counts) FROM example_counter").Scan(&n)
			if e == nil && n == 2 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("service task or event failed", e, n)
			}
			time.Sleep(50 * time.Millisecond)
		}
		// Prove this running service owns a live connection to the pinned
		// shell before leaving the next header incomplete on the same socket.
		browser, e := net.DialTimeout("tcp4", address, 3*time.Second)
		if e != nil {
			t.Fatal(e)
		}
		defer browser.Close()
		if e = browser.SetDeadline(time.Now().Add(3 * time.Second)); e != nil {
			t.Fatal(e)
		}
		req, e := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+address+"/", nil)
		if e != nil {
			t.Fatal(e)
		}
		if e = req.Write(browser); e != nil {
			t.Fatal(e)
		}
		reader := bufio.NewReader(browser)
		res, e := http.ReadResponse(reader, req)
		if e != nil {
			t.Fatal(e)
		}
		body, e := io.ReadAll(io.LimitReader(res.Body, 65536))
		res.Body.Close()
		if e != nil || res.StatusCode != http.StatusOK || res.Close || !bytes.Contains(body, []byte("/assets/plugins/"+shell.Release+"/shell.js")) {
			t.Fatal("SCM shell not ready", e)
		}
		if _, e = browser.Write([]byte("GET / HTTP/1.1\r\nHost: " + address + "\r\n")); e != nil {
			t.Fatal(e)
		}
		if e = browser.SetDeadline(time.Time{}); e != nil {
			t.Fatal(e)
		}
		if i == 0 {
			if _, e = db.ExecContext(ctx, "BEGIN IMMEDIATE"); e != nil {
				t.Fatal(e)
			}
			time.Sleep(400 * time.Millisecond)
		}
		started := time.Now()
		if _, e = installed.Control(svc.Stop); e != nil {
			t.Fatal(e)
		}
		if i == 0 {
			time.Sleep(150 * time.Millisecond)
			if _, e = db.ExecContext(ctx, "ROLLBACK"); e != nil {
				t.Fatal(e)
			}
		}
		wait(installed, svc.Stopped, 5*time.Second)
		elapsed := time.Since(started).Milliseconds()
		if elapsed > 5000 {
			t.Fatal("SCM stop exceeded budget", elapsed)
		}
		if e = browser.SetReadDeadline(time.Now().Add(time.Second)); e != nil {
			t.Fatal(e)
		}
		if _, e = reader.ReadByte(); !errors.Is(e, io.EOF) && !errors.Is(e, windows.WSAECONNRESET) {
			t.Fatal("incomplete request was answered or remained open", e)
		}
		browser.Close()
		if c, err := net.DialTimeout("tcp4", address, 4*time.Second); err == nil {
			c.Close()
			t.Fatal("service retained HTTP listener")
		} else if !errors.Is(err, windows.WSAECONNREFUSED) {
			t.Fatal("listener close not confirmed", err)
		}
		released, err := local.Acquire(Location(root))
		if err != nil {
			t.Fatal("service retained lock", err)
		}
		if e := released.Close(); e != nil {
			t.Fatal(e)
		}
		durations = append(durations, elapsed)
		missing(t, filepath.Join(root, diagnosticName))
	}
	if e = db.Close(); e != nil {
		t.Fatal(e)
	}
	if e = pool.Close(); e != nil {
		t.Fatal(e)
	}
	if _, e = setup.Control(svc.Stop); e != nil {
		t.Fatal(e)
	}
	wait(setup, svc.Stopped, 20*time.Second)
	missing(t, filepath.Join(offline, "set"))
	missing(t, filepath.Join(offline, "branch"))
	manifest := fileBytes(t, filepath.Join(offline, "manifest-service.json"))
	if e = os.WriteFile(filepath.Join(os.Getenv("FONS_F3_REPORT"), "manifest-service.json"), manifest, 0600); e != nil {
		t.Fatal(e)
	}
	report, e := json.MarshalIndent(args{
		"passed": true, "controller": "SCM", "account": "LocalService", "stops_ms": durations,
		"controller_busy_timeout_ms": timeout, "busy_sqlite": true, "overlap": false, "pinned_shell": true, "service_owned": true,
		"other_account_denied": true, "incomplete_http_request": true, "listener_released": true,
		"lock_released": true, "task_effects": 1, "event_effects": 1,
		"service_manifest": rec.Digest(manifest), "foreground_mismatch_denied": true,
		"recovered_revision": 1, "private_copies_removed": true,
	}, "", "  ")
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(os.Getenv("FONS_F3_REPORT"), "scm.json"), append(report, '\n'), 0600); e != nil {
		t.Fatal(e)
	}
}
