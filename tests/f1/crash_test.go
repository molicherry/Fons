//go:build linux

package f1_test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fons.dev/fons/examples/headless"
	"fons.dev/fons/internal/control"
	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/local"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/storage/sqlite"
)

type crashCheckpoint struct {
	OperationID string `json:"operation_id"`
	Epoch       string `json:"host_epoch"`
}

// Only the test executable composes a checkpoint. The production CLI has no
// environment variable or RPC that can inject faults into an application.
func TestF1CrashBeforeCommitHelper(t *testing.T) {
	path := os.Getenv("FONS_F1_CRASH_HELPER_DATABASE")
	if path == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	lock, err := local.Acquire(path)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	db, err := sqlite.Open(ctx, lock.Database(), "crash-app", true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ms := append(sqlite.ControlMigrations(), headless.Migrations()...)
	if err = db.Migrate(ctx, db.Ownership().HostEpoch, ms); err != nil {
		t.Fatal(err)
	}
	repo := sqlite.NewControl(db)
	if err = repo.Seed(ctx, control.Seed{Modules: []control.ModuleSeed{{ID: headless.ModuleID, Release: "test-crash-release", ContractVersion: "1.0.0", Config: json.RawMessage(`{}`)}}, Bindings: []control.BindingSeed{{ID: headless.ExtensionID, ContractVersion: "1.0.0", ProviderID: headless.ProviderID}}, Windows: []control.WindowSeed{{CommandID: headless.CommandID, RetryWindowMS: headless.RetryWindowMS}}}); err != nil {
		t.Fatal(err)
	}
	w, err := repo.Window(ctx, nil, headless.CommandID)
	if err != nil {
		t.Fatal(err)
	}
	op := fmt.Sprintf("%s.%013d.%s", w.WindowEpoch, time.Now().UnixMilli(), strings.Repeat("a", 32))
	engine, err := core.NewEngine(db, repo, headless.NewCommand(), core.Options{Queries: headless.Queries(), Repositories: headless.Repositories(), IdempotencyScope: "deployment:local", Policy: func(context.Context, string, json.RawMessage) error { return nil }, Checkpoint: func(ctx context.Context, point string) error {
		if point == "before-commit" {
			if e := json.NewEncoder(os.Stdout).Encode(crashCheckpoint{op, db.Ownership().HostEpoch}); e != nil {
				return e
			}
			var byte [1]byte
			_, e := os.Stdin.Read(byte[:])
			if e == nil {
				return fmt.Errorf("parent unexpectedly released crash checkpoint")
			}
			return e
		}
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	engine.SetReady(true)
	_, err = engine.Invoke(ctx, op, json.RawMessage(`{"record_id":"r-1","expected_revision":"0","text":"  ab中 c  "}`))
	t.Fatalf("crash checkpoint escaped: %v", err)
}

func TestF1ProcessKilledWithFactAndReceiptStillUncommitted(t *testing.T) {
	dir, err := os.MkdirTemp("", "f1-crash-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "app.sqlite")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestF1CrashBeforeCommitHelper$")
	cmd.Env = append(os.Environ(), "FONS_F1_CRASH_HELPER_DATABASE="+path)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stdin.Close()
	cmd.Stderr = os.Stderr
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	waited := false
	defer func() {
		_ = cmd.Process.Kill()
		if !waited {
			<-done
		}
	}()
	checkpoint := make(chan crashCheckpoint, 1)
	parseError := make(chan error, 1)
	go func() {
		var c crashCheckpoint
		e := json.NewDecoder(bufio.NewReader(stdout)).Decode(&c)
		if e != nil {
			parseError <- e
		} else {
			checkpoint <- c
		}
	}()
	var at crashCheckpoint
	select {
	case at = <-checkpoint:
	case e := <-parseError:
		t.Fatal(e)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	// The checkpoint occurs only after both writes are made in the same open
	// SQLite transaction, while the process still owns the fixed physical slot.
	if l, e := local.Acquire(path); e == nil {
		l.Close()
		t.Fatal("second writer acquired a live slot")
	}
	if err = cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if e := <-done; e == nil {
		t.Fatal("child was not killed")
	}
	waited = true
	lock, err := local.Acquire(path)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	db, err := sqlite.Open(ctx, lock.Database(), "crash-app", false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if db.Ownership().HostEpoch == at.Epoch {
		t.Fatal("restart reused killed process epoch")
	}
	if err = db.Migrate(ctx, db.Ownership().HostEpoch, append(sqlite.ControlMigrations(), headless.Migrations()...)); err != nil {
		t.Fatal(err)
	}
	assert := func(want int) {
		t.Helper()
		err := db.Read(ctx, func(ctx context.Context, tx storage.Tx) error {
			for _, table := range []string{"example_transform_records", "fons_command_receipts"} {
				var count int
				if e := tx.QueryRow(ctx, "SELECT count(*) FROM "+table).Scan(&count); e != nil {
					return e
				}
				if count != want {
					return fmt.Errorf("%s rows=%d want=%d", table, count, want)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	assert(0)
	engine, err := core.NewEngine(db, sqlite.NewControl(db), headless.NewCommand(), core.Options{Queries: headless.Queries(), Repositories: headless.Repositories(), IdempotencyScope: "deployment:local", Policy: func(context.Context, string, json.RawMessage) error { return nil }})
	if err != nil {
		t.Fatal(err)
	}
	engine.SetReady(true)
	result, err := engine.Invoke(ctx, at.OperationID, json.RawMessage(`{"record_id":"r-1","expected_revision":"0","text":"  ab中 c  "}`))
	if err != nil {
		t.Fatal(err)
	}
	var value record
	if err = json.Unmarshal(result.Value, &value); err != nil {
		t.Fatal(err)
	}
	if value.Text != "AB中 C" || value.Revision != "1" {
		t.Fatalf("bad recovered result: %+v", value)
	}
	assert(1)
}
