//go:build fons_data || fons_web

package storage

import (
	"crypto/sha256"
	"fmt"
)

// BranchCheck verifies a marker in the primary ledger before ownership is
// taken. A legacy bootstrap must not acquire an upgraded copy (or vice versa).
func BranchCheck(app string, marker Migration, restored bool) (string, []any) {
	stmt := `SELECT COUNT(*)=$1 AND COUNT(CASE WHEN state='applied' AND checksum=$2 THEN 1 END)=$1
        FROM schema_migrations WHERE app_id=$3 AND source_id='primary' AND owner=$4 AND migration_id=$5`
	want := int64(0)
	if restored {
		want = 1
	}
	return stmt, []any{want, fmt.Sprintf("%x", sha256.Sum256([]byte(marker.SQL))), app, marker.Owner, marker.ID}
}
