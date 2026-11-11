package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fons.dev/fons/examples/headless"
	"fons.dev/fons/internal/control"
	"fons.dev/fons/internal/controlwire"
	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/jsonwire"
	"fons.dev/fons/internal/lifecycle"
	"fons.dev/fons/internal/local"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/storage/sqlite"
)

func initializedHostConfig(t *testing.T) (string, string) {
	t.Helper()
	// Keep Unix socket paths below sockaddr_un's bound even for long test names.
	dir, err := os.MkdirTemp("", "f1-host-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	config, database := filepath.Join(dir, "fons.json"), filepath.Join(dir, "app.db")
	if err := Initialize(context.Background(), config, Config{Version: BootstrapVersion, AppID: "host-test", Database: "sqlite", Location: database}); err != nil {
		t.Fatal(err)
	}
	return config, database
}

func openHostStore(t *testing.T, database string) *sqlite.Store {
	t.Helper()
	lock, err := local.Acquire(database)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lock.Close() })
	db, err := sqlite.Open(context.Background(), lock.Database(), "host-test", false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func fixtureHost(t *testing.T) *host {
	t.Helper()
	_, database := initializedHostConfig(t)
	db := openHostStore(t, database)
	repo := sqlite.NewControl(db)
	m, err := lifecycle.New([]lifecycle.Definition{{ID: headless.ModuleID, Required: true, Module: builtinModule{}}})
	if err != nil {
		t.Fatal(err)
	}
	if err = m.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := m.Stop(ctx); err != nil {
			t.Error(err)
		}
	})
	e, err := core.NewEngine(db, repo, headless.NewCommand(), core.Options{Queries: headless.Queries(), Repositories: headless.Repositories(), IdempotencyScope: "deployment:local", Policy: func(context.Context, string, json.RawMessage) error { return nil }})
	if err != nil {
		t.Fatal(err)
	}
	h := &host{db: db, repo: repo, engine: e, manager: m, state: "starting", coordinator: make(chan struct{}, 1), stop: make(chan time.Duration, 1)}
	h.refreshReady()
	return h
}

func assertCode(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil || fault.Public(err).Code != want {
		t.Fatalf("error=%v, want %s", err, want)
	}
}

var hostTestInput = json.RawMessage(`{"record_id":"r-1","expected_revision":"0","text":"  ab中 c  "}`)

func TestTerminalHostStateCannotBeRefreshedBackToReady(t *testing.T) {
	for _, terminal := range []string{"stopping", "stopped", "needs-restart", "blocked"} {
		t.Run(terminal, func(t *testing.T) {
			h := fixtureHost(t)
			if _, err := h.engine.Window(context.Background(), hostTestInput); err != nil {
				t.Fatalf("positive admission control: %v", err)
			}
			h.setState(terminal)
			h.engine.SetReady(false)
			h.refreshReady()
			if got := h.getState(); got != terminal {
				t.Fatalf("terminal state became %s", got)
			}
			_, err := h.engine.Window(context.Background(), hostTestInput)
			assertCode(t, err, "NOT_READY")
			if terminal != "blocked" {
				for _, late := range []string{"blocked", "ready", "recovering"} {
					h.setState(late)
					if got := h.getState(); got != terminal {
						t.Fatalf("late %s observation replaced shutdown state %s with %s", late, terminal, got)
					}
				}
				// Ownership uncertainty still blocks the engine, while the Host
				// continues to report the more specific shutdown state.
				h.engine.Block()
				_, err = h.engine.Window(context.Background(), hostTestInput)
				assertCode(t, err, "OWNERSHIP_LOST")
			}
		})
	}
}

type applyBarrierRepository struct {
	control.Repository
	entered chan struct{}
	release chan struct{}
}

func (r *applyBarrierRepository) ApplyModuleChange(ctx context.Context, c control.ModuleChange) (control.Operation, error) {
	close(r.entered)
	select {
	case <-r.release:
	case <-ctx.Done():
		return control.Operation{}, ctx.Err()
	}
	return r.Repository.ApplyModuleChange(ctx, c)
}

func TestInFlightModuleChangeCannotReopenShutdownAdmission(t *testing.T) {
	h := fixtureHost(t)
	repo := &applyBarrierRepository{Repository: h.repo, entered: make(chan struct{}), release: make(chan struct{})}
	h.repo = repo
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := h.changeModule(ctx, control.ModuleChange{ModuleID: headless.ModuleID, Desired: "enabled", ExpectedRevision: 1, OperationID: "enable-in-flight"})
		done <- err
	}()
	<-repo.entered
	h.setState("stopping")
	h.engine.SetReady(false)
	close(repo.release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if got := h.getState(); got != "stopping" {
		t.Fatalf("in-flight completion changed shutdown state to %s", got)
	}
	_, err := h.engine.Window(context.Background(), hostTestInput)
	assertCode(t, err, "NOT_READY")
}

func TestQueuedManagementChangesRecheckShutdownBeforeWriting(t *testing.T) {
	for _, method := range []string{"module.set", "database.migrate"} {
		t.Run(method, func(t *testing.T) {
			h := fixtureHost(t)
			h.coordinator <- struct{}{}
			entered, done := make(chan struct{}), make(chan error, 1)
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			go func() {
				close(entered)
				if method == "module.set" {
					_, err := h.changeModule(ctx, control.ModuleChange{ModuleID: headless.ModuleID, Desired: "disabled", ExpectedRevision: 1, OperationID: "queued-change"})
					done <- err
				} else {
					_, err := h.migrate(ctx, "primary", "example.transform", "queued-migration")
					done <- err
				}
			}()
			<-entered
			h.setState("stopping")
			h.engine.SetReady(false)
			<-h.coordinator
			assertCode(t, <-done, "NOT_READY")
			mods, err := h.repo.Modules(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(mods) != 1 || mods[0].Revision != 1 || mods[0].Desired != "enabled" {
				t.Fatalf("queued change mutated selection: %+v", mods)
			}
			ops, err := h.repo.PendingOperations(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(ops) != 0 {
				t.Fatalf("queued operation was durably accepted after shutdown: %+v", ops)
			}
		})
	}
}

type runningHost struct {
	config   string
	cancel   context.CancelFunc
	done     chan error
	consumed bool
}

func startHost(t *testing.T, config string, recovery bool) *runningHost {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	r := &runningHost{config: config, cancel: cancel, done: make(chan error, 1)}
	go func() { r.done <- Run(ctx, config, recovery) }()
	t.Cleanup(func() {
		cancel()
		if r.consumed {
			return
		}
		select {
		case err := <-r.done:
			r.consumed = true
			if err != nil {
				t.Errorf("host cleanup: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Error("Host did not exit after cancellation")
		}
	})
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case err := <-r.done:
			r.consumed = true
			t.Fatalf("Host exited before its management endpoint became available: %v", err)
		default:
		}
		requestCtx, requestCancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		response, err := Request(requestCtx, config, "host.status", map[string]any{})
		requestCancel()
		if err == nil && response.OK {
			return r
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("Host management endpoint did not become available")
	return nil
}
func (r *runningHost) call(t *testing.T, method string, p any) controlwire.Response {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	response, err := Request(ctx, r.config, method, p)
	if err != nil {
		t.Fatal(err)
	}
	return response
}
func (r *runningHost) stop(t *testing.T) {
	t.Helper()
	if response := r.call(t, "host.stop", map[string]string{"timeout_ms": "1000"}); !response.OK {
		t.Fatalf("stop=%+v", response.Error)
	}
	select {
	case err := <-r.done:
		r.consumed = true
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Host did not complete shutdown")
	}
}

func decodeOperation(t *testing.T, response controlwire.Response) control.Operation {
	t.Helper()
	if !response.OK {
		t.Fatalf("operation failed: %+v", response.Error)
	}
	var op control.Operation
	if err := json.Unmarshal(response.Result, &op); err != nil {
		t.Fatal(err)
	}
	return op
}

func TestRecoveryRepairSupersedesPendingEnableWithoutBlockingNormalRestart(t *testing.T) {
	config, _ := initializedHostConfig(t)
	r := startHost(t, config, true)
	enable := decodeOperation(t, r.call(t, "module.set", control.ModuleChange{ModuleID: headless.ModuleID, Desired: "enabled", ExpectedRevision: 1, OperationID: "recovery-enable"}))
	if enable.State != "running" || enable.Effective {
		t.Fatalf("recovery activated business module: %+v", enable)
	}
	disable := decodeOperation(t, r.call(t, "module.set", control.ModuleChange{ModuleID: headless.ModuleID, Desired: "disabled", ExpectedRevision: 2, OperationID: "recovery-disable"}))
	if disable.State != "succeeded" || !disable.Effective {
		t.Fatalf("disable=%+v", disable)
	}
	r.stop(t)
	r = startHost(t, config, false)
	old := decodeOperation(t, r.call(t, "operation.get", map[string]string{"operation_id": "recovery-enable"}))
	if old.State != "failed" || old.Step != "recovery-superseded" || old.Effective {
		t.Fatalf("superseded operation=%+v", old)
	}
	status := r.call(t, "host.status", map[string]any{})
	if !status.OK {
		t.Fatal(status.Error)
	}
	var s struct {
		Modules []control.Module `json:"modules"`
	}
	if err := json.Unmarshal(status.Result, &s); err != nil {
		t.Fatal(err)
	}
	if len(s.Modules) != 1 || s.Modules[0].Desired != "disabled" || s.Modules[0].Revision != 3 {
		t.Fatalf("repaired selection=%+v", s.Modules)
	}
	r.stop(t)
}

func TestReconcileDoesNotCallWrongRevisionOrDesiredSuperseded(t *testing.T) {
	for _, variant := range []string{"lower-revision", "same-revision-wrong-desired"} {
		t.Run(variant, func(t *testing.T) {
			h := fixtureHost(t)
			c := control.ModuleChange{ModuleID: headless.ModuleID, Desired: "disabled", ExpectedRevision: 1, OperationID: "unfinished-disable"}
			var err error
			c.Digest, err = jsonwire.Digest(c)
			if err != nil {
				t.Fatal(err)
			}
			if _, created, err := h.repo.StageModuleChange(context.Background(), c); err != nil || !created {
				t.Fatalf("stage created=%v err=%v", created, err)
			}
			if _, err = h.repo.ApplyModuleChange(context.Background(), c); err != nil {
				t.Fatal(err)
			}
			err = h.db.Write(context.Background(), h.db.Ownership().HostEpoch, func(ctx context.Context, tx storage.Tx) error {
				query := `UPDATE module_selections SET revision=1 WHERE app_id=? AND module_id=?`
				if variant == "same-revision-wrong-desired" {
					query = `UPDATE module_selections SET desired='enabled' WHERE app_id=? AND module_id=?`
				}
				_, err := tx.Exec(ctx, query, h.db.AppID(), headless.ModuleID)
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
			assertCode(t, h.reconcile(context.Background()), "NOT_READY")
			op, err := h.repo.Operation(context.Background(), c.OperationID)
			if err != nil {
				t.Fatal(err)
			}
			if op.State != "running" || op.Effective {
				t.Fatalf("unproven operation was finalized: %+v", op)
			}
		})
	}
}

func TestRecoveryManagementSurvivesIncompatibleBusinessMetadata(t *testing.T) {
	for _, variant := range []string{"business-checksum", "built-in-release"} {
		t.Run(variant, func(t *testing.T) {
			config, database := initializedHostConfig(t)
			lock, err := local.Acquire(database)
			if err != nil {
				t.Fatal(err)
			}
			db, err := sqlite.Open(context.Background(), lock.Database(), "host-test", false)
			if err != nil {
				_ = lock.Close()
				t.Fatal(err)
			}
			err = db.Write(context.Background(), db.Ownership().HostEpoch, func(ctx context.Context, tx storage.Tx) error {
				if variant == "business-checksum" {
					_, err := tx.Exec(ctx, `UPDATE schema_migrations SET checksum=? WHERE app_id=? AND owner='example.transform'`, strings.Repeat("0", 64), db.AppID())
					return err
				}
				_, err := tx.Exec(ctx, `UPDATE module_selections SET release='unavailable-release' WHERE app_id=? AND module_id=?`, db.AppID(), headless.ModuleID)
				return err
			})
			_ = db.Close()
			_ = lock.Close()
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			err = Run(ctx, config, false)
			cancel()
			if err == nil || errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("normal startup accepted incompatible metadata or merely timed out: %v", err)
			}
			r := startHost(t, config, true)
			status := r.call(t, "host.status", map[string]any{})
			if !status.OK {
				t.Fatal(status.Error)
			}
			var s struct {
				State    string                  `json:"state"`
				Recovery bool                    `json:"recovery"`
				Runtime  []lifecycle.Observation `json:"runtime"`
			}
			if err := json.Unmarshal(status.Result, &s); err != nil {
				t.Fatal(err)
			}
			if s.State != "recovering" || !s.Recovery || len(s.Runtime) != 1 || s.Runtime[0].State != "stopped" {
				t.Fatalf("recovery runtime=%+v", s)
			}
			response := r.call(t, "command.window", map[string]any{"command_id": headless.CommandID, "contract_version": "1.0.0", "input": hostTestInput})
			if response.OK || response.Error == nil || response.Error.Code != "NOT_READY" {
				t.Fatalf("recovery opened business admission: %+v", response)
			}
			r.stop(t)
		})
	}
}
