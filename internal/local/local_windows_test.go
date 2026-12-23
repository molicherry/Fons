//go:build windows

package local

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestWindowsSlotAliasesAndHardlinks(t *testing.T) {
	dir := shortDirectory(t)
	real := filepath.Join(dir, "MixedCase")
	if err := os.Mkdir(real, 0700); err != nil {
		t.Fatal(err)
	}
	database := filepath.Join(real, "App.sqlite")
	lock, err := Acquire(database)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if _, err := Acquire(strings.ToUpper(database)); !errors.Is(err, ErrLocked) {
		t.Fatalf("case alias bypassed fixed storage slot: %v", err)
	}
	junction := filepath.Join(dir, "junction")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if output, err := exec.CommandContext(ctx, "cmd.exe", "/d", "/c", "mklink", "/J", junction, real).CombinedOutput(); err != nil {
		t.Fatalf("create required junction fixture: %v\n%s", err, output)
	}
	defer os.Remove(junction)
	if _, err := Acquire(filepath.Join(junction, "App.sqlite")); !errors.Is(err, ErrLocked) {
		t.Fatalf("directory junction bypassed fixed storage slot: %v", err)
	}
	if err := os.WriteFile(database, nil, 0600); err != nil {
		t.Fatal(err)
	}
	hardlink := filepath.Join(dir, "hard.sqlite")
	if err := os.Link(database, hardlink); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{database, hardlink} {
		if other, err := Acquire(path); err == nil {
			_ = other.Close()
			t.Fatalf("hard-linked database accepted: %s", path)
		} else if !strings.Contains(err.Error(), "hard-linked") {
			t.Fatalf("wrong hard-link rejection: %v", err)
		}
	}
}

func TestWindowsHeldLockCannotBeDeletedOrReplaced(t *testing.T) {
	dir := shortDirectory(t)
	lock, err := Acquire(filepath.Join(dir, "app.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	path := lock.Database() + ".lock"
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err == nil {
		t.Fatal("held lock allowed deletion")
	}
	replacement := filepath.Join(dir, "replacement")
	if err := os.WriteFile(replacement, []byte("replacement"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(replacement, path); err == nil {
		t.Fatal("held lock allowed replacement")
	}
	after, err := os.Stat(path)
	if err != nil || !os.SameFile(before, after) {
		t.Fatalf("held lock identity changed: %v", err)
	}
	if other, err := Acquire(lock.Database()); !errors.Is(err, ErrLocked) {
		if other != nil {
			_ = other.Close()
		}
		t.Fatalf("failed replacement lost exclusion: %v", err)
	}
}

func TestWindowsPublicationWithOccupiedDestination(t *testing.T) {
	dir := shortDirectory(t)
	final := filepath.Join(dir, "bootstrap.json")
	if err := PublishFile(final, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	name, err := windows.UTF16PtrFromString(final)
	if err != nil {
		t.Fatal(err)
	}
	// Explicitly omit delete sharing: native publication must neither replace an
	// occupied target nor report success because its staging data was synced.
	handle, err := windows.CreateFile(name, windows.GENERIC_READ,
		windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(handle)
	if err := PublishFile(final, []byte("replacement"), 0600); err == nil {
		t.Fatal("publication replaced an occupied destination")
	}
	data, err := os.ReadFile(final)
	if err != nil || string(data) != "original" {
		t.Fatalf("occupied destination changed: data=%q err=%v", data, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != "bootstrap.json" {
		t.Fatalf("failed publication leaked staging files: %v err=%v", entries, err)
	}
}

func TestWindowsPipeExplicitACLAndCrossAccountDenial(t *testing.T) {
	username := os.Getenv("FONS_WINDOWS_TEST_USERNAME")
	password := os.Getenv("FONS_WINDOWS_TEST_PASSWORD")
	if username == "" || password == "" {
		t.Fatal("blocked: native cross-account test requires the ordinary local account prepared by the Windows CI job")
	}
	current, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	token := windowsTestLogon(t, username, password)
	defer token.Close()
	other, err := token.GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	if current.User.Sid.Equals(other.User.Sid) || other.User.Sid.IsWellKnown(windows.WinLocalSystemSid) {
		t.Fatal("cross-account fixture must have a different, non-SYSTEM SID")
	}
	groups, err := token.GetTokenGroups()
	if err != nil {
		t.Fatal(err)
	}
	for _, group := range groups.AllGroups() {
		if group.Sid.IsWellKnown(windows.WinBuiltinAdministratorsSid) {
			t.Fatal("cross-account fixture must be an ordinary non-administrator account")
		}
	}
	database := filepath.Join(shortDirectory(t), "app.sqlite")
	lock, err := Acquire(database)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	listener, err := lock.Listen()
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	accepted := make(chan net.Conn, 1)
	acceptError := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			acceptError <- err
			return
		}
		accepted <- conn
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	client, err := Dial(ctx, database)
	if err != nil {
		t.Fatalf("same-account positive control failed: %v", err)
	}
	defer client.Close()
	var server net.Conn
	select {
	case server = <-accepted:
		defer server.Close()
	case err := <-acceptError:
		t.Fatal(err)
	case <-ctx.Done():
		t.Fatal("same-account pipe was not accepted")
	}
	file, ok := server.(interface{ Fd() uintptr })
	if !ok {
		t.Fatal("accepted native pipe lacks an OS handle")
	}
	sd, err := windows.GetSecurityInfo(windows.Handle(file.Fd()), windows.SE_KERNEL_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	dacl, _, err := sd.DACL()
	if err != nil || dacl == nil || dacl.AceCount != 2 {
		t.Fatalf("pipe must have exactly its two explicit account/SYSTEM grants: %v", err)
	}
	seenAccount, seenSystem := false, false
	for i := uint32(0); i < uint32(dacl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, i, &ace); err != nil {
			t.Fatal(err)
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || ace.Mask == 0 {
			t.Fatal("unexpected pipe ACL entry")
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		switch {
		case sid.Equals(current.User.Sid):
			seenAccount = true
		case sid.IsWellKnown(windows.WinLocalSystemSid):
			seenSystem = true
		default:
			t.Fatal("pipe grants an identity outside its account/SYSTEM boundary")
		}
	}
	if !seenAccount || !seenSystem {
		t.Fatal("pipe ACL is missing account or SYSTEM grant")
	}
	// Free the positive-control instance before the second account opens it. The
	// denial must come from access checks, not from an instance being busy.
	_ = client.Close()
	_ = server.Close()
	// A pending native accept provides an available instance for the negative
	// control; the wrapper's SID check is additional to the kernel ACL.
	go func() {
		conn, err := listener.Accept()
		if err == nil {
			_ = conn.Close()
		}
	}()
	name, err := windows.UTF16PtrFromString(Endpoint(lock.Database()))
	if err != nil {
		t.Fatal(err)
	}
	// Wait on the kernel's availability condition, so PIPE_BUSY cannot be
	// mistaken for authorization denial if Accept has not created its instance.
	available, _, waitErr := windows.NewLazySystemDLL("kernel32.dll").NewProc("WaitNamedPipeW").Call(uintptr(unsafe.Pointer(name)), 5000)
	runtime.KeepAlive(name)
	if available == 0 {
		t.Fatalf("negative control pipe instance was not available: %v", waitErr)
	}
	impersonatedOpenDenied(t, token, name, windows.GENERIC_READ|windows.GENERIC_WRITE)
}

func windowsTestLogon(t *testing.T, username, password string) windows.Token {
	t.Helper()
	user, err := windows.UTF16PtrFromString(username)
	if err != nil {
		t.Fatal("invalid test account username")
	}
	domain, _ := windows.UTF16PtrFromString(".")
	secret, err := windows.UTF16PtrFromString(password)
	if err != nil {
		t.Fatal("invalid test account password encoding")
	}
	var token windows.Token
	proc := windows.NewLazySystemDLL("advapi32.dll").NewProc("LogonUserW")
	// LOGON32_LOGON_INTERACTIVE=2, LOGON32_PROVIDER_DEFAULT=0.
	ok, _, callErr := proc.Call(uintptr(unsafe.Pointer(user)), uintptr(unsafe.Pointer(domain)), uintptr(unsafe.Pointer(secret)), 2, 0, uintptr(unsafe.Pointer(&token)))
	runtime.KeepAlive(user)
	runtime.KeepAlive(domain)
	runtime.KeepAlive(secret)
	if ok == 0 {
		t.Fatalf("blocked: could not log on the provisioned ordinary test account: %v", callErr)
	}
	return token
}

func impersonatedOpenDenied(t *testing.T, token windows.Token, path *uint16, access uint32) {
	t.Helper()
	advapi := windows.NewLazySystemDLL("advapi32.dll")
	impersonate := advapi.NewProc("ImpersonateLoggedOnUser")
	revert := advapi.NewProc("RevertToSelf")
	// CreateFile must execute on the impersonated OS thread. A net dial helper
	// could move work to another goroutine and accidentally test the Host SID.
	runtime.LockOSThread()
	ok, _, err := impersonate.Call(uintptr(token))
	if ok == 0 {
		runtime.UnlockOSThread()
		t.Fatalf("blocked: cannot impersonate test account: %v", err)
	}
	handle, openErr := windows.CreateFile(path, access,
		0, nil, windows.OPEN_EXISTING, 0, 0)
	runtime.KeepAlive(path)
	if openErr == nil {
		_ = windows.CloseHandle(handle)
	}
	ok, _, revertErr := revert.Call()
	if ok == 0 {
		// Do not unlock an impersonated thread back into the Go scheduler. Goexit
		// retires this still-locked OS thread when the test goroutine terminates.
		t.Fatalf("could not revert the test impersonation: %v", revertErr)
	}
	runtime.UnlockOSThread()
	if !errors.Is(openErr, windows.ERROR_ACCESS_DENIED) {
		t.Fatalf("ordinary other-account access must fail ACCESS_DENIED, got %v", openErr)
	}
}
