//go:build fons_data

package events

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/testdb"
)

// A single snapshot for both allocation and fanout would miss a subscription
// committed while the publisher waited for the stream. Observe the actual
// blocker rather than guessing how long the publisher takes to start.
func TestPublishAfterSubscriptionWait(t *testing.T) {
	ctx := t.Context()
	source, _ := testdb.Domain(t, true, testdb.Postgres(t), OutboxMigration(true))
	out := Outbox{Source: source}
	must(t, out.Subscribe(ctx, "stream", "old"))
	must(t, out.Drain(ctx, "stream", "old", 1))
	pid := make(chan int, 1)
	result := make(chan error, 1)
	must(t, source.Update(ctx, func(c context.Context, tx storage.Tx) error {
		if _, _, err := out.lock(c, tx, "stream"); err != nil {
			return err
		}
		if _, err := tx.Exec(c, `INSERT INTO event_subscriptions(app_id,source_namespace,stream_id,consumer_id,start_sequence,state,revision)
 VALUES(?,?,'stream','new',1,'active',1)`, source.AppID(), source.Namespace()); err != nil {
			return err
		}
		go func() {
			result <- source.Update(ctx, func(c context.Context, tx storage.Tx) error {
				var backend int
				if err := tx.QueryRow(c, "SELECT pg_backend_pid()").Scan(&backend); err != nil {
					return err
				}
				pid <- backend
				_, err := out.Publish(c, tx, Message{Stream: "stream", Owner: "owner", Contract: "count", Version: "1", Payload: json.RawMessage(`{}`)})
				return err
			})
		}()
		var publisher int
		select {
		case publisher = <-pid:
		case err := <-result:
			return errors.Join(errors.New("publisher exited before waiting"), err)
		case <-c.Done():
			return c.Err()
		}
		for {
			var blocked bool
			if err := tx.QueryRow(c, "SELECT pg_backend_pid()=ANY(pg_blocking_pids(?))", publisher).Scan(&blocked); err != nil {
				return err
			}
			if blocked {
				return nil
			}
			select {
			case err := <-result:
				return errors.Join(errors.New("publisher bypassed stream lock"), err)
			case <-c.Done():
				return c.Err()
			case <-time.After(time.Millisecond):
			}
		}
	}))
	must(t, <-result)
	must(t, out.Drain(ctx, "stream", "new", 1))
	if e := publish(t, out, "stream", 2); e.Sequence != 2 {
		t.Fatal("empty fanout lost publication")
	}
	testdb.Count(t, source, "SELECT COUNT(*) FROM outbox_deliveries WHERE consumer_id='new'", 1)
	testdb.Count(t, source, "SELECT COUNT(*) FROM outbox_deliveries", 1)
	testdb.Count(t, source, "SELECT events FROM event_capacity", 2)
}

func TestConcurrentInboxCreation(t *testing.T) {
	for _, pg := range []bool{false, true} {
		t.Run(map[bool]string{false: "sqlite", true: "postgres"}[pg], func(t *testing.T) {
			ctx := t.Context()
			source, _ := testdb.Domain(t, false, testdb.Location(t, false), OutboxMigration(false))
			target, _ := receiver(t, pg, testdb.Location(t, pg))
			out := Outbox{Source: source}
			in := consumer(target, source.Namespace(), "stream", "one")
			must(t, out.Subscribe(ctx, "stream", "one"))
			publish(t, out, "stream", 1)
			d := claim(t, out)
			// A full target must leave neither a hidden offset nor an effect.
			setCapacity := func(n int) {
				must(t, target.Update(ctx, func(c context.Context, tx storage.Tx) error {
					_, err := tx.Exec(c, "UPDATE consumer_capacity SET streams=?", n)
					return err
				}))
			}
			setCapacity(256)
			if err := in.Consume(ctx, d); err == nil || fault.Public(err).Reason != "event.capacity" {
				t.Fatal("expected capacity rejection", err)
			}
			testdb.Count(t, target, "SELECT COUNT(*) FROM consumer_offsets", 0)
			testdb.Count(t, target, "SELECT n FROM effects", 0)
			setCapacity(0)
			concurrent := func(d Delivery) {
				t.Helper()
				const writers = 8
				start := make(chan struct{})
				done := make(chan error, writers)
				for range writers {
					go func() { <-start; done <- in.Consume(ctx, d) }()
				}
				close(start)
				for range writers {
					must(t, <-done)
				}
			}
			concurrent(d)
			testdb.Count(t, target, "SELECT streams FROM consumer_capacity", 1)
			testdb.Count(t, target, "SELECT COUNT(*) FROM consumer_offsets WHERE last_sequence=1 AND revision=2", 1)
			testdb.Count(t, target, "SELECT COUNT(*) FROM inbox_receipts", 1)
			if pg {
				tuple := func() string {
					var id string
					must(t, target.Read(ctx, func(c context.Context, tx storage.Tx) error {
						return tx.QueryRow(c, "SELECT ctid::text FROM consumer_offsets").Scan(&id)
					}))
					return id
				}
				before := tuple()
				must(t, in.Consume(ctx, d))
				if after := tuple(); before == "" || after != before {
					t.Fatal("replay rewrote offset", before, after)
				}
			}
			testdb.Count(t, target, "SELECT n FROM effects", 1)

			// An existing offset must be locked before the next receipt.
			// A failed owner effect must leave the entire step retryable.
			must(t, out.Finish(ctx, d, nil))
			publish(t, out, "stream", 2)
			next := claim(t, out)
			rollback := errors.New("owner rejected delivery")
			failed := in
			failed.Effect = func(c context.Context, tx storage.Tx, e Event) error {
				var last, n int64
				err := tx.QueryRow(c, `SELECT last_sequence,(SELECT COUNT(*) FROM inbox_receipts WHERE event_id=?) FROM consumer_offsets`, e.ID).Scan(&last, &n)
				if err != nil {
					return err
				}
				if last != 1 || n != 1 {
					return errors.New("effect ran without the receipt or after advancing the offset")
				}
				if pg {
					// A separate transaction must already be excluded even
					// though the offset UPDATE has not run yet.
					probe := make(chan error, 1)
					go func() {
						probe <- target.Update(ctx, func(other context.Context, t storage.Tx) error {
							var value int64
							return t.QueryRow(other, "SELECT last_sequence FROM consumer_offsets FOR NO KEY UPDATE NOWAIT").Scan(&value)
						})
					}()
					var state interface{ SQLState() string }
					if err := <-probe; !errors.As(err, &state) || state.SQLState() != "55P03" {
						return errors.Join(errors.New("offset not locked during effect"), err)
					}
				}
				if err := in.Effect(c, tx, e); err != nil {
					return err
				}
				return rollback
			}
			if err := failed.Consume(ctx, next); !errors.Is(err, rollback) {
				t.Fatal("unexpected rollback", err)
			}
			testdb.Count(t, target, "SELECT COUNT(*) FROM consumer_offsets WHERE last_sequence=1 AND revision=2", 1)
			testdb.Count(t, target, "SELECT COUNT(*) FROM inbox_receipts", 1)
			testdb.Count(t, target, "SELECT n FROM effects", 1)
			concurrent(next)
			testdb.Count(t, target, "SELECT COUNT(*) FROM consumer_offsets WHERE last_sequence=2 AND revision=3", 1)
			testdb.Count(t, target, "SELECT COUNT(*) FROM inbox_receipts", 2)
			testdb.Count(t, target, "SELECT n FROM effects", 2)
		})
	}
}
