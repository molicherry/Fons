//go:build windows && fons_recovery && fons_data && fons_web

package workspace

import (
	"bufio"
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"

	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/local"
	"fons.dev/fons/internal/storage/sqlite"
)

func TestNativeSCM(t *testing.T) {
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
	root := filepath.Join(dir, "state")
	shell := readBuild(t, "web")
	cfg, e := Init(ctx, root, Config{App: "service", Driver: "sqlite", Tasks: true, Events: true, RuntimeDir: shell.Path, RuntimePin: shell.Release})
	if e != nil {
		t.Fatal(e)
	}
	h, e := open(ctx, root, cfg, false, "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	address := h.web.listener.Addr().String()
	o := operator{t, h}
	o.call("task.grant", args{"expected_revision": "1", "expires_at_ms": decimal(time.Now().Add(time.Hour).UnixMilli())})
	task := o.call("task.submit", args{"idempotency_key": "one"})
	o.save("doc", "0", "before")
	h.close()
	m, e := mgr.Connect()
	if e != nil {
		t.Fatal(e)
	}
	defer m.Disconnect()
	name := "FonsTest-" + core.Identity()
	// A private service SID gets access only to the throw-away state.
	installed, e := m.CreateService(name, exe, mgr.Config{
		StartType: mgr.StartManual, ErrorControl: mgr.ErrorNormal, ServiceStartName: `NT AUTHORITY\LocalService`,
		SidType: windows.SERVICE_SID_TYPE_UNRESTRICTED,
	}, "-name", name, "-root", root, "-listen", address)
	if e != nil {
		t.Fatal("temporary service registration", e)
	}
	defer func() {
		if st, e := installed.Query(); e == nil && st.State != svc.Stopped {
			_, _ = installed.Control(svc.Stop)
			deadline := time.Now().Add(10 * time.Second)
			for time.Now().Before(deadline) {
				st, e = installed.Query()
				if e != nil || st.State == svc.Stopped {
					break
				}
				time.Sleep(100 * time.Millisecond)
			}
		}
		if e := installed.Delete(); e != nil {
			t.Error("temporary service removal", e)
		}
		if e := installed.Close(); e != nil {
			t.Error(e)
		}
	}()
	sid, _, _, e := windows.LookupSID("", `NT SERVICE\`+name)
	if e != nil {
		t.Fatal("service SID", e)
	}
	principal := "*" + sid.String()
	acl(dir, "/grant", principal+":(OI)(CI)(RX)")
	acl(exe, "/grant", principal+":(RX)")
	acl(root, "/grant", principal+":(OI)(CI)(M)", "/T")
	// The instance sidecar deliberately does not inherit the root DACL.
	acl(Location(root)+".lock", "/grant", principal+":(M)")
	wait := func(want svc.State, limit time.Duration) {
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
	url := sqlite.FileURL(Location(root))
	db, e := sql.Open("sqlite", url.String())
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	durations := []int64{}
	for i := range 2 {
		if e = installed.Start(); e != nil {
			t.Fatal(e)
		}
		wait(svc.Running, 20*time.Second)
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
		wait(svc.Stopped, 5*time.Second)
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
	fresh, stop := start(t, root, cfg)
	if fresh.call("task.get", task)["state"] != "succeeded" || fresh.call("execution.status", args{})["task_effects"] != "1" || fresh.call("execution.status", args{})["event_effects"] != "1" {
		t.Fatal("state after SCM restart")
	}
	stop()
	report, e := json.MarshalIndent(args{"passed": true, "controller": "SCM", "account": "LocalService", "stops_ms": durations, "busy_sqlite": true, "overlap": false, "pinned_shell": true, "incomplete_http_request": true, "listener_released": true, "lock_released": true, "task_effects": 1, "event_effects": 1}, "", "  ")
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(os.Getenv("FONS_F3_REPORT"), "scm.json"), append(report, '\n'), 0600); e != nil {
		t.Fatal(e)
	}
}
