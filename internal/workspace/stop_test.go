//go:build fons_recovery && fons_data && fons_web && (linux || windows)

package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"fons.dev/fons/internal/controlwire"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/local"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/testdb"
)

func stopFixture(t *testing.T, driver string) (*Host, *controlwire.Server, <-chan struct{}) {
	t.Helper()
	root := t.TempDir()
	cfg, e := Init(t.Context(), root, Config{App: "stop", Driver: driver, Tasks: true})
	if e != nil {
		t.Fatal(e)
	}
	h, e := open(t.Context(), root, cfg, false, "")
	if e != nil {
		t.Fatal(e)
	}
	listener, e := h.lock.Listen()
	if e != nil {
		h.close()
		t.Fatal(e)
	}
	exited := make(chan struct{})
	close(exited)
	return h, controlwire.NewServer(listener, h.handle), exited
}

func checkDiagnostic(t *testing.T, h *Host, want string) {
	t.Helper()
	b := fileBytes(t, filepath.Join(h.root, diagnosticName))
	var d args
	if json.Unmarshal(b, &d) != nil || len(d) != 5 || d["reason"] != want || d["primary_commit_confirmed"] != false || d["host_epoch"] != h.raw.Ownership().HostEpoch {
		t.Fatal("invalid diagnostic")
	}
	for _, secret := range []string{h.root, os.Getenv("FONS_PRIMARY"), "postgres://", "workspace.db", "secret"} {
		if secret != "" && strings.Contains(string(b), secret) {
			t.Fatal("sensitive diagnostic")
		}
	}
}

func TestStopLateReadDeadline(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	reader, writer := net.Pipe()
	defer writer.Close()
	c := untilStop(reader, ctx)
	defer c.Close()
	cancel()
	// Wait for the cancellation deadline to take effect before simulating
	// the transport clearing it for an incoming request.
	check := func() {
		t.Helper()
		failed := make(chan error, 1)
		go func() { _, e := c.Read(make([]byte, 1)); failed <- e }()
		select {
		case e := <-failed:
			if !errors.Is(e, os.ErrDeadlineExceeded) {
				t.Fatal(e)
			}
		case <-time.After(time.Second):
			t.Fatal("partial request survived stop")
		}
	}
	check()
	if e := c.SetReadDeadline(time.Time{}); e != nil {
		t.Fatal(e)
	}
	check()
	// Acknowledging an accepted stop still uses the write side.
	if e := c.SetWriteDeadline(time.Now().Add(time.Second)); e != nil {
		t.Fatal(e)
	}
	done := make(chan error, 1)
	go func() { _, e := c.Write([]byte{42}); done <- e }()
	var b [1]byte
	if _, e := writer.Read(b[:]); e != nil || b[0] != 42 {
		t.Fatal("lost stop reply", e)
	}
	if e := <-done; e != nil {
		t.Fatal(e)
	}
}

func TestStopBarrier(t *testing.T) {
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			if driver == "postgres" {
				t.Setenv("FONS_PRIMARY", testdb.Postgres(t))
			}
			ctx := t.Context()
			h, control, workers := stopFixture(t, driver)
			entered, release := make(chan struct{}), make(chan struct{})
			committed := make(chan error, 1)
			go func() {
				committed <- h.primary.Update(ctx, func(c context.Context, tx storage.Tx) error {
					if _, e := tx.Exec(c, "UPDATE example_counter SET increments=increments+1 WHERE slot=1"); e != nil {
						return e
					}
					close(entered)
					select {
					case <-release:
						return nil
					case <-c.Done():
						return c.Err()
					}
				})
			}()
			select {
			case <-entered:
			case e := <-committed:
				t.Fatal(e)
			case <-time.After(3 * time.Second):
				t.Fatal("transaction stalled")
			}
			began := time.Now()
			e := h.shutdown(control, workers, 50*time.Millisecond)
			elapsed := time.Since(began)
			if e == nil || fault.Public(e).Reason != "shutdown.timeout" || elapsed > time.Second {
				t.Fatal("timeout", e, elapsed)
			}
			checkDiagnostic(t, h, "shutdown.timeout")
			if g, e := local.Acquire(Location(h.root)); !errors.Is(e, local.ErrLocked) {
				if g != nil {
					g.Close()
				}
				t.Fatal("released while a transaction could commit")
			}
			close(release)
			if e := <-committed; e != nil {
				t.Fatal(e)
			}
			deadline := time.Now().Add(3 * time.Second)
			for {
				gate, e := local.Acquire(Location(h.root))
				if e == nil {
					gate.Close()
					break
				}
				if !errors.Is(e, local.ErrLocked) || time.Now().After(deadline) {
					t.Fatal("slot not reclaimed", e)
				}
				time.Sleep(5 * time.Millisecond)
			}
			fresh, stop := start(t, h.root, h.config)
			defer stop()
			if fresh.call("status", args{})["shutdown_diagnostic"] != true || fresh.call("execution.status", args{})["task_effects"] != "1" {
				t.Fatal("late transaction not reconciled")
			}
			t.Logf("A12-02 %s budget_ms=50 diagnostic_ms=%.2f overlapping_owner=false final_effect=1", driver, float64(elapsed)/float64(time.Millisecond))
		})
	}
}

func TestStopPrimaryLoss(t *testing.T) {
	ctx := t.Context()
	dsn := testdb.Postgres(t)
	t.Setenv("FONS_PRIMARY", dsn)
	h, control, workers := stopFixture(t, "postgres")
	// Restrict the fault to the single ephemeral database allocated above.
	c, e := pgx.Connect(ctx, dsn)
	if e != nil {
		t.Fatal("disposable database unavailable")
	}
	var terminated bool
	e = c.QueryRow(ctx, `SELECT pg_terminate_backend(l.pid,1000) FROM pg_locks l JOIN pg_database d ON d.oid=l.database
        WHERE d.datname=current_database() AND l.locktype='advisory' AND l.objid=1 AND l.pid<>pg_backend_pid() AND l.granted`).Scan(&terminated)
	_ = c.Close(ctx)
	if e != nil || !terminated {
		t.Fatal("missing dedicated primary lock")
	}
	if e = h.shutdown(control, workers, 5*time.Second); e == nil || fault.Public(e).Reason != "shutdown.unconfirmed" {
		t.Fatal("false clean stop", e)
	}
	checkDiagnostic(t, h, "shutdown.unconfirmed")
	o, stop := start(t, h.root, h.config)
	defer stop()
	if o.call("status", args{})["shutdown_diagnostic"] != true {
		t.Fatal("missing reconciliation notice")
	}
	o.save("op", "0", "recovered")
	t.Log("A12-02 primary_disconnected=true diagnostic=shutdown.unconfirmed reopened=true")
}
