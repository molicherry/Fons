//go:build fons_data

package workspace

import (
	"context"
	"errors"
	"testing"
	"time"

	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/modules/events"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/testdb"
)

// The worker steps are invoked synchronously. Count entries at the real
// database boundary, including transactions with no DML after fencing.
type pollDatabase struct {
	storage.Database
	reads, writes int
	failRead      error
}

func (p *pollDatabase) Verify(c context.Context) error {
	if v, ok := p.Database.(interface{ Verify(context.Context) error }); ok {
		return v.Verify(c)
	}
	return nil
}

func (p *pollDatabase) Read(c context.Context, fn func(context.Context, storage.Tx) error) error {
	p.reads++
	if p.failRead != nil {
		return p.failRead
	}
	return p.Database.Read(c, fn)
}
func (p *pollDatabase) Write(c context.Context, epoch string, fn func(context.Context, storage.Tx) error) error {
	p.writes++
	return p.Database.Write(c, epoch, fn)
}

func TestWorkerTransactions(t *testing.T) {
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			ctx := t.Context()
			must := func(e error) {
				t.Helper()
				if e != nil {
					t.Fatal(e)
				}
			}
			if driver == "postgres" {
				t.Setenv("FONS_PRIMARY", testdb.Postgres(t))
			}
			root := t.TempDir()
			cfg, e := Init(ctx, root, Config{App: "poll", Driver: driver, Events: true, Tasks: true})
			must(e)
			h, e := open(ctx, root, cfg, false, "")
			must(e)
			defer h.close()
			p := &pollDatabase{Database: h.raw}
			h.gate = core.NewAdmission(p)
			h.primary, e = h.gate.Attach("primary", p)
			must(e)
			q, out := h.queue(), events.Outbox{Source: h.primary}
			const turns = 32
			// The previous worker polled each of these mutating operations
			// every turn even with no attempts, schedules or deliveries.
			for range turns {
				d, err := out.Claim(ctx)
				must(err)
				id, err := q.RecoverOne(ctx)
				must(err)
				due, err := q.Due(ctx)
				must(err)
				a, err := q.Claim(ctx)
				must(err)
				if d != nil || id != "" || len(due) != 0 || a != nil {
					t.Fatal("nonempty control")
				}
			}
			old := p.writes
			if old != 3*turns || p.reads != turns {
				t.Fatal("control paths", old, p.reads)
			}
			oneTurn := func(c context.Context) error {
				again, err := h.pumpEvents(c)
				if again {
					t.Fatal("empty or partial turn requested an immediate poll")
				}
				return err
			}
			poll := func() { t.Helper(); must(oneTurn(ctx)); must(h.pumpTasks(ctx)) }
			checkIdle := func() {
				t.Helper()
				p.reads, p.writes = 0, 0
				for range turns {
					poll()
				}
				if p.reads != 2*turns || p.writes != 0 {
					t.Fatalf("idle reads=%d writes=%d, want %d and 0", p.reads, p.writes, 2*turns)
				}
			}
			checkIdle()
			t.Logf("A12 idle turns=%d control_writes=%d worker_writes=%d worker_reads=%d", turns, old, p.writes, p.reads)

			p.failRead = errors.New("test read failure")
			for _, step := range []func(context.Context) error{oneTurn, h.pumpTasks} {
				if err := step(ctx); !errors.Is(err, p.failRead) || p.writes != 0 {
					t.Fatal("probe failure", err, p.writes)
				}
			}
			p.failRead = nil
			op := operator{t, h}
			op.save("one", "0", "first")
			op.call("task.grant", args{"expected_revision": "1", "expires_at_ms": decimal(time.Now().Add(time.Hour).UnixMilli())})
			op.call("task.submit", args{"idempotency_key": "once"})
			poll()
			testdb.Count(t, h.primary, "SELECT acknowledged_sequence FROM event_subscriptions", 1)
			testdb.Count(t, h.primary, "SELECT saved FROM example_event_counts", 1)
			testdb.Count(t, h.primary, "SELECT increments FROM example_counter", 1)
			checkIdle()
			// Running attempts must wake recovery even when no task is
			// queued and there are no schedules or events to wake a worker.
			id, err := q.Submit(ctx, counterSpec("cancel"))
			must(err)
			a, err := q.Claim(ctx)
			must(err)
			if a == nil || a.Task.ID != id {
				t.Fatal("missing claimed task")
			}
			must(q.Cancel(ctx, id))
			must(h.pumpTasks(ctx))
			task, err := q.Get(ctx, id)
			must(err)
			if task.State != "cancelled" {
				t.Fatal("missed cancellation", task.State)
			}
			testdb.Count(t, h.primary, "SELECT increments FROM example_counter", 1)
			checkIdle()
		})
	}
}
