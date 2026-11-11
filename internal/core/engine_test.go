package core_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"fons.dev/fons/examples/headless"
	"fons.dev/fons/internal/control"
	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/local"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/storage/sqlite"
)

const fixedMillis = int64(1793318400000)

type fixture struct {
	db     *sqlite.Store
	repo   *sqlite.ControlRepository
	engine *core.Engine
	path   string
	opts   core.Options
}

type undeclaredCommand struct{ core.Command }

func (c undeclaredCommand) Declaration() core.Declaration {
	d := c.Command.Declaration()
	d.Access = ""
	return d
}

func TestRegistrationRequiresAnExplicitAccessModeAndPolicy(t *testing.T) {
	f := setup(t, nil, nil)
	_, err := core.NewEngine(f.db, f.repo, undeclaredCommand{headless.NewCommand()}, f.opts)
	code(t, err, "INVALID_ARGUMENT")
	opts := f.opts
	opts.Policy = nil
	_, err = core.NewEngine(f.db, f.repo, headless.NewCommand(), opts)
	code(t, err, "INVALID_ARGUMENT")
}

func setup(t *testing.T, command core.Command, edit func(*core.Options)) *fixture {
	t.Helper()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "app.db")
	lock, err := local.Acquire(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lock.Close() })
	db, err := sqlite.Open(ctx, lock.Database(), "test-app", true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	migrations := append(sqlite.ControlMigrations(), headless.Migrations()...)
	if err = db.Migrate(ctx, db.Ownership().HostEpoch, migrations); err != nil {
		t.Fatal(err)
	}
	repo := sqlite.NewControl(db)
	if err = repo.Seed(ctx, control.Seed{Modules: []control.ModuleSeed{{ID: headless.ModuleID, Release: "test-release", ContractVersion: "1.0.0", Config: json.RawMessage(`{}`)}}, Bindings: []control.BindingSeed{{ID: headless.ExtensionID, ContractVersion: "1.0.0", ProviderID: headless.ProviderID}}, Windows: []control.WindowSeed{{CommandID: headless.CommandID, RetryWindowMS: headless.RetryWindowMS}}}); err != nil {
		t.Fatal(err)
	}
	opts := core.Options{Queries: headless.Queries(), Repositories: headless.Repositories(), IdempotencyScope: "deployment:local", Policy: func(context.Context, string, json.RawMessage) error { return nil }, Now: func() time.Time { return time.UnixMilli(fixedMillis) }, Deadline: 5 * time.Second}
	if edit != nil {
		edit(&opts)
	}
	if command == nil {
		command = headless.NewCommand()
	}
	e, err := core.NewEngine(db, repo, command, opts)
	if err != nil {
		t.Fatal(err)
	}
	e.SetReady(true)
	return &fixture{db: db, repo: repo, engine: e, path: path, opts: opts}
}
func (f *fixture) op(t *testing.T, n int) string {
	t.Helper()
	w, err := f.repo.Window(context.Background(), nil, headless.CommandID)
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("%s.%013d.%032x", w.WindowEpoch, fixedMillis, n)
}
func payload(id, revision, text string) json.RawMessage {
	b, _ := json.Marshal(map[string]string{"record_id": id, "expected_revision": revision, "text": text})
	return b
}
func scope(id string) json.RawMessage {
	b, _ := json.Marshal(map[string]string{"record_id": id})
	return b
}
func code(t *testing.T, err error, want string) {
	t.Helper()
	var f *fault.Error
	if !errors.As(err, &f) || f.Code != want {
		t.Fatalf("error=%v want %s", err, want)
	}
}
func checkValue(t *testing.T, result core.Result, text, revision string) {
	t.Helper()
	var v map[string]string
	if err := json.Unmarshal(result.Value, &v); err != nil {
		t.Fatal(err)
	}
	if v["text"] != text || v["revision"] != revision {
		t.Fatalf("result=%s", result.Value)
	}
}
func (f *fixture) counts(t *testing.T) (records, receipts int) {
	t.Helper()
	err := f.db.Read(context.Background(), func(ctx context.Context, tx storage.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM example_transform_records`).Scan(&records); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `SELECT count(*) FROM fons_command_receipts`).Scan(&receipts)
	})
	if err != nil {
		t.Fatal(err)
	}
	return
}

func TestFixedFlowAtomicReplayAndDigestConflict(t *testing.T) {
	f := setup(t, nil, nil)
	op := f.op(t, 1)
	in := payload("r-1", "0", "  ab中 c  ")
	r, err := f.engine.Invoke(context.Background(), op, in)
	if err != nil {
		t.Fatal(err)
	}
	checkValue(t, r, "AB中 C", "1")
	r, err = f.engine.Invoke(context.Background(), op, json.RawMessage(`{ "text":"  ab中 c  ", "expected_revision":"0", "record_id":"r-1" }`))
	if err != nil {
		t.Fatal(err)
	}
	checkValue(t, r, "AB中 C", "1")
	_, err = f.engine.Invoke(context.Background(), op, payload("r-1", "0", "other"))
	code(t, err, "CONFLICT")
	query, err := f.engine.Query(context.Background(), scope("r-1"))
	if err != nil {
		t.Fatal(err)
	}
	checkValue(t, core.Result{Value: query}, "AB中 C", "1")
	if records, receipts := f.counts(t); records != 1 || receipts != 1 {
		t.Fatalf("rows=%d receipts=%d", records, receipts)
	}
}

func TestTenConcurrentRetriesReturnOneAtomicReceipt(t *testing.T) {
	f := setup(t, nil, nil)
	op := f.op(t, 1)
	var wg sync.WaitGroup
	start := make(chan struct{})
	errs := make(chan error, 10)
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			r, err := f.engine.Invoke(context.Background(), op, payload("r-1", "0", "x"))
			if err == nil {
				var v map[string]string
				err = json.Unmarshal(r.Value, &v)
				if err == nil && (v["revision"] != "1" || v["text"] != "X") {
					err = fmt.Errorf("wrong replay %s", r.Value)
				}
			}
			errs <- err
		}()
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if records, receipts := f.counts(t); records != 1 || receipts != 1 {
		t.Fatalf("rows=%d receipts=%d", records, receipts)
	}
}

func TestConcurrentCASUsesExplicitPlanBarrier(t *testing.T) {
	arrived := make(chan struct{}, 2)
	release := make(chan struct{})
	var enabled atomic.Bool
	f := setup(t, nil, func(o *core.Options) {
		o.Checkpoint = func(ctx context.Context, p string) error {
			if enabled.Load() && p == "after-plan" {
				arrived <- struct{}{}
				select {
				case <-release:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			return nil
		}
	})
	if _, err := f.engine.Invoke(context.Background(), f.op(t, 1), payload("r-1", "0", "initial")); err != nil {
		t.Fatal(err)
	}
	enabled.Store(true)
	errs := make(chan error, 2)
	for i, text := range []string{"x", "y"} {
		op := f.op(t, i+2)
		go func(text, op string) {
			_, err := f.engine.Invoke(context.Background(), op, payload("r-1", "1", text))
			errs <- err
		}(text, op)
	}
	<-arrived
	<-arrived
	close(release)
	a, b := <-errs, <-errs
	if (a == nil) == (b == nil) {
		t.Fatalf("need one success: %v, %v", a, b)
	}
	if a != nil {
		code(t, a, "CONFLICT")
	}
	if b != nil {
		code(t, b, "CONFLICT")
	}
	got, err := f.engine.Query(context.Background(), scope("r-1"))
	if err != nil {
		t.Fatal(err)
	}
	var v map[string]string
	if err = json.Unmarshal(got, &v); err != nil {
		t.Fatal(err)
	}
	if v["revision"] != "2" || (v["text"] != "X" && v["text"] != "Y") {
		t.Fatalf("invalid final row %s", got)
	}
	if _, receipts := f.counts(t); receipts != 2 {
		t.Fatalf("receipts=%d", receipts)
	}
}

func TestPlanComputationDoesNotHoldTransactionOrCommitGate(t *testing.T) {
	arrived := make(chan struct{})
	release := make(chan struct{})
	var first atomic.Bool
	f := setup(t, nil, func(o *core.Options) {
		o.Checkpoint = func(ctx context.Context, p string) error {
			if p == "after-plan" && first.CompareAndSwap(false, true) {
				close(arrived)
				select {
				case <-release:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			return nil
		}
	})
	done := make(chan error, 1)
	go func() {
		_, err := f.engine.Invoke(context.Background(), f.op(t, 1), payload("r-1", "0", "slow"))
		done <- err
	}()
	<-arrived
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, err := f.engine.Invoke(ctx, f.op(t, 2), payload("r-2", "0", "unrelated")); err != nil {
		t.Fatalf("unrelated write blocked by plan: %v", err)
	}
	if err := f.engine.Exclusive(ctx, func(context.Context) error { return nil }); err != nil {
		t.Fatalf("exclusive blocked by computation: %v", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestBindingChangeRejectsOldPlanAndHasNoReceipt(t *testing.T) {
	arrived := make(chan struct{})
	release := make(chan struct{})
	f := setup(t, nil, func(o *core.Options) {
		o.Checkpoint = func(ctx context.Context, p string) error {
			if p == "after-plan" {
				close(arrived)
				select {
				case <-release:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			return nil
		}
	})
	done := make(chan error, 1)
	op := f.op(t, 1)
	go func() { _, err := f.engine.Invoke(context.Background(), op, payload("r-1", "0", "stale")); done <- err }()
	<-arrived
	err := f.engine.Exclusive(context.Background(), func(ctx context.Context) error {
		return f.db.Write(ctx, f.db.Ownership().HostEpoch, func(ctx context.Context, tx storage.Tx) error {
			_, err := tx.Exec(ctx, `UPDATE extension_bindings SET revision=revision+1 WHERE app_id=? AND extension_id=?`, f.db.AppID(), headless.ExtensionID)
			return err
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	close(release)
	code(t, <-done, "STALE_PLAN")
	if records, receipts := f.counts(t); records != 0 || receipts != 0 {
		t.Fatalf("stale effect %d/%d", records, receipts)
	}
}

func TestPolicyRevocationAppliesToReplayQueryAndCommit(t *testing.T) {
	var revoked atomic.Bool
	arrived := make(chan struct{})
	release := make(chan struct{})
	var pause atomic.Bool
	f := setup(t, nil, func(o *core.Options) {
		o.Policy = func(_ context.Context, _ string, target json.RawMessage) error {
			if revoked.Load() {
				return fault.New("FORBIDDEN", "test.revoked")
			}
			var v map[string]string
			if err := json.Unmarshal(target, &v); err != nil {
				return err
			}
			if v["record_id"] != "r-1" {
				return fault.New("FORBIDDEN", "test.scope")
			}
			return nil
		}
		o.Checkpoint = func(ctx context.Context, p string) error {
			if pause.Load() && p == "after-plan" {
				close(arrived)
				select {
				case <-release:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			return nil
		}
	})
	op := f.op(t, 1)
	if _, err := f.engine.Invoke(context.Background(), op, payload("r-1", "0", "old")); err != nil {
		t.Fatal(err)
	}
	if _, err := f.engine.Invoke(context.Background(), f.op(t, 2), payload("r-2", "0", "denied")); err == nil {
		t.Fatal("outside scope accepted")
	}
	pause.Store(true)
	done := make(chan error, 1)
	op3 := f.op(t, 3)
	go func() { _, err := f.engine.Invoke(context.Background(), op3, payload("r-1", "1", "new")); done <- err }()
	<-arrived
	if err := f.engine.Exclusive(context.Background(), func(context.Context) error { revoked.Store(true); return nil }); err != nil {
		t.Fatal(err)
	}
	close(release)
	code(t, <-done, "FORBIDDEN")
	_, err := f.engine.Result(context.Background(), op, scope("r-1"))
	code(t, err, "FORBIDDEN")
	_, err = f.engine.Invoke(context.Background(), op, payload("r-1", "0", "old"))
	code(t, err, "FORBIDDEN")
	_, err = f.engine.Query(context.Background(), scope("r-1"))
	code(t, err, "FORBIDDEN")
	if records, receipts := f.counts(t); records != 1 || receipts != 1 {
		t.Fatalf("revoked effect %d/%d", records, receipts)
	}
}

func TestRollbackBeforeCommitAndResponseLossAfterCommit(t *testing.T) {
	for _, stage := range []string{"before-commit", "after-commit"} {
		t.Run(stage, func(t *testing.T) {
			var fail atomic.Bool
			fail.Store(true)
			f := setup(t, nil, func(o *core.Options) {
				o.Checkpoint = func(context.Context, string) error { return nil }
				o.Checkpoint = func(_ context.Context, p string) error {
					if p == stage && fail.Load() {
						return errors.New("injected")
					}
					return nil
				}
			})
			op := f.op(t, 1)
			_, err := f.engine.Invoke(context.Background(), op, payload("r-1", "0", "x"))
			if err == nil {
				t.Fatal("fault did not fire")
			}
			records, receipts := f.counts(t)
			if stage == "before-commit" {
				if records != 0 || receipts != 0 {
					t.Fatalf("partial rollback %d/%d", records, receipts)
				}
			} else {
				code(t, err, "COMMIT_UNKNOWN")
				if records != 1 || receipts != 1 {
					t.Fatalf("missing atomic commit %d/%d", records, receipts)
				}
			}
			fail.Store(false)
			r, err := f.engine.Invoke(context.Background(), op, payload("r-1", "0", "x"))
			if err != nil {
				t.Fatal(err)
			}
			checkValue(t, r, "X", "1")
			if records, receipts = f.counts(t); records != 1 || receipts != 1 {
				t.Fatalf("repeated effect %d/%d", records, receipts)
			}
		})
	}
}

func TestOperationWindowsRetirementClockRollbackAndRestart(t *testing.T) {
	var now atomic.Int64
	now.Store(fixedMillis)
	f := setup(t, nil, func(o *core.Options) { o.Now = func() time.Time { return time.UnixMilli(now.Load()) } })
	op := f.op(t, 1)
	unused := f.op(t, 2)
	if _, err := f.engine.Invoke(context.Background(), op, payload("r-1", "0", "x")); err != nil {
		t.Fatal(err)
	}
	if _, err := f.repo.CleanupReceipts(context.Background(), headless.CommandID, fixedMillis+headless.RetryWindowMS+1); err != nil {
		t.Fatal(err)
	}
	now.Store(fixedMillis - 1)
	_, err := f.engine.Invoke(context.Background(), op, payload("r-1", "0", "x"))
	code(t, err, "CONFLICT")
	_, err = f.engine.Invoke(context.Background(), unused, payload("r-2", "0", "x"))
	code(t, err, "CONFLICT")
	if _, receipts := f.counts(t); receipts != 0 {
		t.Fatalf("cleanup receipts=%d", receipts)
	}
	old := f.db.Ownership()
	oldGeneration := f.engine.Generation()
	if err = f.db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sqlite.Open(context.Background(), f.path, "test-app", false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if db.Ownership().HostEpoch == old.HostEpoch || db.Ownership().OwnerTerm != old.OwnerTerm+1 {
		t.Fatal("reused epoch")
	}
	e, err := core.NewEngine(db, sqlite.NewControl(db), headless.NewCommand(), f.opts)
	if err != nil {
		t.Fatal(err)
	}
	e.SetReady(true)
	if e.Generation() == oldGeneration {
		t.Fatal("reused generation")
	}
	got, err := e.Query(context.Background(), scope("r-1"))
	if err != nil {
		t.Fatal(err)
	}
	checkValue(t, core.Result{Value: got}, "X", "1")
}

func TestGateWaitCancellationAndNoSharedToExclusiveUpgrade(t *testing.T) {
	f := setup(t, nil, nil)
	held := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- f.engine.Exclusive(context.Background(), func(ctx context.Context) error {
			close(held)
			<-release
			return f.engine.Exclusive(ctx, func(context.Context) error { return nil })
		})
	}()
	<-held
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := f.engine.Invoke(ctx, f.op(t, 1), payload("r-1", "0", "x"))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel cause lost: %v", err)
	}
	close(release)
	code(t, <-done, "INVALID_ARGUMENT")
	if _, err = f.engine.Invoke(context.Background(), f.op(t, 2), payload("r-1", "0", "x")); err != nil {
		t.Fatal(err)
	}
}

func TestCancellationWhileWaitingForCommitGateReleasesAdmission(t *testing.T) {
	planned := make(chan struct{}, 1)
	f := setup(t, nil, func(o *core.Options) {
		o.Checkpoint = func(_ context.Context, stage string) error {
			if stage == "after-plan" {
				select {
				case planned <- struct{}{}:
				default:
				}
			}
			return nil
		}
	})
	held := make(chan struct{})
	release := make(chan struct{})
	exclusiveDone := make(chan error, 1)
	go func() {
		exclusiveDone <- f.engine.Exclusive(context.Background(), func(context.Context) error { close(held); <-release; return nil })
	}()
	<-held
	ctx, cancel := context.WithCancel(context.Background())
	op := f.op(t, 1)
	done := make(chan error, 1)
	go func() { _, err := f.engine.Invoke(ctx, op, payload("r-1", "0", "x")); done <- err }()
	<-planned
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("waiting cancellation cause lost: %v", err)
	}
	close(release)
	if err := <-exclusiveDone; err != nil {
		t.Fatal(err)
	}
	if records, receipts := f.counts(t); records != 0 || receipts != 0 {
		t.Fatalf("cancelled write %d/%d", records, receipts)
	}
	if _, err := f.engine.Invoke(context.Background(), op, payload("r-1", "0", "x")); err != nil {
		t.Fatalf("gate leaked after cancellation: %v", err)
	}
}

func TestBusinessCallbackCannotUpgradeSharedGate(t *testing.T) {
	var engine *core.Engine
	f := setup(t, nil, func(o *core.Options) {
		o.Checkpoint = func(ctx context.Context, stage string) error {
			if stage != "before-commit" {
				return nil
			}
			err := engine.Exclusive(ctx, func(context.Context) error { return errors.New("must not run") })
			var public *fault.Error
			if !errors.As(err, &public) || public.Reason != "gate.nested-control" {
				return fmt.Errorf("nested control accepted: %v", err)
			}
			return nil
		}
	})
	engine = f.engine
	if _, err := engine.Invoke(context.Background(), f.op(t, 1), payload("r-1", "0", "x")); err != nil {
		t.Fatal(err)
	}
}

func TestBoundedAdmissionAndBlockedTermCannotReopen(t *testing.T) {
	arrived := make(chan struct{})
	release := make(chan struct{})
	f := setup(t, nil, func(o *core.Options) {
		o.MaxInFlight = 1
		o.Checkpoint = func(ctx context.Context, p string) error {
			if p == "after-plan" {
				close(arrived)
				select {
				case <-release:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			return nil
		}
	})
	done := make(chan error, 1)
	op := f.op(t, 1)
	go func() { _, err := f.engine.Invoke(context.Background(), op, payload("r-1", "0", "x")); done <- err }()
	<-arrived
	_, err := f.engine.Invoke(context.Background(), f.op(t, 2), payload("r-2", "0", "x"))
	code(t, err, "RESOURCE_EXHAUSTED")
	f.engine.Block()
	f.engine.SetReady(true)
	close(release)
	code(t, <-done, "OWNERSHIP_LOST")
	_, err = f.engine.Query(context.Background(), scope("r-1"))
	code(t, err, "OWNERSHIP_LOST")
	if records, receipts := f.counts(t); records != 0 || receipts != 0 {
		t.Fatalf("blocked effect %d/%d", records, receipts)
	}
}

// The command receives only named reads; it cannot delete the Host's evidence
// by omitting a dependency from its returned, owner-defined plan.
type dependentCommand struct {
	core.Command
	queryID string
	input   json.RawMessage
	useText bool
}

func (c dependentCommand) Plan(ctx context.Context, reads core.ReadServices, in core.Input) (any, error) {
	result, err := reads.Query(ctx, c.queryID, c.input)
	if err != nil {
		return nil, err
	}
	if c.useText {
		var snapshot struct {
			Text   string `json:"text"`
			Exists bool   `json:"exists"`
		}
		if err := json.Unmarshal(result, &snapshot); err != nil {
			return nil, err
		}
		var input map[string]string
		if err := json.Unmarshal(in.Normalized, &input); err != nil {
			return nil, err
		}
		input["text"] = snapshot.Text
		if !snapshot.Exists {
			input["text"] = "absent-b"
		}
		in.Normalized, err = json.Marshal(input)
		if err != nil {
			return nil, err
		}
	}
	return c.Command.Plan(ctx, reads, in)
}

func TestHostRevalidatesReadDependenciesEvenWhenTargetAIsUnchanged(t *testing.T) {
	for _, test := range []struct {
		name, seed, mutate string
		wantConflict       bool
	}{
		{
			name:         "changed constraining B",
			seed:         `INSERT INTO example_transform_records VALUES('test-app','b','old-b',1,'seed')`,
			mutate:       `UPDATE example_transform_records SET text='new-b',revision=revision+1 WHERE record_id='b'`,
			wantConflict: true,
		},
		{
			name:         "absent B becomes present",
			mutate:       `INSERT INTO example_transform_records VALUES('test-app','b','new-b',1,'seed')`,
			wantConflict: true,
		},
		{
			name:   "unchanged B and unrelated write",
			seed:   `INSERT INTO example_transform_records VALUES('test-app','b','old-b',1,'seed')`,
			mutate: `INSERT INTO example_transform_records VALUES('test-app','unrelated','other',1,'seed')`,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			planned := make(chan struct{})
			release := make(chan struct{})
			f := setup(t, dependentCommand{Command: headless.NewCommand(), queryID: headless.QueryID, input: scope("b"), useText: true}, func(o *core.Options) {
				o.Checkpoint = func(ctx context.Context, stage string) error {
					if stage == "after-plan" {
						close(planned)
						select {
						case <-release:
						case <-ctx.Done():
							return ctx.Err()
						}
					}
					return nil
				}
			})
			write := func(statement string) {
				t.Helper()
				if statement == "" {
					return
				}
				if err := f.db.Write(context.Background(), f.db.Ownership().HostEpoch, func(ctx context.Context, tx storage.Tx) error {
					_, err := tx.Exec(ctx, statement)
					return err
				}); err != nil {
					t.Fatal(err)
				}
			}
			write(test.seed)
			op := f.op(t, 1)
			done := make(chan error, 1)
			go func() {
				_, err := f.engine.Invoke(context.Background(), op, payload("a", "0", "unused"))
				done <- err
			}()
			<-planned
			write(test.mutate)
			close(release)
			if err := <-done; test.wantConflict {
				code(t, err, "CONFLICT")
				if _, receipts := f.counts(t); receipts != 0 {
					t.Fatalf("stale plan wrote a receipt: %d", receipts)
				}
				if _, err := f.engine.Query(context.Background(), scope("a")); err == nil {
					t.Fatal("stale plan wrote A")
				}
			} else {
				if err != nil {
					t.Fatalf("unrelated update invalidated B: %v", err)
				}
				got, err := f.engine.Query(context.Background(), scope("a"))
				if err != nil {
					t.Fatal(err)
				}
				checkValue(t, core.Result{Value: got}, "OLD-B", "1")
			}
		})
	}
}

func TestNestedNamedReadCannotBroadenTheCallerScope(t *testing.T) {
	f := setup(t, dependentCommand{Command: headless.NewCommand(), queryID: headless.QueryID, input: scope("b")}, func(o *core.Options) {
		o.Policy = func(_ context.Context, _ string, target json.RawMessage) error {
			var resource map[string]string
			if err := json.Unmarshal(target, &resource); err != nil {
				return err
			}
			if resource["record_id"] != "a" {
				return fault.New("FORBIDDEN", "test.nested-query-scope")
			}
			return nil
		}
	})
	_, err := f.engine.Invoke(context.Background(), f.op(t, 1), payload("a", "0", "x"))
	code(t, err, "FORBIDDEN")
	if records, receipts := f.counts(t); records != 0 || receipts != 0 {
		t.Fatalf("nested query escalated %d/%d", records, receipts)
	}
}

type repositoryProbeCommand struct {
	core.Command
	probe func(core.TxRepositories) error
}

func (c repositoryProbeCommand) Commit(ctx context.Context, repositories core.TxRepositories, plan any, operationID string) (json.RawMessage, error) {
	if err := c.probe(repositories); err != nil {
		return nil, err
	}
	return c.Command.Commit(ctx, repositories, plan, operationID)
}

func TestBusinessCommitCannotBorrowAnotherOwnersPrivateRepository(t *testing.T) {
	f := setup(t, repositoryProbeCommand{Command: headless.NewCommand(), probe: func(repositories core.TxRepositories) error {
		_, err := repositories.Repository("fons.control", "module_selections")
		return err
	}}, nil)
	_, err := f.engine.Invoke(context.Background(), f.op(t, 1), payload("a", "0", "x"))
	code(t, err, "FORBIDDEN")
	view, err := f.repo.View(context.Background(), nil, headless.ModuleID, headless.ExtensionID)
	if err != nil || view.Desired != "enabled" || view.SelectionRevision != 1 {
		t.Fatalf("foreign-owner probe changed control state: %+v %v", view, err)
	}
	if records, receipts := f.counts(t); records != 0 || receipts != 0 {
		t.Fatalf("foreign-owner probe wrote %d/%d", records, receipts)
	}
}

func TestOwnerRepositoryCapabilityHasNoRawSQLAndCannotWriteAnotherTarget(t *testing.T) {
	for _, test := range []struct {
		name  string
		probe func(core.TxRepositories) error
		want  string
	}{
		{name: "typed owner capability", probe: func(repositories core.TxRepositories) error {
			if _, raw := repositories.(storage.Tx); raw {
				return errors.New("repository registry exposes raw SQL")
			}
			writer, err := repositories.Repository(headless.ModuleID, headless.RepositoryID)
			if err != nil {
				return err
			}
			if _, raw := writer.(storage.Tx); raw {
				return errors.New("typed writer exposes raw SQL")
			}
			if _, ok := writer.(headless.RecordWriter); !ok {
				return errors.New("missing owner writer")
			}
			return nil
		}},
		{name: "writer keeps authorized target", probe: func(repositories core.TxRepositories) error {
			capability, err := repositories.Repository(headless.ModuleID, headless.RepositoryID)
			if err != nil {
				return err
			}
			_, err = capability.(headless.RecordWriter).Put(context.Background(), headless.RecordMutation{RecordID: "b", Text: "unapproved", ExpectedRevision: 0}, "test-probe")
			return err
		}, want: "FORBIDDEN"},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := setup(t, repositoryProbeCommand{Command: headless.NewCommand(), probe: test.probe}, nil)
			_, err := f.engine.Invoke(context.Background(), f.op(t, 1), payload("a", "0", "x"))
			if test.want != "" {
				code(t, err, test.want)
				if records, receipts := f.counts(t); records != 0 || receipts != 0 {
					t.Fatalf("unauthorized target wrote %d/%d", records, receipts)
				}
			} else if err != nil {
				t.Fatal(err)
			}
		})
	}
}

const collectionQueryID = "example.transform.test.collection"

type collectionCommand struct{ core.Command }

func (c collectionCommand) Plan(ctx context.Context, reads core.ReadServices, in core.Input) (any, error) {
	result, err := reads.Query(ctx, collectionQueryID, json.RawMessage(`{}`))
	if err != nil {
		return nil, err
	}
	var predicate struct {
		Count int `json:"count,string"`
	}
	if err := json.Unmarshal(result, &predicate); err != nil {
		return nil, err
	}
	if predicate.Count >= 1 {
		return nil, fault.New("CONFLICT", "test.collection-at-most-one")
	}
	return c.Command.Plan(ctx, reads, in)
}

type collectionRevisionWriter struct {
	headless.RecordWriter
	tx storage.Tx
}

func (w collectionRevisionWriter) Put(ctx context.Context, mutation headless.RecordMutation, operationID string) (json.RawMessage, error) {
	result, err := w.RecordWriter.Put(ctx, mutation, operationID)
	if err != nil {
		return nil, err
	}
	_, err = w.tx.Exec(ctx, `UPDATE test_collection_version SET revision=revision+1 WHERE id=1`)
	return result, err
}

func TestCollectionPredicateAndRevisionPreventConcurrentCardinalityViolation(t *testing.T) {
	arrived := make(chan struct{}, 2)
	release := make(chan struct{})
	f := setup(t, collectionCommand{headless.NewCommand()}, func(o *core.Options) {
		o.Queries = append(o.Queries, core.QueryBinding{
			ID: collectionQueryID, Owner: headless.ModuleID,
			Validate: func(raw json.RawMessage) (json.RawMessage, json.RawMessage, error) {
				if string(raw) != `{}` {
					return nil, nil, fault.New("INVALID_ARGUMENT", "test.collection-input")
				}
				return json.RawMessage(`{}`), scope("collection"), nil
			},
			Read: func(ctx context.Context, tx storage.Tx, appID string, _ json.RawMessage) (json.RawMessage, error) {
				var count, revision int64
				if err := tx.QueryRow(ctx, `SELECT (SELECT count(*) FROM example_transform_records WHERE app_id=?),revision FROM test_collection_version WHERE id=1`, appID).Scan(&count, &revision); err != nil {
					return nil, err
				}
				return json.Marshal(map[string]string{"count": fmt.Sprint(count), "revision": fmt.Sprint(revision)})
			},
		})
		for index, binding := range o.Repositories {
			if binding.ID == headless.RepositoryID {
				factory := binding.Bind
				o.Repositories[index].Bind = func(ctx context.Context, tx storage.Tx, appID string, target json.RawMessage) (any, error) {
					repository, err := factory(ctx, tx, appID, target)
					if err != nil {
						return nil, err
					}
					return collectionRevisionWriter{RecordWriter: repository.(headless.RecordWriter), tx: tx}, nil
				}
			}
		}
		o.Checkpoint = func(ctx context.Context, stage string) error {
			if stage == "after-plan" {
				arrived <- struct{}{}
				select {
				case <-release:
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			return nil
		}
	})
	if err := f.db.Write(context.Background(), f.db.Ownership().HostEpoch, func(ctx context.Context, tx storage.Tx) error {
		if _, err := tx.Exec(ctx, `CREATE TABLE test_collection_version(id INTEGER PRIMARY KEY,revision INTEGER NOT NULL)`); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO test_collection_version VALUES(1,1)`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	errs := make(chan error, 2)
	for i := 0; i < 2; i++ {
		operation, recordID := f.op(t, i+1), fmt.Sprintf("c-%d", i)
		go func() {
			_, err := f.engine.Invoke(context.Background(), operation, payload(recordID, "0", "x"))
			errs <- err
		}()
	}
	<-arrived
	<-arrived
	close(release)
	a, b := <-errs, <-errs
	if (a == nil) == (b == nil) {
		t.Fatalf("need one accepted collection insertion: %v %v", a, b)
	}
	if a != nil {
		code(t, a, "CONFLICT")
	}
	if b != nil {
		code(t, b, "CONFLICT")
	}
	if records, receipts := f.counts(t); records != 1 || receipts != 1 {
		t.Fatalf("collection violated cardinality or atomic receipt: %d/%d", records, receipts)
	}
	if err := f.db.Read(context.Background(), func(ctx context.Context, tx storage.Tx) error {
		var revision int64
		if err := tx.QueryRow(ctx, `SELECT revision FROM test_collection_version WHERE id=1`).Scan(&revision); err != nil {
			return err
		}
		if revision != 2 {
			return fmt.Errorf("collection write did not atomically advance revision: %d", revision)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// A fresh plan must enforce the predicate too, rather than merely rejecting
	// the two old plans when they race.
	_, err := f.engine.Invoke(context.Background(), f.op(t, 3), payload("c-2", "0", "x"))
	code(t, err, "CONFLICT")
}
