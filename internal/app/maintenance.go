package app

import (
	"context"
	"errors"
	"time"

	"fons.dev/fons/internal/control"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/jsonwire"
	"fons.dev/fons/internal/local"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/storage/sqlite"
)

func maintenanceTarget(source, owner, id string) error {
	if source != "primary" || (owner != "fons.control" && owner != "example.transform") || !validID(id) || len(id) > 128 {
		return fault.New("INVALID_ARGUMENT", "migration.target")
	}
	return nil
}
func performMigrate(ctx context.Context, db storage.Database, repo control.Repository, source, owner, id string) (control.Operation, error) {
	if err := maintenanceTarget(source, owner, id); err != nil {
		return control.Operation{}, err
	}
	digest, err := jsonwire.Digest(map[string]string{"kind": "database.migrate", "source_id": source, "owner": owner})
	if err != nil {
		return control.Operation{}, err
	}
	op, created, err := repo.StageMaintenance(ctx, id, "database.migrate", owner, digest)
	if err != nil || !created {
		return op, err
	}
	if err = db.Migrate(ctx, db.Ownership().HostEpoch, migrations()); err != nil {
		state := "failed"
		if errors.Is(err, storage.ErrCommitUnknown) {
			state = "pending-reconcile"
		}
		// The request may already have been canceled. Diagnostic finalization is
		// bounded independently while the caller still holds the gate/store lock.
		cleanup, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		finished, finishErr := repo.FinishOperation(cleanup, id, state, "migration-unconfirmed", fault.Public(ownershipError(err)).Code)
		if finishErr == nil {
			op = finished
		}
		// Keep storage sentinel identity until the Host has decided admission.
		return op, errors.Join(err, finishErr)
	}
	// Migration completion is already confirmed; losing the request deadline
	// must not leave its registration staged or pretend the DDL rolled back.
	cleanup, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	finished, err := repo.FinishOperation(cleanup, id, "succeeded", "migrations-verified", "")
	if err != nil {
		return op, err
	}
	return finished, nil
}
func (h *host) migrate(ctx context.Context, source, owner, id string) (control.Operation, error) {
	if err := maintenanceTarget(source, owner, id); err != nil {
		return control.Operation{}, err
	}
	select {
	case h.coordinator <- struct{}{}:
		defer func() { <-h.coordinator }()
	case <-ctx.Done():
		return control.Operation{}, ctx.Err()
	}
	if state := h.getState(); state == "stopping" || state == "stopped" || state == "needs-restart" {
		return control.Operation{}, fault.New("NOT_READY", "host.stopping")
	}
	h.engine.SetReady(false)
	var op control.Operation
	err := h.engine.Exclusive(ctx, func(ctx context.Context) error {
		var e error
		op, e = performMigrate(ctx, h.db, h.repo, source, owner, id)
		return e
	})
	if errors.Is(err, storage.ErrCommitUnknown) || errors.Is(err, storage.ErrOwnershipLost) || op.State == "pending-reconcile" || op.State == "staged" || op.State == "running" {
		h.engine.Block()
		h.setState("blocked")
	} else {
		h.refreshReady()
	}
	return op, ownershipError(err)
}

// MigrateOffline uses the same lock and ownership barrier as the running Host.
// It cannot make changes to a store while another process owns its slot.
func MigrateOffline(ctx context.Context, configPath, source, owner, operationID string) (control.Operation, error) {
	if err := maintenanceTarget(source, owner, operationID); err != nil {
		return control.Operation{}, err
	}
	c, err := LoadConfig(configPath)
	if err != nil {
		return control.Operation{}, err
	}
	lock, err := local.Acquire(c.Location)
	if err != nil {
		return control.Operation{}, ownershipError(err)
	}
	defer lock.Close()
	db, err := sqlite.Open(ctx, lock.Database(), c.AppID, false)
	if err != nil {
		return control.Operation{}, err
	}
	defer db.Close()
	if err = sqlite.ControlCompatible(ctx, db); err != nil {
		return control.Operation{}, err
	}
	op, err := performMigrate(ctx, db, sqlite.NewControl(db), source, owner, operationID)
	return op, ownershipError(err)
}
