//go:build fons_data

package events

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"sync"
	"testing"

	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/testdb"
)

type publishTrace struct {
	storage.Tx
	statements int
}

func (p *publishTrace) Exec(ctx context.Context, s string, a ...any) (sql.Result, error) {
	p.statements++
	return p.Tx.Exec(ctx, s, a...)
}
func (p *publishTrace) QueryRow(ctx context.Context, s string, a ...any) storage.Row {
	p.statements++
	return p.Tx.QueryRow(ctx, s, a...)
}
func (p *publishTrace) Query(ctx context.Context, s string, a ...any) (storage.Rows, error) {
	p.statements++
	return p.Tx.Query(ctx, s, a...)
}

func (p *publishTrace) PostgresDialect() bool { return storage.IsPostgres(p.Tx) }

func TestEventAllocation(t *testing.T) {
	for _, pg := range []bool{false, true} {
		t.Run(map[bool]string{true: "postgres", false: "sqlite"}[pg], func(t *testing.T) {
			ctx := t.Context()
			source, _ := testdb.Domain(t, pg, testdb.Location(t, pg), OutboxMigration(pg))
			o := Outbox{Source: source}
			must(t, o.Subscribe(ctx, "stream", "a"))
			must(t, o.Subscribe(ctx, "stream", "b"))
			post := func(name string, fail error) (ev Event, statements int, err error) {
				err = source.Update(ctx, func(c context.Context, tx storage.Tx) error {
					p := &publishTrace{Tx: tx}
					var e error
					ev, e = o.Publish(c, p, Message{Stream: name, Owner: "owner", Contract: "count", Version: "1", Payload: json.RawMessage(`{"ok":true}`)})
					statements = p.statements
					if e != nil {
						return e
					}
					return fail
				})
				return
			}
			_, _, err := post("missing", nil)
			if err == nil || fault.Public(err).Reason != "execution.cas" {
				t.Fatal("missing stream", err)
			}
			abort := errors.New("abort allocation")
			if _, _, e := post("stream", abort); !errors.Is(e, abort) {
				t.Fatal(e)
			}
			first, n, err := post("stream", nil)
			must(t, err)
			want := 4
			if pg {
				want = 2
			}
			if first.Sequence != 1 || n != want {
				t.Fatalf("first sequence=%d statements=%d, want 1 and %d", first.Sequence, n, want)
			}
			must(t, o.Drain(ctx, "stream", "b", 1))
			const writers = 8
			var wg sync.WaitGroup
			start := make(chan struct{})
			for i := range writers {
				wg.Go(func() {
					<-start
					var rollback error
					if i == 0 {
						rollback = abort
					}
					_, count, e := post("stream", rollback)
					if !errors.Is(e, rollback) || count != n {
						t.Errorf("writer %d statements=%d error=%v", i, count, e)
					}
				})
			}
			close(start)
			wg.Wait()
			testdb.Count(t, source, "SELECT last_sequence FROM event_streams", writers)
			testdb.Count(t, source, "SELECT events FROM event_capacity", writers)
			testdb.Count(t, source, "SELECT COUNT(DISTINCT stream_sequence) FROM outbox_events WHERE stream_sequence BETWEEN 1 AND ?", writers, writers)
			testdb.Count(t, source, "SELECT COUNT(*) FROM outbox_deliveries WHERE consumer_id='a'", writers)
			testdb.Count(t, source, "SELECT COUNT(*) FROM outbox_deliveries WHERE consumer_id='b'", 1)
			t.Logf("A10 allocation statements=%d writers=%d concurrent_rollbacks=1 committed_sequences=%d", n, writers, writers)

			// A rejection after sequence allocation must roll it back.
			must(t, source.Update(ctx, func(c context.Context, tx storage.Tx) error {
				_, e := tx.Exec(c, "UPDATE event_capacity SET events=32768")
				return e
			}))
			if _, _, e := post("stream", nil); e == nil || fault.Public(e).Reason != "event.capacity" {
				t.Fatal("capacity", e)
			}
			testdb.Count(t, source, "SELECT last_sequence FROM event_streams", writers)
			must(t, source.Update(ctx, func(c context.Context, tx storage.Tx) error {
				if _, e := tx.Exec(c, "UPDATE event_capacity SET events=?", writers); e != nil {
					return e
				}
				_, e := tx.Exec(c, "UPDATE event_streams SET last_sequence=?", int64(math.MaxInt64-1))
				return e
			}))
			last, _, err := post("stream", nil)
			must(t, err)
			if last.Sequence != math.MaxInt64 {
				t.Fatal("lost final sequence", last.Sequence)
			}
			if _, _, e := post("stream", nil); e == nil || fault.Public(e).Reason != "event.sequence" {
				t.Fatal("overflow", e)
			}
			testdb.Count(t, source, "SELECT COUNT(*) FROM event_streams WHERE last_sequence=9223372036854775807", 1)
			testdb.Count(t, source, "SELECT events FROM event_capacity", writers+1)
		})
	}
}
