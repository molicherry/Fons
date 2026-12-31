//go:build fons_data

package workspace

import (
	"context"
	"database/sql"
	"errors"

	"fons.dev/fons/internal/control"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/storage"
)

// Each workspace engine belongs to a single invocation. On PostgreSQL most
// operations are new. For those, read absence and the retry bounds together
// in each transaction. The immutable receipt still wins on a possible replay.
type windowProbe struct {
	control.Repository
	app, identity string
	pending       *byte
	window        control.Window
}

// Match only the same live callback. Do not retain a borrowed transaction,
// connection, context or statement on this per-invocation adapter.
func probeScope(tx storage.Tx) *byte {
	if t, ok := tx.(interface{ TransactionScope() *byte }); ok && storage.IsPostgres(tx) {
		return t.TransactionScope()
	}
	return nil
}

func (r *windowProbe) Receipt(c context.Context, tx storage.Tx, key control.ReceiptKey) (control.Receipt, error) {
	r.pending = nil
	token := probeScope(tx)
	if token == nil || tx.SourceIdentity() != r.identity {
		return r.Repository.Receipt(c, tx, key)
	}
	if p, ok := tx.(interface {
		MissingReceipt(control.ReceiptKey) (control.Window, bool)
	}); ok {
		if w, ok := p.MissingReceipt(key); ok {
			r.pending, r.window = token, w
			return control.Receipt{}, fault.New("NOT_FOUND", "receipt.missing")
		}
	}
	var w control.Window
	err := tx.QueryRow(c, `SELECT w.command_id,w.window_epoch,w.retry_window_ms,w.retired_before
 FROM fons_idempotency_windows w WHERE w.app_id=? AND w.command_id=? AND NOT EXISTS(
 SELECT 1 FROM fons_command_receipts r WHERE r.app_id=w.app_id AND r.command_id=w.command_id
 AND r.idempotency_scope=? AND r.operation_id=?)`, r.app, key.CommandID, key.IdempotencyScope, key.OperationID).Scan(&w.CommandID, &w.WindowEpoch, &w.RetryWindowMS, &w.RetiredBeforeMS)
	if errors.Is(err, sql.ErrNoRows) {
		return r.Repository.Receipt(c, tx, key)
	}
	if err != nil {
		return control.Receipt{}, err
	}
	r.pending, r.window = token, w
	return control.Receipt{}, fault.New("NOT_FOUND", "receipt.missing")
}

func (r *windowProbe) Window(c context.Context, tx storage.Tx, id string) (control.Window, error) {
	prior := r.pending
	r.pending = nil
	if prior != nil && probeScope(tx) == prior && id == r.window.CommandID && tx.SourceIdentity() == r.identity {
		return r.window, c.Err()
	}
	return r.Repository.Window(c, tx, id)
}
