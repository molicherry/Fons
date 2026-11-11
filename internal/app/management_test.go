package app

import (
	"context"
	"errors"
	"testing"

	"fons.dev/fons/examples/headless"
	"fons.dev/fons/internal/control"
	"fons.dev/fons/internal/storage"
)

type failingMigrationDatabase struct {
	storage.Database
	err error
}

func (d failingMigrationDatabase) Migrate(context.Context, string, []storage.Migration) error {
	return d.err
}

type cancelConfirmedMigrationDatabase struct {
	storage.Database
	cancel context.CancelFunc
}

func (d cancelConfirmedMigrationDatabase) Migrate(ctx context.Context, epoch string, migrations []storage.Migration) error {
	err := d.Database.Migrate(ctx, epoch, migrations)
	if err == nil {
		d.cancel()
	}
	return err
}

func TestConfirmedMigrationFinalizesDespiteRequestCancellation(t *testing.T) {
	h := fixtureHost(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h.db = cancelConfirmedMigrationDatabase{Database: h.db, cancel: cancel}
	op, err := h.migrate(ctx, "primary", headless.ModuleID, "confirmed-before-cancel")
	if err != nil {
		t.Fatal(err)
	}
	if ctx.Err() != context.Canceled || op.State != "succeeded" || !op.Effective {
		t.Fatalf("confirmed migration lost its terminal record: ctx=%v op=%+v", ctx.Err(), op)
	}
	durable, err := h.repo.Operation(context.Background(), op.OperationID)
	if err != nil {
		t.Fatal(err)
	}
	if durable.State != "succeeded" || !durable.Effective {
		t.Fatalf("durable result=%+v", durable)
	}
}

func TestMigrationUncertaintyKeepsAdmissionClosed(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		code string
	}{
		{"unknown", storage.ErrCommitUnknown, "COMMIT_UNKNOWN"},
		{"ownership-lost", storage.ErrOwnershipLost, "OWNERSHIP_LOST"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := fixtureHost(t)
			h.db = failingMigrationDatabase{Database: h.db, err: tc.err}
			_, err := h.migrate(context.Background(), "primary", headless.ModuleID, "migration-"+tc.name)
			assertCode(t, err, tc.code)
			if h.getState() != "blocked" {
				t.Fatalf("migration uncertainty reopened Host: %s", h.getState())
			}
			h.refreshReady()
			h.engine.SetReady(true)
			_, err = h.engine.Window(context.Background(), hostTestInput)
			assertCode(t, err, "OWNERSHIP_LOST")
			_, err = h.engine.Invoke(context.Background(), "unused", hostTestInput)
			assertCode(t, err, "OWNERSHIP_LOST")
			if err := h.db.Read(context.Background(), func(ctx context.Context, tx storage.Tx) error {
				var facts, receipts int
				if err := tx.QueryRow(ctx, "SELECT count(*) FROM example_transform_records").Scan(&facts); err != nil {
					return err
				}
				if err := tx.QueryRow(ctx, "SELECT count(*) FROM fons_command_receipts").Scan(&receipts); err != nil {
					return err
				}
				if facts != 0 || receipts != 0 {
					t.Fatalf("blocked migration wrote %d facts / %d receipts", facts, receipts)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

type cancelRegisteredRepository struct {
	control.Repository
	cancel     context.CancelFunc
	failFinish error
}

func (r *cancelRegisteredRepository) StageModuleChange(ctx context.Context, c control.ModuleChange) (control.Operation, bool, error) {
	op, created, err := r.Repository.StageModuleChange(ctx, c)
	if err == nil && created {
		r.cancel()
	}
	return op, created, err
}
func (r *cancelRegisteredRepository) FinishOperation(ctx context.Context, id, state, step, code string) (control.Operation, error) {
	if r.failFinish != nil {
		return control.Operation{}, r.failFinish
	}
	if ctx.Err() != nil {
		return control.Operation{}, ctx.Err()
	}
	return r.Repository.FinishOperation(ctx, id, state, step, code)
}
func TestCanceledRegisteredModuleChangeHasDurableOutcome(t *testing.T) {
	h := fixtureHost(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h.repo = &cancelRegisteredRepository{Repository: h.repo, cancel: cancel}
	change := control.ModuleChange{ModuleID: headless.ModuleID, Desired: "disabled", ExpectedRevision: 1, OperationID: "cancel-registered"}
	op, err := h.changeModule(ctx, change)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error=%v", err)
	}
	if op.State != "failed" || op.Effective {
		t.Fatalf("unapplied cancellation result=%+v", op)
	}
	for range 3 {
		op, err = h.changeModule(context.Background(), change)
		if err != nil {
			t.Fatal(err)
		}
		if op.State != "failed" || op.Step != "desired-not-applied" || op.Effective {
			t.Fatalf("retry lost terminal result: %+v", op)
		}
	}
	mods, err := h.repo.Modules(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if mods[0].Desired != "enabled" || mods[0].Revision != 1 {
		t.Fatalf("cancellation applied desired: %+v", mods)
	}
	if h.getState() != "ready" {
		t.Fatalf("definite canceled change blocked unaffected Host: %s", h.getState())
	}
	if _, err = h.engine.Window(context.Background(), hostTestInput); err != nil {
		t.Fatal(err)
	}
}
func TestCanceledModuleChangeFinalizationFailureBlocksHost(t *testing.T) {
	h := fixtureHost(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h.repo = &cancelRegisteredRepository{Repository: h.repo, cancel: cancel, failFinish: storage.ErrCommitUnknown}
	_, err := h.changeModule(ctx, control.ModuleChange{ModuleID: headless.ModuleID, Desired: "disabled", ExpectedRevision: 1, OperationID: "cancel-unconfirmed"})
	assertCode(t, err, "COMMIT_UNKNOWN")
	if h.getState() != "blocked" {
		t.Fatalf("uncertain finalization reopened Host: %s", h.getState())
	}
	_, err = h.engine.Window(context.Background(), hostTestInput)
	assertCode(t, err, "OWNERSHIP_LOST")
	op, err := h.repo.Operation(context.Background(), "cancel-unconfirmed")
	if err != nil {
		t.Fatal(err)
	}
	if op.State == "failed" || op.State == "succeeded" {
		t.Fatalf("fabricated terminal state: %+v", op)
	}
}

type unknownAppliedRepository struct{ control.Repository }

func (r unknownAppliedRepository) ApplyModuleChange(ctx context.Context, c control.ModuleChange) (control.Operation, error) {
	op, err := r.Repository.ApplyModuleChange(ctx, c)
	if err != nil {
		return op, err
	}
	return op, storage.ErrCommitUnknown
}
func TestUnknownAppliedModuleChangeIsNotMarkedFailed(t *testing.T) {
	h := fixtureHost(t)
	h.repo = unknownAppliedRepository{Repository: h.repo}
	_, err := h.changeModule(context.Background(), control.ModuleChange{ModuleID: headless.ModuleID, Desired: "disabled", ExpectedRevision: 1, OperationID: "desired-unknown"})
	assertCode(t, err, "COMMIT_UNKNOWN")
	if h.getState() != "blocked" {
		t.Fatalf("unknown desired reopened Host: %s", h.getState())
	}
	op, err := h.repo.Operation(context.Background(), "desired-unknown")
	if err != nil {
		t.Fatal(err)
	}
	if op.State == "failed" || op.Effective || op.Step != "desired-committed" {
		t.Fatalf("unknown desired fabricated rollback/effect: %+v", op)
	}
	mods, err := h.repo.Modules(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if mods[0].Desired != "disabled" || mods[0].Revision != 2 {
		t.Fatalf("positive committed control not established: %+v", mods)
	}
}
