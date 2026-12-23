//go:build fons_data

package f2_test

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	_ "modernc.org/sqlite"

	"fons.dev/fons/internal/control/sources"
	"fons.dev/fons/internal/modules/events"
	"fons.dev/fons/internal/modules/tasks"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/testdb"
)

// The attachment combines groups to check syntax and inventory. The native
// workspace tests independently install them in their actual domains.
func TestNativeContracts(t *testing.T) {
	for _, dialect := range []string{"sqlite", "postgres"} {
		t.Run(dialect, func(t *testing.T) {
			pg := dialect == "postgres"
			data, err := os.ReadFile(filepath.Join("..", "..", "docs", "contracts", "data-execution."+dialect+".sql"))
			if err != nil {
				t.Fatal(err)
			}
			ddl := string(data)
			for _, m := range []storage.Migration{sources.Migration(pg), events.OutboxMigration(pg), events.InboxMigration(pg), tasks.Migration(pg)} {
				if strings.Count(ddl, m.SQL) != 1 {
					t.Fatalf("contract drift for %s %s", m.Owner, m.ID)
				}
			}
			ctx := t.Context()
			if pg {
				db, e := pgx.Connect(ctx, testdb.Postgres(t))
				if e != nil {
					t.Fatal(e)
				}
				defer db.Close(context.Background())
				if _, e = db.Exec(ctx, ddl); e != nil {
					t.Fatal(e)
				}
				return
			}
			db, e := sql.Open("sqlite", filepath.Join(t.TempDir(), "contract.db"))
			if e != nil {
				t.Fatal(e)
			}
			defer db.Close()
			if _, e = db.ExecContext(ctx, ddl); e != nil {
				t.Fatal(e)
			}
		})
	}
}
