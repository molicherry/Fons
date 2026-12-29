//go:build fons_wasm && (linux || windows)

package plugin_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"fons.dev/fons/examples/headless"
	"fons.dev/fons/internal/control"
	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/local"
	"fons.dev/fons/internal/plugin"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/storage/sqlite"
)

type object = map[string]any

const lookup = "example.lookup"

type policyKey struct{}
type barrier struct {
	stage            string
	entered, release chan struct{}
}
type fixture struct {
	t       *testing.T
	db      *sqlite.Store
	repo    control.ProcessorRepository
	root    string
	engine  *core.Engine
	manager *plugin.Manager
	barrier atomic.Pointer[barrier]
}

func setup(t *testing.T) *fixture {
	return openFixture(t, t.TempDir(), true)
}

func openFixture(t *testing.T, dir string, init bool) *fixture {
	ctx := t.Context()
	lock, err := local.Acquire(filepath.Join(dir, "local.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { lock.Close() })
	db, err := sqlite.Open(ctx, lock.Database(), "test-app", init)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	base := append(sqlite.ControlMigrations(), headless.Migrations()...)
	seed := control.Seed{
		Modules:  []control.ModuleSeed{{ID: headless.ModuleID, Release: "test-build", ContractVersion: headless.ContractVersion}},
		Bindings: []control.BindingSeed{{ID: headless.ExtensionID, ContractVersion: headless.ContractVersion, ProviderID: headless.ProviderID}},
		Windows:  []control.WindowSeed{{CommandID: headless.CommandID, RetryWindowMS: headless.RetryWindowMS}},
	}
	if init {
		if err = db.Migrate(ctx, db.Ownership().HostEpoch, base); err != nil {
			t.Fatal(err)
		}
		if err = sqlite.NewControl(db).Seed(ctx, seed); err != nil {
			t.Fatal(err)
		}
	}
	repo, err := sqlite.OpenProcessors(ctx, db, base, seed, false)
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, db: db, repo: repo, root: filepath.Join(dir, "plugins")}
	f.start(repo)
	t.Cleanup(func() {
		if err := f.manager.Close(context.Background()); err != nil {
			t.Error(err)
		}
	})
	return f
}

func (f *fixture) start(repo control.ProcessorRepository) {
	f.startWithDeadline(repo, 0)
}
func (f *fixture) startWithDeadline(repo control.ProcessorRepository, deadline time.Duration) {
	m := plugin.New(repo, f.root, headless.ProcessorSpec())
	opts := core.Options{
		Deadline: deadline,
		Planner:  headless.ProcessorPlanner(m), Queries: headless.Queries(), Repositories: headless.Repositories(),
		IdempotencyScope: "test-app:local",
		Policy: func(ctx context.Context, action string, raw json.RawMessage) error {
			var target struct {
				ID string `json:"record_id"`
			}
			if json.Unmarshal(raw, &target) != nil {
				return errors.New("missing scope")
			}
			scope, _ := ctx.Value(policyKey{}).(string)
			if scope != "all" && target.ID != scope {
				return fault.New("FORBIDDEN", "test.policy")
			}
			return headless.DeploymentPolicy(ctx, action, raw)
		},
		Checkpoint: func(ctx context.Context, stage string) error {
			b := f.barrier.Load()
			if b != nil && b.stage == stage && f.barrier.CompareAndSwap(b, nil) {
				close(b.entered)
				select {
				case <-b.release:
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			return nil
		},
	}
	engine, err := core.NewEngine(f.db, repo, headless.NewCommand(), opts)
	if err != nil {
		f.t.Fatal(err)
	}
	if err = m.Start(f.t.Context(), engine, false); err != nil {
		f.t.Fatal(err)
	}
	engine.SetReady(true)
	f.engine, f.manager = engine, m
}
func marshal(v any) json.RawMessage {
	raw, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return raw
}
func (f *fixture) apply(c object, want string) control.Operation {
	f.t.Helper()
	if _, ok := c["operation_id"]; !ok {
		c["operation_id"] = rand.Text()
	}
	op, err := f.manager.Apply(f.t.Context(), marshal(c))
	if want != "" {
		if err == nil || fault.Public(err).Code != want {
			f.t.Fatalf("change %+v want %s got %+v %v", c, want, op, err)
		}
	} else if err != nil || op.State != "succeeded" || !op.Effective {
		f.t.Fatalf("change %+v: %+v %v", c, op, err)
	}
	return op
}
func (f *fixture) id() string {
	w, err := f.repo.Window(f.t.Context(), nil, headless.CommandID)
	if err != nil {
		f.t.Fatal(err)
	}
	var nonce [16]byte
	_, _ = rand.Read(nonce[:])
	return fmt.Sprintf("%s.%013d.%s", w.WindowEpoch, time.Now().UnixMilli(), hex.EncodeToString(nonce[:]))
}
func (f *fixture) invoke(scope, id, record, rev, text string) (core.Result, error) {
	return f.engine.Invoke(context.WithValue(f.t.Context(), policyKey{}, scope), id, marshal(object{"record_id": record, "expected_revision": rev, "text": text}))
}
func (f *fixture) assertFacts(records, receipts int) {
	f.t.Helper()
	err := f.db.Read(f.t.Context(), func(ctx context.Context, tx storage.Tx) error {
		var a, b int
		err := tx.QueryRow(ctx, `SELECT (SELECT count(*) FROM example_transform_records),(SELECT count(*) FROM fons_command_receipts)`).Scan(&a, &b)
		if a != records || b != receipts {
			f.t.Errorf("want %d/%d records/receipts, got %d/%d", records, receipts, a, b)
		}
		return err
	})
	if err != nil {
		f.t.Fatal(err)
	}
}
func (f *fixture) pause(stage, id, record string) func() error {
	b := &barrier{stage, make(chan struct{}), make(chan struct{})}
	f.barrier.Store(b)
	done := make(chan error, 1)
	go func() { _, err := f.invoke("all", id, record, "0", "new"); done <- err }()
	select {
	case <-b.entered:
	case err := <-done:
		f.t.Fatalf("never paused at %s: %v", stage, err)
	case <-time.After(4 * time.Second):
		f.t.Fatal("barrier timed out")
	}
	return func() error { close(b.release); return <-done }
}
func grant(rev string, records ...string) object {
	grants := []object{}
	if len(records) > 0 {
		grants = append(grants, object{"query_id": headless.QueryID, "contract_version": "1.0.0", "scope_policy_id": "records", "scope_params": object{"record_ids": records}})
	}
	return object{"action": "grant", "plugin_id": lookup, "expected_revision": rev, "grants": grants}
}
func bind(rev string, ids ...string) object {
	return object{"action": "bind", "mode": "pipeline", "providers": ids, "expected_revision": rev}
}
func configure(rev, value string) object {
	return object{"action": "configure", "plugin_id": lookup, "expected_revision": rev, "config": object{"value": value}}
}
func build(t *testing.T, operation string, args ...string) object {
	t.Helper()
	python, goExe := "python3", "go"
	if runtime.GOOS == "windows" {
		python, goExe = "python", "go.exe"
	}
	cmd := exec.Command(python, "../../scripts/build-processor.py", operation, filepath.Join(t.TempDir(), operation))
	cmd.Args = append(cmd.Args, args...)
	cmd.Env = append(cmd.Environ(), "FONS_GO="+filepath.Join(runtime.GOROOT(), "bin", goExe))
	b, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, b)
	}
	var change object
	if err = json.Unmarshal(b, &change); err != nil {
		t.Fatal(err)
	}
	return change
}

func TestCallerGrantIntersectionAndStalePlans(t *testing.T) {
	f := setup(t)
	if _, err := f.invoke("all", f.id(), "B", "0", "sensitive"); err != nil {
		t.Fatal(err)
	}
	c := build(t, "lookup")
	f.apply(c, "")
	activate := func() object {
		return object{"action": "activate", "plugin_id": lookup, "release": c["release"], "expected_revision": "1"}
	}
	f.apply(activate(), "FORBIDDEN")
	f.apply(grant("1", "A", "B"), "")
	f.apply(configure("1", "B"), "")
	f.apply(activate(), "")
	f.apply(bind("1", lookup), "")
	for _, tc := range []struct{ name, scope string }{{"caller denies B", "A"}, {"grant denies B", "all"}} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.scope == "all" {
				f.apply(grant("2", "A"), "")
			}
			result, err := f.invoke(tc.scope, f.id(), "A", "0", "new")
			if fault.Public(err).Code != "FORBIDDEN" || strings.Contains(string(result.Value)+fmt.Sprint(err), "SENSITIVE") {
				t.Fatalf("result %+v, error %v", result, err)
			}
			f.assertFacts(1, 1)
		})
	}
	f.apply(grant("3", "A", "B"), "")
	for _, tc := range []struct {
		name   string
		change object
	}{
		{"grant", grant("4", "B")}, {"configuration", configure("2", "B")}, {"binding", bind("2", lookup, headless.ProviderID)},
	} {
		t.Run("P1 stale "+tc.name, func(t *testing.T) {
			resume := f.pause("after-plan", f.id(), "A")
			f.apply(tc.change, "")
			if err := resume(); fault.Public(err).Code != "STALE_PLAN" {
				t.Fatalf("stale plan %v", err)
			}
			f.assertFacts(1, 1)
		})
	}
	// Change only B after the guest has closed its handle. It returned only
	// text, so this conflict must come from Host-owned dependency capture.
	resume := f.pause("after-plan", f.id(), "A")
	if _, err := f.invoke("all", f.id(), "B", "1", "changed"); err != nil {
		t.Fatal(err)
	}
	if err := resume(); fault.Public(err).Code != "CONFLICT" {
		t.Fatalf("missing dependency: %v", err)
	}
	f.assertFacts(1, 2)
	// A writer that passed admission can finish first. Revocation must not
	// report success while its business mutation and receipt are still pending.
	resume = f.pause("before-commit", f.id(), "prior")
	revoke := grant("5")
	revoke["operation_id"] = "revoke-lookup"
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	operation, err := f.manager.Apply(ctx, marshal(revoke))
	cancel()
	if !errors.Is(err, context.DeadlineExceeded) || operation.Effective {
		t.Fatalf("revocation passed an admitted writer: %+v %v", operation, err)
	}
	f.assertFacts(1, 2)
	if err := resume(); err != nil {
		t.Fatal(err)
	}
	f.assertFacts(2, 3)
	op := f.id()
	resume = f.pause("after-plan", op, "A")
	f.apply(revoke, "")
	if err := resume(); fault.Public(err).Code != "STALE_PLAN" {
		t.Fatalf("revoked plan %v", err)
	}
	if _, err := f.invoke("all", op, "A", "0", "new"); fault.Public(err).Code != "FORBIDDEN" {
		t.Fatal(err)
	}
	f.assertFacts(2, 3)
	f.apply(bind("3", headless.ProviderID), "")
	if _, err := f.invoke("all", op, "A", "0", "new"); err != nil {
		t.Fatal(err)
	}
	f.assertFacts(3, 4)
}

// Lost acknowledgment after a real durable CAS. Reconstruct from the same
// store as a fresh manager would after the ownership barrier on restart.
type lostAck struct{ control.ProcessorRepository }

func (l lostAck) ApplyPlugin(ctx context.Context, c control.PluginChange, next control.Registry) error {
	if err := l.ProcessorRepository.ApplyPlugin(ctx, c, next); err != nil {
		return err
	}
	return storage.ErrCommitUnknown
}
func TestControlCommitUnknownBlocksUntilReconcile(t *testing.T) {
	f := setup(t)
	if err := f.manager.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.start(lostAck{f.repo})
	change := bind("1", headless.ProviderID)
	change["operation_id"] = "lost"
	_, err := f.manager.Apply(t.Context(), marshal(change))
	if !errors.Is(err, storage.ErrCommitUnknown) {
		t.Fatal(err)
	}
	if _, err = f.invoke("all", f.id(), "A", "0", "new"); fault.Public(err).Code != "OWNERSHIP_LOST" {
		t.Fatalf("admission reopened: %v", err)
	}
	status, err := f.manager.Status(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	s := status.(object)
	if s["ready"] != false || s["needs_restart"] != true || s["binding"].(control.Binding).Revision != 2 {
		t.Fatalf("exposed stale control state: %+v", s)
	}
	f.apply(bind("1", headless.ProviderID), "NOT_READY")
	f.assertFacts(0, 0)
	if err = f.manager.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.start(f.repo)
	op, err := f.repo.Operation(t.Context(), "lost")
	if err != nil || !op.Effective || op.Step != "reconciled-current-view" {
		t.Fatalf("%+v %v", op, err)
	}
	f.apply(change, "")
	f.apply(bind("1", headless.ProviderID), "CONFLICT")
	if _, err = f.invoke("all", f.id(), "A", "0", "new"); err != nil {
		t.Fatal(err)
	}
	f.assertFacts(1, 1)
}
