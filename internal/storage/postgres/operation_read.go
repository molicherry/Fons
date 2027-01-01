//go:build fons_data

package postgres

import (
	"context"
	"database/sql"
	"errors"
	"sync/atomic"
	"time"

	"fons.dev/fons/internal/control"
	"fons.dev/fons/internal/storage"
)

type operationRead struct{}

type initialRead struct {
	owner storage.Ownership
	key   control.ReceiptKey
	used  atomic.Bool
}

// ProbeOperation opts a replacement's initial read into an immutable
// one-statement snapshot. Planning, writes and replay still use the
// original repositories and a possible receipt always takes precedence.
func ProbeOperation(c context.Context, owner storage.Ownership, k control.ReceiptKey) context.Context {
	return context.WithValue(c, operationRead{}, &initialRead{owner: owner, key: k})
}

type operationSnapshot struct {
	key    control.ReceiptKey
	window control.Window
}

func (t *transaction) MissingReceipt(key control.ReceiptKey) (control.Window, bool) {
	if t.snapshot == nil || t.closed.Load() || t.snapshot.key != key {
		return control.Window{}, false
	}
	return t.snapshot.window, true
}

// One MVCC statement is sufficient only for a proven miss and the fixed
// window. A live SQL transaction is still required for every other query.
func (s *Store) probe(ctx context.Context, k control.ReceiptKey, fn func(context.Context, storage.Tx) error) (bool, error) {
	c, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	// A lock on the receipt table can stall every initial read. Leave
	// room in the shared pool for unrelated work on this source.
	select {
	case s.initialReads <- struct{}{}:
		defer func() { <-s.initialReads }()
	case <-c.Done():
		return true, c.Err()
	}
	if err := s.Verify(c); err != nil {
		return true, err
	}
	var o storage.Ownership
	var w control.Window
	err := s.db.QueryRowContext(c, `SELECT o.app_id,o.storage_identity,o.owner_lineage,o.owner_term,o.host_epoch,
 w.command_id,w.window_epoch,w.retry_window_ms,w.retired_before
 FROM `+s.table+` o JOIN fons_idempotency_windows w ON w.app_id=o.app_id
 WHERE o.slot=1 AND o.format_version=1 AND w.command_id=$1 AND NOT EXISTS (
 SELECT 1 FROM fons_command_receipts r WHERE r.app_id=w.app_id AND r.command_id=w.command_id
 AND r.idempotency_scope=$2 AND r.operation_id=$3)`, k.CommandID, k.IdempotencyScope, k.OperationID).Scan(
		&o.AppID, &o.StorageIdentity, &o.OwnerLineage, &o.OwnerTerm, &o.HostEpoch,
		&w.CommandID, &w.WindowEpoch, &w.RetryWindowMS, &w.RetiredBeforeMS)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return true, beforeCommit(c, err)
	}
	if o != s.own {
		s.lost.Store(true)
		return true, storage.ErrOwnershipLost
	}
	tx := &transaction{identity: o.StorageIdentity, read: true, scope: new(byte), snapshot: &operationSnapshot{k, w}}
	defer tx.closed.Store(true)
	if err = fn(context.WithValue(c, transactionKey{}, true), tx); err != nil {
		return true, err
	}
	return true, c.Err()
}
