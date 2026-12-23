//go:build fons_data

package headless

import "fons.dev/fons/internal/storage"

// PostgresMigrations is the same owner contract for an optional PG store.
// Additional sources have no control-plane tables.
func PostgresMigrations(primary bool) []storage.Migration {
	parent := "source_ownership"
	if primary {
		parent = "fons_meta"
	}
	return []storage.Migration{{Owner: ModuleID, ID: "0001", SQL: `CREATE TABLE example_transform_records (
 app_id TEXT NOT NULL REFERENCES ` + parent + `(app_id),
 record_id TEXT NOT NULL CHECK(octet_length(record_id) BETWEEN 1 AND 255),
 text TEXT NOT NULL,
 revision BIGINT NOT NULL CHECK(revision>0),
 last_operation_id TEXT NOT NULL,
 PRIMARY KEY(app_id,record_id)
);`}}
}
