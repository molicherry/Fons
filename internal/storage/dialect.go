//go:build fons_data

package storage

// IsPostgres lets trusted repositories select SQL without exposing the
// underlying transaction. Unrecognized capabilities use portable SQL.
func IsPostgres(tx Tx) bool {
	d, ok := tx.(interface{ PostgresDialect() bool })
	return ok && d.PostgresDialect()
}
