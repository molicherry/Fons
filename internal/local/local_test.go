package local

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func shortDirectory(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "fons-local-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func TestLockProcessHelper(t *testing.T) {
	if os.Getenv("FONS_LOCAL_LOCK_HELPER") != "1" {
		return
	}
	lock, err := Acquire(os.Args[len(os.Args)-1])
	if errors.Is(err, ErrLocked) {
		os.Exit(17)
	}
	if err != nil {
		os.Exit(18)
	}
	_ = lock.Close()
	os.Exit(0)
}

func runLockHelper(t *testing.T, path string, want int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestLockProcessHelper$", "--", path)
	cmd.Env = append(os.Environ(), "FONS_LOCAL_LOCK_HELPER=1")
	err := cmd.Run()
	got := 0
	if err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			t.Fatal(err)
		}
		got = exit.ExitCode()
	}
	if got != want {
		t.Fatalf("helper exit=%d, want %d", got, want)
	}
}

func TestFixedSlotCrossProcessAndRestart(t *testing.T) {
	dir := shortDirectory(t)
	database := filepath.Join(dir, "app.sqlite")
	lock, err := Acquire(database)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if _, err := Acquire(filepath.Join(dir, ".", "app.sqlite")); !errors.Is(err, ErrLocked) {
		t.Fatalf("same-process alias acquired slot: %v", err)
	}
	runLockHelper(t, database, 17)
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	if err := lock.Close(); err != nil {
		t.Fatalf("Close must be idempotent: %v", err)
	}
	runLockHelper(t, database, 0)
	if _, err := os.Stat(database + ".lock"); err != nil {
		t.Fatalf("lock sidecar must remain after release: %v", err)
	}
}

func TestAuthenticatedChannelRoundTrip(t *testing.T) {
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
	if _, err := lock.Listen(); err == nil {
		t.Fatal("second management listener accepted")
	}
	server := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			server <- err
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
		var request [4]byte
		if _, err := io.ReadFull(conn, request[:]); err != nil {
			server <- err
			return
		}
		_, err = conn.Write(request[:])
		server <- err
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	conn, err := Dial(ctx, database)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := conn.Write([]byte("ping")); err != nil {
		t.Fatal(err)
	}
	var response [4]byte
	if _, err := io.ReadFull(conn, response[:]); err != nil || string(response[:]) != "ping" {
		t.Fatalf("echo=%q err=%v", response[:], err)
	}
	if err := <-server; err != nil {
		t.Fatal(err)
	}
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := lock.Listen(); err == nil {
		t.Fatal("closed lock acquired listener")
	}
}

func TestPublishIsImmutableUnderConcurrentPublishers(t *testing.T) {
	dir := shortDirectory(t)
	path := filepath.Join(dir, "bootstrap.json")
	const publishers = 8
	errorsCh := make(chan error, publishers)
	var wg sync.WaitGroup
	for i := 0; i < publishers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errorsCh <- PublishFile(path, []byte(`{"app_id":"example"}`), 0o600)
		}()
	}
	wg.Wait()
	close(errorsCh)
	winners := 0
	for err := range errorsCh {
		if err == nil {
			winners++
		} else if !os.IsExist(err) {
			t.Fatalf("unexpected publication failure: %v", err)
		}
	}
	if winners != 1 {
		t.Fatalf("published %d winners, want exactly one", winners)
	}
	if err := PublishFile(path, []byte("overwritten"), 0o600); !os.IsExist(err) {
		t.Fatalf("replacement must fail: %v", err)
	}
	bytes, err := os.ReadFile(path)
	if err != nil || string(bytes) != `{"app_id":"example"}` {
		t.Fatalf("published contents=%q err=%v", bytes, err)
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 1 {
		t.Fatalf("staging files leaked: %v %v", files, err)
	}
}
