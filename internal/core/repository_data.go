//go:build fons_data

package core

import "fons.dev/fons/internal/storage"

// Forward only the dialect. Queries still borrow the command scope, with
// its cancellation and lifetime bounds, through repositoryTx.QueryRow.
func (t *repositoryTx) PostgresDialect() bool {
	return !t.scope.closed.Load() && storage.IsPostgres(t.raw)
}
