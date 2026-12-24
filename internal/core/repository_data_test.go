//go:build fons_data

package core

import (
	"context"
	"errors"
	"testing"

	"fons.dev/fons/internal/storage"
)

type dialectProbe struct {
	storage.Tx
	active context.Context
}

func (*dialectProbe) PostgresDialect() bool { return true }

func (p *dialectProbe) QueryRow(ctx context.Context, _ string, _ ...any) storage.Row {
	p.active = ctx
	return nil
}

func TestRepositoryDialectScope(t *testing.T) {
	scope := &boundRepositories{ctx: t.Context()}
	raw := &dialectProbe{}
	tx := &repositoryTx{scope: scope, raw: raw}
	if !storage.IsPostgres(tx) {
		t.Fatal("lost transaction dialect")
	}
	caller, cancel := context.WithCancel(t.Context())
	cancel()
	pending := tx.QueryRow(caller, "WITH x AS (SELECT 1) SELECT * FROM x")
	if !errors.Is(raw.active.Err(), context.Canceled) {
		t.Fatal("caller cancellation lost")
	}
	scope.closed.Store(true)
	if storage.IsPostgres(tx) {
		t.Fatal("expired capability")
	}
	if err := pending.Scan(); !errors.Is(err, storage.ErrTransactionClosed) {
		t.Fatal(err)
	}
	raw.active = nil
	if err := tx.QueryRow(t.Context(), "WITH x AS (SELECT 1) SELECT * FROM x").Scan(); !errors.Is(err, storage.ErrTransactionClosed) || raw.active != nil {
		t.Fatal("re-entered raw transaction", err)
	}
}
