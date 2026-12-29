//go:build fons_data

package f2_test

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"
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
			driver, dsn := "sqlite", filepath.Join(t.TempDir(), "contract.db")
			if pg {
				driver, dsn = "pgx", testdb.Postgres(t)
			}
			db, e := sql.Open(driver, dsn)
			if e != nil {
				t.Fatal(e)
			}
			defer db.Close()
			db.SetMaxOpenConns(1)
			if !pg {
				if _, e = db.ExecContext(ctx, "PRAGMA foreign_keys=ON"); e != nil {
					t.Fatal(e)
				}
			}
			if _, e = db.ExecContext(ctx, ddl); e != nil {
				t.Fatal(e)
			}
			verifyQueuePlan(t, db, pg)
		})
	}
}

// Compare the same data distribution on both engines. Exactly one task is
// due. The other 4,095 rows are history still in the retention window.
func verifyQueuePlan(t *testing.T, db *sql.DB, pg bool) {
	t.Helper()
	c := t.Context()
	const rows = `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<4096)
	INSERT INTO tasks(app_id,task_id,owner_id,task_contract,contract_version,input,input_digest,
	idempotency_scope,idempotency_key,initiator_ref,execution_identity_ref,resource_scope,
	processor_release,state,next_run_at,created_at,completed_at)
	SELECT 'studio','id-'||i,'owner','count','1','{}','digest-'||i,'scope','key-'||i,
	'client','worker','{}','v1',CASE WHEN i=4096 THEN 'queued' WHEN i%3=0 THEN 'failed'
	WHEN i%3=1 THEN 'succeeded' ELSE 'cancelled' END,5,1,CASE WHEN i<4096 THEN 4 END FROM n`
	if _, e := db.ExecContext(c, rows); e != nil {
		t.Fatal(e)
	}
	// A syntax error or broken connection cannot substitute for a constraint.
	for i, q := range []string{
		"UPDATE tasks SET completed_at=6 WHERE task_id='id-4096'",
		"UPDATE tasks SET attempt=-1 WHERE task_id='id-4096'",
		"UPDATE tasks SET idempotency_key='key-1' WHERE task_id='id-4096'",
		"UPDATE tasks SET input='invalid' WHERE task_id='id-4096'",
		"INSERT INTO task_reconciliations VALUES ('studio','missing',1,'test','applied',7)",
	} {
		_, err := db.ExecContext(c, q)
		if pg {
			state, ok := err.(interface{ SQLState() string })
			if !ok || state.SQLState() != []string{"23514", "23514", "23505", "22P02", "23503"}[i] {
				t.Fatalf("wrong PostgreSQL error for %q: %v", q, err)
			}
		} else {
			status, ok := err.(interface{ Code() int })
			if !ok || status.Code() != []int{275, 275, 2067, 275, 787}[i] {
				t.Fatalf("wrong SQLite error for %q: %v", q, err)
			}
		}
	}
	if _, err := db.ExecContext(c, "ANALYZE tasks"); err != nil {
		t.Fatal(err)
	}
	const due = `SELECT task_id FROM tasks WHERE app_id='studio' AND state IN ('queued','retry-wait')
	AND next_run_at<=6 ORDER BY next_run_at,task_id LIMIT 1`
	var id string
	if err := db.QueryRowContext(c, due).Scan(&id); err != nil || id != "id-4096" {
		t.Fatal(id, err)
	}
	prefix := "EXPLAIN QUERY PLAN "
	if pg {
		prefix = "EXPLAIN "
	}
	rs, err := db.QueryContext(c, prefix+due)
	if err != nil {
		t.Fatal(err)
	}
	defer rs.Close()
	var plan []string
	for rs.Next() {
		var detail string
		if pg {
			err = rs.Scan(&detail)
		} else {
			var a, b, d int
			err = rs.Scan(&a, &b, &d, &detail)
		}
		if err != nil {
			t.Fatal(err)
		}
		plan = append(plan, strings.TrimSpace(detail))
	}
	if err := rs.Err(); err != nil {
		t.Fatal(err)
	}
	line := strings.Join(plan, " | ")
	t.Logf("SQL PLAN rows=4096 due=%s rejected=5 %s", id, line)
	if !strings.Contains(line, "tasks_due") {
		t.Fatalf("due index unused: %s", line)
	}
}
