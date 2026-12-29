//go:build fons_data

package events

import (
	"context"
	"database/sql"
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/testdb"
)

// Explain the actual lookup statements, including the probe used while idle.
// A new database has no useful statistics yet. It must not walk the entire
// history for every consumer before autoanalyze catches up.
func TestOrderedDeliveryPlans(t *testing.T) {
	for _, pg := range []bool{false, true} {
		t.Run(map[bool]string{false: "sqlite", true: "postgres"}[pg], func(t *testing.T) {
			driver, location := "sqlite", ":memory:"
			if pg {
				driver, location = "pgx", testdb.Postgres(t)
			}
			db, err := sql.Open(driver, location)
			must(t, err)
			defer db.Close()
			tx, err := db.BeginTx(t.Context(), nil)
			must(t, err)
			defer tx.Rollback()
			_, err = tx.Exec(OutboxMigration(pg).SQL)
			must(t, err)
			if pg {
				_, err = tx.Exec(`INSERT INTO event_streams(app_id,source_namespace,stream_id,last_sequence) VALUES('app','ns','s',12016);
 INSERT INTO event_subscriptions(app_id,source_namespace,stream_id,consumer_id,start_sequence,state,revision) VALUES('app','ns','s','c',1,'active',1);
 INSERT INTO outbox_events(app_id,source_namespace,event_id,stream_id,stream_sequence,event_contract,contract_version,owner_id,payload,payload_digest,created_at)
 SELECT 'app','ns',lpad((12017-i)::text,32,'0'),'s',i,'saved','1','owner','{}',repeat('0',64),i FROM generate_series(1,12016) AS i;
 INSERT INTO outbox_deliveries(app_id,source_namespace,event_id,consumer_id,state,next_attempt_at)
 SELECT app_id,source_namespace,event_id,'c','pending',created_at FROM outbox_events;`)
				must(t, err)
			}
			from := orderedDelivery
			if pg {
				from = postgresDelivery
			}
			for _, query := range []string{"SELECT EXISTS (SELECT 1 " + from + ")", deliveryColumns + from + deliveryOrder} {
				if pg {
					checkPostgresPlan(t, tx, query)
				} else {
					checkSQLitePlan(t, tx, query)
				}
			}
		})
	}
}

func checkSQLitePlan(t *testing.T, tx *sql.Tx, query string) {
	t.Helper()
	rows, err := tx.Query("EXPLAIN QUERY PLAN "+query, "app", "ns", 50000, 50000, "epoch", 1, "lineage")
	must(t, err)
	defer rows.Close()
	var plan []string
	for rows.Next() {
		var id, parent, unused int
		var details string
		must(t, rows.Scan(&id, &parent, &unused, &details))
		if strings.HasPrefix(details, "SEARCH ") {
			plan = append(plan, details)
		}
	}
	must(t, rows.Err())
	if len(plan) != 3 || !strings.HasPrefix(plan[0], "SEARCH s ") || !strings.Contains(plan[1], "stream_sequence=?") || !strings.Contains(plan[2], "event_id=? AND consumer_id=?") {
		t.Fatalf("unbounded delivery scan %v", plan)
	}
}

func checkPostgresPlan(t *testing.T, tx *sql.Tx, query string) {
	t.Helper()
	for i := 1; i <= 7; i++ {
		query = strings.Replace(query, "?", "$"+strconv.Itoa(i), 1)
	}
	for _, mode := range []string{"force_generic_plan", "force_custom_plan"} {
		_, err := tx.Exec("SET LOCAL plan_cache_mode=" + mode)
		must(t, err)
		_, err = tx.Exec("PREPARE pending(text,text,bigint,bigint,text,bigint,text) AS " + query)
		must(t, err)
		var raw []byte
		must(t, tx.QueryRow(`EXPLAIN (ANALYZE,BUFFERS,FORMAT JSON) EXECUTE pending('app','ns',50000,50000,'epoch',1,'lineage')`).Scan(&raw))
		_, err = tx.Exec("DEALLOCATE pending")
		must(t, err)
		var plans []struct {
			Plan struct {
				Hits  int `json:"Shared Hit Blocks"`
				Reads int `json:"Shared Read Blocks"`
				Rows  int `json:"Actual Rows"`
			} `json:"Plan"`
		}
		must(t, json.Unmarshal(raw, &plans))
		if len(plans) != 1 || plans[0].Plan.Rows != 1 {
			t.Fatal("expected one result", plans)
		}
		blocks := plans[0].Plan.Hits + plans[0].Plan.Reads
		if blocks <= 0 || blocks > 128 {
			t.Fatalf("%s fetched %d blocks for a single subscription", mode, blocks)
		}
		t.Logf("delivery %s pending=12016 blocks=%d", mode, blocks)
	}
}

// The ordered seek must never select a later event when a sequence is missing.
// An unrelated subscription must still make progress.
func TestDeliverySequenceHole(t *testing.T) {
	for _, pg := range []bool{false, true} {
		t.Run(map[bool]string{false: "sqlite", true: "postgres"}[pg], func(t *testing.T) {
			ctx := t.Context()
			source, _ := testdb.Domain(t, pg, testdb.Location(t, pg), OutboxMigration(pg))
			out := Outbox{Source: source}
			must(t, out.Subscribe(ctx, "gap", "one"))
			must(t, source.Update(ctx, func(c context.Context, tx storage.Tx) error {
				_, err := tx.Exec(c, "UPDATE event_streams SET last_sequence=1")
				return err
			}))
			publish(t, out, "gap", 2)
			if ready, err := out.MayHaveWork(ctx); ready || err != nil {
				t.Fatal("probe skipped missing event", err)
			}
			if next, err := out.Claim(ctx); next != nil || err != nil {
				t.Fatal("claim skipped missing event", err)
			}
			must(t, out.Subscribe(ctx, "other", "one"))
			want := publish(t, out, "other", 1)
			if got := claim(t, out); got.Event.ID != want.ID {
				t.Fatal("unrelated stream blocked")
			}
			testdb.Count(t, source, "SELECT COUNT(*) FROM outbox_deliveries WHERE state='pending'", 1)
		})
	}
}
