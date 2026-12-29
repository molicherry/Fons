package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestWorkerPublishesOnlyAfterCleanup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		results, stop := startWorkers(t.Context(), func(context.Context) workerResult {
			defer func() { <-release }()
			return workerResult{code: "40001"}
		})
		synctest.Wait()
		select {
		case <-results:
			t.Error("result was visible before rollback completed")
		default:
		}
		close(release)
		stop()
		select {
		case result := <-results:
			if result.code != "40001" {
				t.Errorf("lost SQLSTATE: %q", result.code)
			}
		default:
			t.Error("worker did not publish its result")
		}
	})
}

func TestWorkerStopCancelsAndJoinsWithUnreadResults(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		worker := func(ctx context.Context) workerResult {
			<-ctx.Done()
			defer func() { <-release }()
			return workerResult{err: ctx.Err()}
		}
		results, stop := startWorkers(t.Context(), worker, worker)
		done := make(chan struct{})
		go func() {
			stop()
			close(done)
		}()
		synctest.Wait()
		select {
		case <-done:
			t.Error("coordinator returned with rollback still in progress")
		default:
		}
		close(release)
		<-done
		for range 2 {
			if result := <-results; !errors.Is(result.err, context.Canceled) {
				t.Errorf("worker did not observe cancellation: %v", result.err)
			}
		}
	})
}

func TestWorkerErrorBeforeReadyDoesNotHang(t *testing.T) {
	startup := errors.New("injected Begin failure")
	for _, count := range []int{1, 2} {
		t.Run(string(rune('0'+count)), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			ready := make(chan struct{}, 2)
			result := make(chan workerResult, 1)
			if count == 2 {
				ready <- struct{}{}
			}
			result <- workerResult{err: startup}
			if err := awaitReady(ctx, ready, result, count); !errors.Is(err, startup) {
				t.Fatalf("startup error lost: %v", err)
			}
		})
	}
}
func TestBarrierDeadlineReleasesMissingWorker(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := awaitReady(ctx, make(chan struct{}), make(chan workerResult), 2); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
	if _, err := awaitResult(ctx, make(chan workerResult)); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
	if err := waitRelease(ctx, make(chan struct{})); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
}
func TestReadyRequiresEveryWorker(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	ready := make(chan struct{}, 2)
	ready <- struct{}{}
	ready <- struct{}{}
	if err := awaitReady(ctx, ready, make(chan workerResult), 2); err != nil {
		t.Fatal(err)
	}
}
func TestPrematureWorkerExitIsNotReadiness(t *testing.T) {
	result := make(chan workerResult, 1)
	result <- workerResult{}
	if err := awaitReady(context.Background(), make(chan struct{}), result, 1); err == nil {
		t.Fatal("premature success was accepted as readiness")
	}
}
func TestHelperEOFAndErrorAreTerminal(t *testing.T) {
	events := make(chan workerEvent, 1)
	events <- workerEvent{Type: "error", Error: "connection ended"}
	h := helper{events: events}
	if _, err := h.receive(context.Background(), "old-commit-confirmed"); err == nil {
		t.Fatal("helper error ignored")
	}
	close(events)
	if _, err := h.receive(context.Background(), "old-commit-confirmed"); err == nil {
		t.Fatal("helper EOF ignored")
	}
}

// Real database acceptance is opt-in. The command is built as an ordinary
// executable so the H1/H2 helper processes run its worker entry point, not the
// Go test harness. This test cannot turn a missing database into a pass.
func TestPostgresAcceptance(t *testing.T) {
	dsn := os.Getenv("FONS_F0_PG_DSN")
	if dsn == "" {
		t.Skip("set FONS_F0_PG_DSN to run real PostgreSQL F0-E01")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	dir := t.TempDir()
	binary := filepath.Join(dir, "p1-probe")
	build := exec.CommandContext(ctx, "go", "build", "-o", binary, ".")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, output)
	}
	out := filepath.Join(dir, "report.json")
	command := exec.CommandContext(ctx, binary, "-dsn", dsn, "-out", out, "-timeout", "15s")
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("probe: %v\n%s", err, output)
	}
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	var rep report
	if err := json.Unmarshal(raw, &rep); err != nil {
		t.Fatal(err)
	}
	if rep.Verdict != "passed" {
		t.Fatalf("verdict=%s", rep.Verdict)
	}
	for _, id := range []string{"A01-03.lock-loss", "A01-03.stale-write", "F0-E01.timeout", "F0-E01.disconnect", "F0-E01.serialization"} {
		s, ok := rep.Cases[id]
		if !ok || s.Status != "passed" {
			t.Fatalf("required case %s not passed: %+v", id, s)
		}
	}
}

func TestPrivateSearchPathIsSerializedWithoutDroppingConnectionOptions(t *testing.T) {
	for _, dsn := range []string{"postgres://fixture:password@localhost:55432/fons?sslmode=disable&application_name=original", "host=localhost port=55432 user=fixture password=password dbname=fons sslmode=disable application_name=original"} {
		scoped, err := withSearchPath(dsn, "f0_private_123")
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := pgx.ParseConfig(scoped)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.RuntimeParams["search_path"] != "f0_private_123" || cfg.RuntimeParams["application_name"] != "original" || cfg.Port != 55432 || cfg.Password != "password" {
			t.Fatal("private schema or original connection options lost")
		}
	}
}
