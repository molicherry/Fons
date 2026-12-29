//go:build fons_data

package events

import (
	"errors"
	"testing"
	"time"

	"fons.dev/fons/internal/fault"
	ex "fons.dev/fons/internal/modules/execution"
	"fons.dev/fons/internal/testdb"
)

func TestDeliveryWorkerProbe(t *testing.T) {
	for _, pg := range []bool{false, true} {
		t.Run(map[bool]string{true: "postgres", false: "sqlite"}[pg], func(t *testing.T) {
			ctx := t.Context()
			d, _ := testdb.Domain(t, pg, testdb.Location(t, pg), OutboxMigration(pg))
			now := time.Now()
			o := Outbox{Source: d, Clock: func() time.Time { return now }}
			check := func(want bool) {
				t.Helper()
				got, e := o.MayHaveWork(ctx)
				if e != nil || got != want {
					t.Fatalf("delivery work=%t want %t, %v", got, want, e)
				}
			}
			must(t, o.Subscribe(ctx, "s", "one"))
			check(false)
			first := publish(t, o, "s", 1)
			publish(t, o, "s", 2)
			must(t, o.Drain(ctx, "s", "one", 1))
			check(true)
			a := claim(t, o)
			check(false)
			// The next delivery cannot jump a retry or a live claim.
			if next, e := o.Claim(ctx); e != nil || next != nil {
				t.Fatal("stale positive", e)
			}
			must(t, o.Finish(ctx, a, errors.New("retry later")))
			check(false)
			now = now.Add(time.Duration(ex.BackoffMS(a.Attempt)) * time.Millisecond)
			check(true)
			b := claim(t, o)
			if b.Event.ID != first.ID || b.Attempt != 2 {
				t.Fatal("retry order")
			}
			check(false)
			now = now.Add(ex.LeaseMS * time.Millisecond)
			check(true)
			c := claim(t, o)
			if c.Event.ID != first.ID || c.Attempt != 3 {
				t.Fatal("reclaim order")
			}
			must(t, o.Finish(ctx, c, fault.New("FORBIDDEN", "test")))
			check(false)
			must(t, o.Resume(ctx, "one", first.ID, c.Attempt))
			check(true)
			target, _ := receiver(t, pg, testdb.Location(t, pg))
			in := consumer(target, d.Namespace(), "s", "one")
			next := claim(t, o)
			must(t, in.Consume(ctx, next))
			must(t, o.Finish(ctx, next, nil))
			check(true)
			next = claim(t, o)
			must(t, in.Consume(ctx, next))
			must(t, o.Finish(ctx, next, nil))
			check(false)
			testdb.Count(t, target, "SELECT n FROM effects", 2)
		})
	}
}
