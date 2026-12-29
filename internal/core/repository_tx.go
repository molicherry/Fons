package core

import (
	"context"
	"database/sql"

	"fons.dev/fons/internal/storage"
)

// A domain capability expires when Command.Commit returns, even though the
// Host still owns the underlying transaction while saving the atomic receipt.
type repositoryTx struct {
	raw   storage.Tx
	scope *boundRepositories
}

func (t *repositoryTx) SourceIdentity() string {
	if t.scope.closed.Load() {
		return ""
	}
	return t.raw.SourceIdentity()
}

func (t *repositoryTx) borrow(caller context.Context) (context.Context, func()) {
	ctx, cancel := context.WithCancel(t.scope.ctx)
	stop := context.AfterFunc(caller, cancel)
	if caller.Err() != nil {
		cancel()
	}
	return ctx, func() { stop(); cancel() }
}

func (t *repositoryTx) Exec(caller context.Context, query string, args ...any) (sql.Result, error) {
	if t.scope.closed.Load() {
		return nil, storage.ErrTransactionClosed
	}
	ctx, done := t.borrow(caller)
	defer done()
	return t.raw.Exec(ctx, query, args...)
}

func (t *repositoryTx) Query(caller context.Context, query string, args ...any) (storage.Rows, error) {
	if t.scope.closed.Load() {
		return nil, storage.ErrTransactionClosed
	}
	ctx, done := t.borrow(caller)
	rows, err := t.raw.Query(ctx, query, args...)
	if err != nil {
		done()
		return nil, err
	}
	return &repositoryRows{raw: rows, scope: t.scope, done: done}, nil
}

func (t *repositoryTx) QueryRow(caller context.Context, query string, args ...any) storage.Row {
	if t.scope.closed.Load() {
		return repositoryRow{scope: t.scope}
	}
	ctx, done := t.borrow(caller)
	return repositoryRow{raw: t.raw.QueryRow(ctx, query, args...), scope: t.scope, done: done}
}

type repositoryRow struct {
	raw   storage.Row
	scope *boundRepositories
	done  func()
}

func (r repositoryRow) Scan(values ...any) error {
	if r.done != nil {
		defer r.done()
	}
	if r.scope.closed.Load() {
		return storage.ErrTransactionClosed
	}
	return r.raw.Scan(values...)
}

type repositoryRows struct {
	raw   storage.Rows
	scope *boundRepositories
	done  func()
}

func (r *repositoryRows) Next() bool {
	if r.scope.closed.Load() {
		r.done()
		return false
	}
	if !r.raw.Next() {
		r.done()
		return false
	}
	return true
}
func (r *repositoryRows) Scan(values ...any) error {
	if r.scope.closed.Load() {
		return storage.ErrTransactionClosed
	}
	return r.raw.Scan(values...)
}
func (r *repositoryRows) Err() error {
	if r.scope.closed.Load() {
		return storage.ErrTransactionClosed
	}
	return r.raw.Err()
}
func (r *repositoryRows) Close() error { defer r.done(); return r.raw.Close() }
