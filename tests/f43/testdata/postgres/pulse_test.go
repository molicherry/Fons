//go:build fons_data && linux

package workspace

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/testdb"
)

func TestF43DeferredPulse(t *testing.T) {
	driver := os.Getenv("F43_CONTROL")
	var delays []int64
	if err := json.Unmarshal([]byte(os.Getenv("F43_DELAY_US")), &delays); err != nil || len(delays) != 8 || slices.Min(delays) < 0 || slices.Max(delays) > 700000 || (driver != "postgres" && driver != "sqlite") {
		t.Fatal("invalid trial input")
	}
	if driver == "postgres" {
		t.Setenv("FONS_PRIMARY", testdb.Postgres(t))
	}
	ctx := t.Context()
	dsn := testdb.Postgres(t)
	t.Setenv("FONS_SOURCE_RECORDS", dsn)
	root := t.TempDir()
	cfg, err := Init(ctx, root, Config{App: "stall", Driver: driver, Sources: true, Events: true})
	if err != nil {
		t.Fatal(err)
	}
	h, err := open(ctx, root, cfg, false, "")
	if err != nil {
		t.Fatal(err)
	}
	defer h.close()
	o := operator{t, h}
	o.call("source.register", args{"source_id": "records", "connection_ref": "FONS_SOURCE_RECORDS", "operation_id": "register"})
	o.bind(records.Owner, records.ID, "records", "1")
	o.save("original", "0", "ready")
	source, err := h.eventSource(ctx, "records")
	if err != nil {
		t.Fatal(err)
	}
	c, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(context.Background())
	var private bool
	err = c.QueryRow(ctx, `SELECT current_database() ~ '^fons_test_[0-9a-f]{24}$'
 AND current_setting('fsync')='on' AND current_setting('synchronous_commit')='on'
 AND current_setting('full_page_writes')='on' AND current_setting('server_version_num')='170012'`).Scan(&private)
	if err != nil || !private {
		t.Fatal("not a private durable database")
	}
	_, err = c.Exec(ctx, `CREATE SEQUENCE test_slot;
 CREATE TABLE test_schedule(position int PRIMARY KEY, duration_us bigint NOT NULL);
 CREATE TABLE test_commits(xid xid8 PRIMARY KEY, position int NOT NULL UNIQUE, waited_us bigint NOT NULL);
 CREATE TABLE test_writes(record_id text PRIMARY KEY, xid xid8 NOT NULL);
 CREATE FUNCTION delayed_commit() RETURNS trigger LANGUAGE plpgsql AS $$
 DECLARE
   at_slot integer;
   delay_us bigint;
   begin_wait timestamptz;
   waited bigint;
   top xid8 := pg_current_xact_id();
 BEGIN
   IF NOT EXISTS (SELECT 1 FROM test_commits WHERE xid = top) THEN
     at_slot := nextval('test_slot');
     SELECT duration_us INTO STRICT delay_us FROM test_schedule WHERE position=at_slot;
     begin_wait := clock_timestamp();
     IF delay_us>0 THEN PERFORM pg_sleep(delay_us/1000000.0); END IF;
     waited := (extract(epoch from clock_timestamp()-begin_wait)*1000000)::bigint;
     INSERT INTO test_commits VALUES(top,at_slot,waited);
   END IF;
   INSERT INTO test_writes VALUES(NEW.record_id,top);
   RETURN NEW;
 END; $$;
 CREATE CONSTRAINT TRIGGER delay_in_commit AFTER INSERT ON example_transform_records
 DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION delayed_commit()`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = c.Exec(ctx, `INSERT INTO test_schedule SELECT idx,v FROM unnest($1::bigint[]) WITH ORDINALITY AS q(v,idx)`, delays); err != nil {
		t.Fatal(err)
	}
	const size = 8
	var commands [size]args
	var answers [size]core.Result
	var errs [size]error
	var observed [size]int64
	var sent [size]int64
	var completed [size]int64
	var ready, done sync.WaitGroup
	barrier := make(chan struct{})
	var start time.Time
	ready.Add(size)
	for i := range commands {
		cmd := args{"operation_id": o.newOp(), "input": args{"record_id": fmt.Sprintf("pulse%d", i), "expected_revision": "0", "text": strings.Repeat("a", 1024)}}
		commands[i] = cmd
		payload := encoded(cmd["input"])
		done.Go(func() {
			ready.Done()
			<-barrier
			before := time.Now()
			answers[i], errs[i] = h.invoke(ctx, actor{name: "operator", edit: true}, cmd["operation_id"].(string), payload)
			after := time.Now()
			observed[i] = after.Sub(before).Microseconds()
			sent[i] = before.Sub(start).Microseconds()
			completed[i] = after.Sub(start).Microseconds()
		})
	}
	ready.Wait()
	start = time.Now()
	close(barrier)
	done.Wait()
	total := time.Since(start).Microseconds()
	for i, cmd := range commands {
		if errs[i] != nil || answers[i].Outcome != "succeeded" || answers[i].OperationID != cmd["operation_id"] {
			t.Fatal("unconfirmed", i, errs[i])
		}
		var decoded args
		if json.Unmarshal(encoded(answers[i]), &decoded) != nil {
			t.Fatal("answer")
		}
		result := o.call("record.put", cmd)
		if !bytes.Equal(encoded(decoded), encoded(result)) || !bytes.Equal(encoded(o.call("record.put", cmd)), encoded(result)) {
			t.Fatal("replay", i)
		}
	}
	for _, table := range []string{"example_transform_records", "fons_command_receipts", "outbox_events"} {
		testdb.Count(t, source, "SELECT count(*) FROM "+table, size+1)
	}
	testdb.Count(t, source, "SELECT events FROM event_capacity", size+1)
	testdb.Count(t, source, "SELECT last_sequence FROM event_streams", size+1)
	testdb.Count(t, source, "SELECT count(*) FROM test_writes", size)
	rows, err := c.Query(ctx, `SELECT c.position,c.waited_us,array_agg(w.record_id ORDER BY w.record_id)
 FROM test_commits c JOIN test_writes w ON w.xid=c.xid GROUP BY c.position,c.waited_us ORDER BY c.position`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var groups [][]string
	var waited []int64
	var ids []string
	for rows.Next() {
		var n int
		var us int64
		var keys []string
		if err = rows.Scan(&n, &us, &keys); err != nil || n != len(groups)+1 || len(keys) == 0 || us < 0 {
			t.Fatal("commit identity", err)
		}
		groups = append(groups, keys)
		waited = append(waited, us)
		ids = append(ids, keys...)
	}
	if rows.Err() != nil || len(ids) != size {
		t.Fatal("identities", rows.Err())
	}
	slices.Sort(ids)
	for i, v := range ids {
		if v != fmt.Sprintf("pulse%d", i) {
			t.Fatal("key mismatch")
		}
	}
	if more, e := h.pumpEvents(ctx); e != nil || more {
		t.Fatal("drain", more, e)
	}
	testdb.Count(t, source, "SELECT acknowledged_sequence FROM event_subscriptions", size+1)
	testdb.Count(t, h.primary, "SELECT count(*) FROM inbox_receipts", size+1)
	testdb.Count(t, h.primary, "SELECT sum(saved) FROM example_event_counts", size+1)
	report := args{"control": driver, "delay_us": delays, "waited_us": waited, "total_us": total, "sent_us": sent, "completed_us": completed, "request_us": observed, "groups": groups, "requests": size, "receipts": size + 1, "effects": size + 1, "ack": size + 1, "replays": size * 2}
	t.Logf("DEFERRED_PULSE %s", encoded(report))
}
