//go:build fons_data

package workspace

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/testdb"
)

// This database is created for one test only. Match the waiting allocation,
// never the keeper, a general pool connection or another database.
const blockedAllocation = ` FROM pg_stat_activity
 WHERE datname=current_database() AND datname ~ '^fons_test_[0-9a-f]{24}$'
 AND application_name='fons' AND pid<>pg_backend_pid()
 AND state='active' AND wait_event_type='Lock'
 AND query LIKE 'UPDATE event_streams SET last_sequence=last_sequence+1%'`

func waitingPublishers(t *testing.T, tx pgx.Tx) []int32 {
	t.Helper()
	c, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	for {
		if _, err := tx.Exec(c, "SELECT pg_stat_clear_snapshot()"); err != nil {
			t.Fatal(err)
		}
		var pids []int32
		if err := tx.QueryRow(c, "SELECT array_agg(pid)"+blockedAllocation).Scan(&pids); err != nil {
			t.Fatal("observing stream wait", err)
		}
		if len(pids) == 2 {
			return pids
		}
		select {
		case <-c.Done():
			t.Fatal("two publishers did not reach the stream", len(pids))
		case <-time.After(2 * time.Millisecond):
		}
	}
}

func TestInterruptedPublisher(t *testing.T) {
	for _, mode := range []string{"cancel", "disconnect"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			dsn := testdb.Postgres(t)
			t.Setenv("FONS_PRIMARY", dsn)
			root := t.TempDir()
			cfg, err := Init(ctx, root, Config{App: "interrupted", Driver: "postgres", Events: true})
			if err != nil {
				t.Fatal(err)
			}
			h, err := open(ctx, root, cfg, false, "")
			if err != nil {
				t.Fatal(err)
			}
			defer h.close()
			o := operator{t, h}
			o.save("original", "0", "value")
			conn, err := pgx.Connect(ctx, dsn)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close(ctx)
			tx, err := conn.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback(ctx)
			var sequence int64
			if err = tx.QueryRow(ctx, "SELECT last_sequence FROM event_streams WHERE stream_id=$1 FOR UPDATE", recordStream).Scan(&sequence); err != nil || sequence != 1 {
				t.Fatal(sequence, err)
			}
			blocked, cancel := context.WithCancel(ctx)
			var wg sync.WaitGroup
			defer func() { cancel(); wg.Wait() }()
			commands := make([]args, 2)
			results := make(chan error, len(commands))
			for i := range commands {
				id := o.newOp()
				data := args{"record_id": fmt.Sprintf("staged%d", i), "text": "next", "expected_revision": "0"}
				commands[i] = args{"operation_id": id, "input": data}
				input := encoded(data)
				wg.Go(func() {
					_, err := h.invoke(blocked, actor{name: "operator", edit: true}, id, input)
					results <- err
				})
			}
			pids := waitingPublishers(t, tx)
			if len(h.data.publishers) != 2 {
				t.Fatal("missing publisher permits")
			}
			// Readers must see only committed state while both writers wait.
			o.reject("record.result", args{"operation_id": commands[0]["operation_id"]}, "NOT_FOUND")
			if v := o.call("record.get", args{"record_id": "original"}); v["revision"] != "1" {
				t.Fatal(v)
			}
			if mode == "cancel" {
				cancel()
			} else {
				if _, err = tx.Exec(ctx, "SELECT pg_stat_clear_snapshot()"); err != nil {
					t.Fatal(err)
				}
				var stopped int
				err = tx.QueryRow(ctx, "SELECT count(*) FILTER (WHERE pg_terminate_backend(pid,1000))"+blockedAllocation+" AND pid=ANY($1)", pids).Scan(&stopped)
				if err != nil || stopped != 2 {
					t.Fatal("publisher sessions", stopped, err)
				}
			}
			for range commands {
				select {
				case err := <-results:
					if err == nil || fault.Public(err).Code == "COMMIT_UNKNOWN" {
						t.Fatal("unexpected result before commit", err)
					}
				case <-time.After(2 * time.Second):
					t.Fatal("blocked publisher did not return")
				}
			}
			if len(h.data.publishers) != 0 {
				t.Fatal("publisher permit leaked")
			}
			if err = tx.Rollback(ctx); err != nil {
				t.Fatal(err)
			}
			verify := func(n int) {
				t.Helper()
				for _, table := range []string{"example_transform_records", "fons_command_receipts", "outbox_events", "outbox_deliveries"} {
					testdb.Count(t, h.primary, "SELECT count(*) FROM "+table, n)
				}
				testdb.Count(t, h.primary, "SELECT last_sequence FROM event_streams", n)
				testdb.Count(t, h.primary, "SELECT events FROM event_capacity", n)
			}
			verify(1)
			for _, cmd := range commands {
				o.reject("record.result", args{"operation_id": cmd["operation_id"]}, "NOT_FOUND")
				first := o.call("record.put", cmd)
				if again := o.call("record.put", cmd); string(encoded(again)) != string(encoded(first)) {
					t.Fatal("replay changed")
				}
			}
			verify(3)
			if more, err := h.pumpEvents(ctx); more || err != nil {
				t.Fatal(more, err)
			}
			testdb.Count(t, h.primary, "SELECT acknowledged_sequence FROM event_subscriptions", 3)
			testdb.Count(t, h.primary, "SELECT sum(saved) FROM example_event_counts", 3)
			t.Logf("A10 interrupted mode=%s blocked=%d permits=%d prior=1 confirmed=3", mode, len(pids), len(h.data.publishers))
		})
	}
}
