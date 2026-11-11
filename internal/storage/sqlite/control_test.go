package sqlite_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fons.dev/fons/internal/control"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/storage/sqlite"
)

const controlCommand = "example.transform.put"
const controlModule = "example.transform"
const controlBinding = "example.transform.normalize"

func controlSeed() control.Seed {
	return control.Seed{
		Modules:  []control.ModuleSeed{{ID: controlModule, Release: "sha256:test-build", ContractVersion: "1.0.0", Config: json.RawMessage(`{}`)}},
		Bindings: []control.BindingSeed{{ID: controlBinding, ContractVersion: "1.0.0", ProviderID: "builtin.ascii"}},
		Windows:  []control.WindowSeed{{CommandID: controlCommand, RetryWindowMS: 86400000}},
	}
}

func controlDB(t *testing.T) (*sqlite.Store, *sqlite.ControlRepository) {
	t.Helper()
	ctx := context.Background()
	db, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "primary.db"), "test-app", true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err = db.Migrate(ctx, db.Ownership().HostEpoch, sqlite.ControlMigrations()); err != nil {
		t.Fatal(err)
	}
	r := sqlite.NewControl(db)
	if err = r.Seed(ctx, controlSeed()); err != nil {
		t.Fatal(err)
	}
	return db, r
}

func wantControlCode(t *testing.T, err error, code string) {
	t.Helper()
	if err == nil || fault.Public(err).Code != code {
		t.Fatalf("want %s; got %v", code, err)
	}
}

func TestControlSeedRetainsWindowAndSelections(t *testing.T) {
	_, r := controlDB(t)
	ctx := context.Background()
	w, err := r.Window(ctx, nil, controlCommand)
	if err != nil {
		t.Fatal(err)
	}
	c := control.ModuleChange{OperationID: "disable-1", ModuleID: controlModule, Desired: "disabled", ExpectedRevision: 1, Digest: strings.Repeat("1", 64)}
	if _, created, err := r.StageModuleChange(ctx, c); err != nil || !created {
		t.Fatalf("stage: %v %v", created, err)
	}
	if _, err = r.ApplyModuleChange(ctx, c); err != nil {
		t.Fatal(err)
	}
	if err = r.Seed(ctx, controlSeed()); err != nil {
		t.Fatal(err)
	}
	w2, err := r.Window(ctx, nil, controlCommand)
	if err != nil || w2 != w {
		t.Fatalf("window reset: %#v %#v %v", w, w2, err)
	}
	modules, err := r.Modules(ctx)
	if err != nil || len(modules) != 1 || modules[0].Desired != "disabled" || modules[0].Revision != 2 {
		t.Fatalf("selection overwritten: %+v %v", modules, err)
	}
	bad := controlSeed()
	bad.Windows[0].RetryWindowMS++
	wantControlCode(t, r.Seed(ctx, bad), "UNSUPPORTED_VERSION")
	bad = controlSeed()
	bad.Modules[0].Release = "sha256:another"
	wantControlCode(t, r.Seed(ctx, bad), "UNSUPPORTED_VERSION")
	bad = controlSeed()
	bad.Modules = nil
	wantControlCode(t, r.Seed(ctx, bad), "UNSUPPORTED_VERSION")
}

func TestControlSelectionCASAndOperationReplay(t *testing.T) {
	_, r := controlDB(t)
	ctx := context.Background()
	c1 := control.ModuleChange{OperationID: "one", ModuleID: controlModule, Desired: "disabled", ExpectedRevision: 1, Digest: strings.Repeat("a", 64)}
	c2 := c1
	c2.OperationID = "two"
	c2.Digest = strings.Repeat("b", 64)
	for _, c := range []control.ModuleChange{c1, c2} {
		if _, _, err := r.StageModuleChange(ctx, c); err != nil {
			t.Fatal(err)
		}
	}
	o, err := r.ApplyModuleChange(ctx, c1)
	if err != nil || o.State != "running" || o.Effective {
		t.Fatalf("desired != effective: %+v %v", o, err)
	}
	_, err = r.ApplyModuleChange(ctx, c2)
	wantControlCode(t, err, "CONFLICT")
	o, err = r.FinishOperation(ctx, c1.OperationID, "succeeded", "effective", "")
	if err != nil || !o.Effective {
		t.Fatalf("finish: %+v %v", o, err)
	}
	old, created, err := r.StageModuleChange(ctx, c1)
	if err != nil || created || old.State != "succeeded" {
		t.Fatalf("replay: %+v %v %v", old, created, err)
	}
	c1.Digest = strings.Repeat("c", 64)
	_, _, err = r.StageModuleChange(ctx, c1)
	wantControlCode(t, err, "CONFLICT")
	modules, err := r.Modules(ctx)
	if err != nil || modules[0].Revision != 2 {
		t.Fatalf("CAS wrote twice: %+v %v", modules, err)
	}
	pending, err := r.PendingOperations(ctx)
	if err != nil || len(pending) != 1 || pending[0].OperationID != "two" {
		t.Fatalf("pending: %+v %v", pending, err)
	}
}

func TestControlCommittedSelectionCanReconcileAfterRestart(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "reconcile.db")
	db, err := sqlite.Open(ctx, path, "test-app", true)
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Migrate(ctx, db.Ownership().HostEpoch, sqlite.ControlMigrations()); err != nil {
		db.Close()
		t.Fatal(err)
	}
	r := sqlite.NewControl(db)
	if err = r.Seed(ctx, controlSeed()); err != nil {
		db.Close()
		t.Fatal(err)
	}
	c := control.ModuleChange{OperationID: "pending-install", ModuleID: controlModule, Desired: "disabled", ExpectedRevision: 1, Digest: strings.Repeat("1", 64)}
	if _, _, err = r.StageModuleChange(ctx, c); err != nil {
		db.Close()
		t.Fatal(err)
	}
	_, err = r.FinishOperation(ctx, c.OperationID, "succeeded", "reconciled-current-view", "")
	wantControlCode(t, err, "INVALID_ARGUMENT")
	_, err = r.FinishOperation(ctx, c.OperationID, "pending-reconcile", "desired-committed/runtime-unconfirmed", "INTERNAL")
	wantControlCode(t, err, "INVALID_ARGUMENT")
	if _, err = r.ApplyModuleChange(ctx, c); err != nil {
		db.Close()
		t.Fatal(err)
	}
	_, err = r.FinishOperation(ctx, c.OperationID, "pending-reconcile", "desired-committed/forged", "INTERNAL")
	wantControlCode(t, err, "INVALID_ARGUMENT")
	_, err = r.FinishOperation(ctx, c.OperationID, "pending-reconcile", "runtime-unconfirmed", "INTERNAL")
	wantControlCode(t, err, "INVALID_ARGUMENT")
	op, err := r.FinishOperation(ctx, c.OperationID, "pending-reconcile", "desired-committed/runtime-unconfirmed", "INTERNAL")
	if err != nil || op.State != "pending-reconcile" || op.Effective {
		db.Close()
		t.Fatalf("pending runtime: %+v %v", op, err)
	}
	op, err = r.ApplyModuleChange(ctx, c)
	if err != nil || op.State != "pending-reconcile" {
		db.Close()
		t.Fatalf("pending replay tried CAS again: %+v %v", op, err)
	}
	oldEpoch := db.Ownership().HostEpoch
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = sqlite.Open(ctx, path, "test-app", false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if db.Ownership().HostEpoch == oldEpoch {
		t.Fatal("restart reused epoch")
	}
	if err = sqlite.ControlCompatible(ctx, db); err != nil {
		t.Fatal(err)
	}
	r = sqlite.NewControl(db)
	modules, err := r.Modules(ctx)
	if err != nil || len(modules) != 1 || modules[0].Desired != "disabled" || modules[0].Revision != 2 {
		t.Fatalf("recovery desired: %+v %v", modules, err)
	}
	op, err = r.FinishOperation(ctx, c.OperationID, "succeeded", "reconciled-current-view", "")
	if err != nil || !op.Effective || op.State != "succeeded" {
		t.Fatalf("restart could not finish installed view: %+v %v", op, err)
	}
	modules, err = r.Modules(ctx)
	if err != nil || modules[0].Revision != 2 {
		t.Fatalf("recovery repeated selection CAS: %+v %v", modules, err)
	}
}

func TestControlRecoveryCompatibilityDoesNotMigrateBusiness(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name, sql  string
		compatible bool
	}{
		{"business-release-mismatch", `UPDATE module_selections SET release='unknown-release'`, true},
		{"business-checksum-mismatch", `INSERT INTO schema_migrations(app_id,source_id,owner,migration_id,checksum,state,host_epoch,started_at,finished_at,error_code) SELECT app_id,'primary','example.transform','0001','` + strings.Repeat("b", 64) + `','applied',host_epoch,1,1,NULL FROM fons_ownership`, true},
		{"control-checksum-mismatch", `UPDATE schema_migrations SET checksum='` + strings.Repeat("c", 64) + `' WHERE owner='fons.control'`, false},
		{"unknown-control-migration", `INSERT INTO schema_migrations(app_id,source_id,owner,migration_id,checksum,state,host_epoch,started_at,finished_at,error_code) SELECT app_id,'primary','fons.control','0002','` + strings.Repeat("d", 64) + `','applied',host_epoch,1,1,NULL FROM fons_ownership`, false},
		{"unapplied-control-migration", `UPDATE schema_migrations SET state='failed',error_code='MIGRATION_FAILED' WHERE owner='fons.control'`, false},
		{"control-format-mismatch", `UPDATE fons_meta SET framework_schema=2`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, _ := controlDB(t)
			if err := sqlite.ControlCompatible(ctx, db); err != nil {
				t.Fatalf("clean control incompatible: %v", err)
			}
			if err := db.Write(ctx, db.Ownership().HostEpoch, func(ctx context.Context, tx storage.Tx) error { _, err := tx.Exec(ctx, tc.sql); return err }); err != nil {
				t.Fatal(err)
			}
			err := sqlite.ControlCompatible(ctx, db)
			if tc.compatible {
				if err != nil {
					t.Fatalf("business incompatibility hid recovery channel: %v", err)
				}
			} else {
				wantControlCode(t, err, "UNSUPPORTED_VERSION")
			}
		})
	}
}

func TestControlObservationGenerationCannotGoBackward(t *testing.T) {
	db, r := controlDB(t)
	ctx := context.Background()
	o := control.Observation{ModuleID: controlModule, HostEpoch: db.Ownership().HostEpoch, Generation: "generation-one", State: "ready", SelectionRevision: 1, ConfigRevision: 1}
	if err := r.Observe(ctx, o); err != nil {
		t.Fatal(err)
	}
	newO := o
	newO.Generation = "generation-two"
	newO.State = "preparing"
	wantControlCode(t, r.Observe(ctx, newO), "STALE_PLAN")
	newO.ExpectedGeneration = o.Generation
	if err := r.Observe(ctx, newO); err != nil {
		t.Fatal(err)
	}
	o.State = "failed"
	wantControlCode(t, r.Observe(ctx, o), "STALE_PLAN")
	newO.HostEpoch = "previous-epoch"
	wantControlCode(t, r.Observe(ctx, newO), "OWNERSHIP_LOST")
	modules, err := r.Modules(ctx)
	if err != nil || modules[0].Observation.Generation != "generation-two" {
		t.Fatalf("late instance overwrote: %+v %v", modules, err)
	}
	change := control.ModuleChange{OperationID: "observation-disable", ModuleID: controlModule, Desired: "disabled", ExpectedRevision: 1, Digest: strings.Repeat("f", 64)}
	if _, _, err = r.StageModuleChange(ctx, change); err != nil {
		t.Fatal(err)
	}
	if _, err = r.ApplyModuleChange(ctx, change); err != nil {
		t.Fatal(err)
	}
	newO.HostEpoch = db.Ownership().HostEpoch
	newO.State = "stopped"
	newO.SelectionRevision = 2
	if err = r.Observe(ctx, newO); err != nil {
		t.Fatal(err)
	}
	newO.SelectionRevision = 1
	newO.State = "ready"
	wantControlCode(t, r.Observe(ctx, newO), "STALE_PLAN")
}

func testReceipt(t *testing.T, r *sqlite.ControlRepository, epoch string, issued int64, nonce string) control.Receipt {
	t.Helper()
	w, err := r.Window(context.Background(), nil, controlCommand)
	if err != nil {
		t.Fatal(err)
	}
	return control.Receipt{Key: control.ReceiptKey{CommandID: controlCommand, IdempotencyScope: "deployment", OperationID: fmt.Sprintf("%s.%013d.%s", w.WindowEpoch, issued, strings.Repeat(nonce, 32))}, IssuedAt: issued, WindowEpoch: w.WindowEpoch, ContractVersion: "1.0.0", Digest: strings.Repeat("d", 64), Target: json.RawMessage(`{"record_id":"r-1"}`), Outcome: "succeeded", ResultContract: "1.0.0", Result: json.RawMessage(`{"record_id":"r-1","text":"VALUE","revision":"1"}`), HostEpoch: epoch, SourceGeneration: "source-generation", CommittedAt: issued, RetainUntil: issued + w.RetryWindowMS}
}

func TestControlReceiptIsAtomicAndImmutable(t *testing.T) {
	db, r := controlDB(t)
	ctx := context.Background()
	epoch := db.Ownership().HostEpoch
	o := testReceipt(t, r, epoch, time.Now().UnixMilli(), "a")
	rollback := errors.New("test rollback")
	err := db.Write(ctx, epoch, func(ctx context.Context, tx storage.Tx) error {
		if _, err := tx.Exec(ctx, `CREATE TABLE test_business(value INTEGER)`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO test_business(value) VALUES(1)`); err != nil {
			return err
		}
		if err := r.PutReceipt(ctx, tx, o); err != nil {
			return err
		}
		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatal(err)
	}
	_, err = r.Receipt(ctx, nil, o.Key)
	wantControlCode(t, err, "NOT_FOUND")
	err = db.Read(ctx, func(ctx context.Context, tx storage.Tx) error {
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM sqlite_master WHERE name='test_business'`).Scan(&n); err != nil {
			return err
		}
		if n != 0 {
			return fmt.Errorf("business DDL survived rollback: count=%d", n)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Write(ctx, epoch, func(ctx context.Context, tx storage.Tx) error { return r.PutReceipt(ctx, tx, o) }); err != nil {
		t.Fatal(err)
	}
	err = db.Write(ctx, epoch, func(ctx context.Context, tx storage.Tx) error {
		changed := o
		changed.Result = json.RawMessage(`{"text":"CHANGED"}`)
		return r.PutReceipt(ctx, tx, changed)
	})
	wantControlCode(t, err, "CONFLICT")
	got, err := r.Receipt(ctx, nil, o.Key)
	if err != nil || string(got.Result) != string(o.Result) {
		t.Fatalf("receipt mutated: %+v %v", got, err)
	}
}

func TestControlMaintenanceOperationIsIndependent(t *testing.T) {
	_, r := controlDB(t)
	ctx := context.Background()
	o, created, err := r.StageMaintenance(ctx, "migrate-one", "database.migrate", "fons.control", strings.Repeat("e", 64))
	if err != nil || !created || o.Kind != "database.migrate" || o.ExpectedRevision != 0 || o.Effective {
		t.Fatalf("maintenance stage: %+v %v %v", o, created, err)
	}
	o, err = r.FinishOperation(ctx, o.OperationID, "succeeded", "verified", "")
	if err != nil || !o.Effective {
		t.Fatalf("maintenance finish: %+v %v", o, err)
	}
	_, created, err = r.StageMaintenance(ctx, "migrate-one", "database.migrate", "fons.control", strings.Repeat("e", 64))
	if err != nil || created {
		t.Fatalf("maintenance replay: %v %v", created, err)
	}
	_, _, err = r.StageMaintenance(ctx, "migrate-one", "database.migrate", "example.transform", strings.Repeat("e", 64))
	wantControlCode(t, err, "CONFLICT")
}

func TestControlMigrationMatchesDesignDDL(t *testing.T) {
	// The deployed migration deliberately excludes independent bootstrap tables
	// and the example owner's table; compare the remaining normative DDL.
	doc, err := os.ReadFile("../../../docs/contracts/core-control.sqlite.sql")
	if err != nil {
		t.Fatal(err)
	}
	s := string(doc)
	expected := s[strings.Index(s, "CREATE TABLE fons_meta"):strings.Index(s, "CREATE TABLE schema_migrations")] + s[strings.Index(s, "-- The following two tables"):strings.Index(s, "-- Owned only by the headless example")]
	normalize := func(sql string) string {
		var lines []string
		for _, line := range strings.Split(sql, "\n") {
			if !strings.HasPrefix(strings.TrimSpace(line), "--") {
				lines = append(lines, line)
			}
		}
		return strings.Join(strings.Fields(strings.Join(lines, "\n")), " ")
	}
	migrations := sqlite.ControlMigrations()
	if len(migrations) != 1 || normalize(migrations[0].SQL) != normalize(expected) {
		t.Fatal("executable control migration differs from CORE-04 design DDL")
	}
}

func TestControlReceiptSourceMismatch(t *testing.T) {
	db, r := controlDB(t)
	other, _ := controlDB(t)
	ctx := context.Background()
	o := testReceipt(t, r, db.Ownership().HostEpoch, time.Now().UnixMilli(), "b")
	err := other.Write(ctx, other.Ownership().HostEpoch, func(ctx context.Context, tx storage.Tx) error { return r.PutReceipt(ctx, tx, o) })
	wantControlCode(t, err, "INVALID_ARGUMENT")
	err = other.Read(ctx, func(ctx context.Context, tx storage.Tx) error {
		_, err := r.Window(ctx, tx, controlCommand)
		return err
	})
	wantControlCode(t, err, "INVALID_ARGUMENT")
}

func TestControlCleanupWatermarkSurvivesClockRollback(t *testing.T) {
	db, r := controlDB(t)
	ctx := context.Background()
	now := time.Now().UnixMilli()
	old := now - 2*86400000
	o := testReceipt(t, r, db.Ownership().HostEpoch, old, "c")
	boundary := testReceipt(t, r, db.Ownership().HostEpoch, now-86400000, "d")
	err := db.Write(ctx, db.Ownership().HostEpoch, func(ctx context.Context, tx storage.Tx) error {
		if err := r.PutReceipt(ctx, tx, o); err != nil {
			return err
		}
		return r.PutReceipt(ctx, tx, boundary)
	})
	if err != nil {
		t.Fatal(err)
	}
	removed, err := r.CleanupReceipts(ctx, controlCommand, now)
	if err != nil || removed != 1 {
		t.Fatalf("cleanup: %d %v", removed, err)
	}
	_, err = r.Receipt(ctx, nil, o.Key)
	wantControlCode(t, err, "NOT_FOUND")
	if _, err = r.Receipt(ctx, nil, boundary.Key); err != nil {
		t.Fatalf("boundary deleted: %v", err)
	}
	w, err := r.Window(ctx, nil, controlCommand)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.CleanupReceipts(ctx, controlCommand, old); err != nil {
		t.Fatal(err)
	}
	w2, err := r.Window(ctx, nil, controlCommand)
	if err != nil || w2.RetiredBeforeMS != w.RetiredBeforeMS {
		t.Fatalf("watermark regressed: %+v %+v %v", w, w2, err)
	}
}
