//go:build fons_data

package workspace

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/testdb"
)

// A constraint trigger fires inside COMMIT, after the event and its receipt
// have been staged. Restrict this fixture to the newly allocated test DB.
func holdPublication(t *testing.T, dsn string) *pgx.Conn {
	t.Helper()
	ctx := t.Context()
	c, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close(context.Background()) })
	var fixture bool
	if err := c.QueryRow(ctx, "SELECT current_database() ~ '^fons_test_[0-9a-f]{24}$'").Scan(&fixture); err != nil || !fixture {
		t.Fatal("expected private test database")
	}
	_, err = c.Exec(ctx, `CREATE TABLE publication_commits(record_id text PRIMARY KEY, xid xid8 NOT NULL);
    CREATE FUNCTION count_record() RETURNS trigger LANGUAGE plpgsql AS $$
    BEGIN
      INSERT INTO publication_commits VALUES(NEW.record_id,pg_current_xact_id());
      RETURN NEW;
    END; $$;
    CREATE TRIGGER count_record_insert
      AFTER INSERT ON example_transform_records FOR EACH ROW EXECUTE FUNCTION count_record();
    CREATE FUNCTION hold_record() RETURNS trigger LANGUAGE plpgsql AS $$
    BEGIN
      PERFORM pg_advisory_xact_lock(7827401, 12);
      RETURN NEW;
    END; $$;
    CREATE CONSTRAINT TRIGGER delay_record_commit
      AFTER INSERT ON example_transform_records DEFERRABLE INITIALLY DEFERRED
      FOR EACH ROW WHEN (NEW.record_id='pending0') EXECUTE FUNCTION hold_record();
    SELECT pg_advisory_lock(7827401, 12)`)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// Verify the direction of both waits in the database. Poll outside an
// explicit transaction so each observation uses a fresh activity snapshot.
func awaitPublication(t *testing.T, c *pgx.Conn, paired bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	for {
		var blocked bool
		err := c.QueryRow(ctx, `SELECT EXISTS (
 SELECT 1 FROM pg_stat_activity a
 WHERE a.datname=current_database() AND a.application_name='fons'
   AND a.state='active' AND lower(a.query)='commit'
   AND a.wait_event_type='Lock' AND a.wait_event='advisory'
   AND pg_backend_pid()=ANY(pg_blocking_pids(a.pid))
   AND (NOT $1 OR EXISTS (
      SELECT 1 FROM pg_stat_activity b
      WHERE b.datname=a.datname AND b.application_name=a.application_name AND b.state='active'
        AND b.query LIKE 'UPDATE event_streams SET last_sequence=last_sequence+1%'
        AND b.wait_event_type='Lock' AND b.wait_event='transactionid'
        AND a.pid=ANY(pg_blocking_pids(b.pid)))))`, paired).Scan(&blocked)
		if err != nil {
			t.Fatal("commit barrier", paired, err)
		}
		if blocked {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatal("missing commit barrier", paired)
		case <-time.After(2 * time.Millisecond):
		}
	}
}

func TestStalledPublication(t *testing.T) {
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			ctx := t.Context()
			if driver == "postgres" {
				t.Setenv("FONS_PRIMARY", testdb.Postgres(t))
			}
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
			verify := func(n int) {
				t.Helper()
				for _, table := range []string{"example_transform_records", "fons_command_receipts", "outbox_events", "outbox_deliveries"} {
					testdb.Count(t, source, "SELECT count(*) FROM "+table, n)
				}
				testdb.Count(t, source, "SELECT last_sequence FROM event_streams", n)
				testdb.Count(t, source, "SELECT events FROM event_capacity", n)
			}
			const publishers, queue, canceled = 2, 32, 16
			const requests = publishers + queue + 1
			type answer struct {
				i      int
				result core.Result
				err    error
			}
			replies := make(chan answer, requests)
			var commands [requests]args
			var stop [requests]context.CancelFunc
			var workers sync.WaitGroup
			run, cancel := context.WithCancel(ctx)
			for i := range commands {
				commands[i] = args{"operation_id": o.newOp(), "input": args{"record_id": fmt.Sprintf("pending%d", i), "text": "current", "expected_revision": "0"}}
			}
			lock := holdPublication(t, dsn)
			defer func() { _ = lock.Close(context.Background()); cancel(); workers.Wait() }()
			send := func(i int) {
				child, drop := context.WithCancel(run)
				stop[i] = drop
				cmd := commands[i]
				workers.Go(func() {
					result, e := h.invoke(child, actor{name: "operator", edit: true}, cmd["operation_id"].(string), encoded(cmd["input"]))
					replies <- answer{i, result, e}
				})
			}
			take := func() answer {
				t.Helper()
				select {
				case r := <-replies:
					return r
				case <-time.After(3 * time.Second):
					t.Fatal("no publisher response")
				}
				return answer{}
			}
			active := func(n int) {
				t.Helper()
				h.locks.mu.Lock()
				defer h.locks.mu.Unlock()
				want := publishers
				if n == 0 {
					want = 0
				}
				if len(h.data.publishers) != want || len(h.locks.active) != n {
					t.Fatal("unexpected active count", len(h.data.publishers), len(h.locks.active), n)
				}
			}
			send(0)
			awaitPublication(t, lock, false)
			start := time.Now()
			send(1)
			awaitPublication(t, lock, true)
			for i := publishers; i < requests; i++ {
				send(i)
			}
			overflow := func() int {
				t.Helper()
				r := take()
				if r.i < publishers || r.err == nil || fault.Public(r.err).Code != "RESOURCE_EXHAUSTED" || fault.Public(r.err).Reason != "source.queue" {
					t.Fatal("expected bounded publisher queue", r.i, r.err)
				}
				active(publishers + queue)
				return r.i
			}
			rejected := overflow()
			read := time.Now()
			if o.call("record.get", args{"record_id": "original"})["revision"] != "1" || o.call("record.get", args{"record_id": "pending0"})["revision"] != "0" {
				t.Fatal("read crossed uncommitted publication")
			}
			o.reject("record.result", args{"operation_id": commands[0]["operation_id"]}, "NOT_FOUND")
			readTime := time.Since(read)
			var retry []int
			drop := map[int]bool{}
			for i := publishers; len(drop) < canceled; i++ {
				if i != rejected {
					drop[i] = true
					stop[i]()
				}
			}
			for range canceled {
				r := take()
				if !drop[r.i] || !errors.Is(r.err, context.Canceled) {
					t.Fatal("unexpected canceled writer", r.i, r.err)
				}
				retry = append(retry, r.i)
				delete(drop, r.i)
			}
			const resumed = publishers + queue
			active(resumed - canceled)
			verify(1)
			// Refill the same queue with canceled IDs while the transaction
			// still holds the stream. Exactly one of 17 attempts cannot fit.
			for _, i := range retry {
				send(i)
			}
			send(rejected)
			last := overflow()
			verify(1)
			awaitPublication(t, lock, true)
			held := time.Since(start)
			var released bool
			if err = lock.QueryRow(ctx, "SELECT pg_advisory_unlock(7827401,12)").Scan(&released); err != nil || !released {
				t.Fatal("missing release", err)
			}
			confirmed := map[int]core.Result{}
			for range resumed {
				r := take()
				if r.err != nil || r.result.Outcome != "succeeded" || r.result.OperationID != commands[r.i]["operation_id"] {
					t.Fatal("unexpected resumed writer", r.i, r.err)
				}
				confirmed[r.i] = r.result
			}
			workers.Wait()
			active(0)
			if len(confirmed) != resumed {
				t.Fatal("missing results")
			}
			o.reject("record.result", args{"operation_id": commands[last]["operation_id"]}, "NOT_FOUND")
			verify(resumed + 1)
			// xmin can be a subtransaction ID. Count top-level commits
			// inside the disposable fixture and check the recovery burst.
			var writes, commits, largest int
			if e := lock.QueryRow(ctx, `SELECT sum(n),count(*),max(n)
              FROM (SELECT count(*) AS n FROM publication_commits GROUP BY xid) t`).Scan(&writes, &commits, &largest); e != nil ||
				writes != resumed || commits >= resumed || largest > storage.MaxWriteGroup || largest < 2 {
				t.Fatal("unexpected physical commits", writes, commits, largest, e)
			}
			t.Logf("A12 commits driver=%s records=%d physical=%d largest=%d", driver, writes, commits, largest)
			for i, cmd := range commands {
				got := o.call("record.put", cmd)
				if result, ok := confirmed[i]; ok {
					var sent args
					if json.Unmarshal(encoded(result), &sent) != nil || !bytes.Equal(encoded(got), encoded(sent)) {
						t.Fatal("stale replay", i)
					}
				}
				if got["outcome"] != "succeeded" || !bytes.Equal(encoded(o.call("record.put", cmd)), encoded(got)) {
					t.Fatal("repeated effect", i)
				}
			}
			verify(requests + 1)
			if more, e := h.pumpEvents(ctx); e != nil || more {
				t.Fatal("drain", more, e)
			}
			testdb.Count(t, source, "SELECT acknowledged_sequence FROM event_subscriptions", requests+1)
			testdb.Count(t, h.primary, "SELECT count(*) FROM inbox_receipts", requests+1)
			testdb.Count(t, h.primary, "SELECT sum(saved) FROM example_event_counts", requests+1)
			active(0)
			t.Logf("A12 stall driver=%s publishing=%d queued=%d rejected=2 canceled=%d refilled=16 resumed=%d final=%d reads_us=%d held_us=%d", driver, publishers, queue, canceled, resumed, requests+1, readTime.Microseconds(), held.Microseconds())
		})
	}
}
