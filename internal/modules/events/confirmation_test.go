//go:build fons_data

package events

import (
	"context"
	"testing"

	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/testdb"
)

func TestDeliveryConfirmation(t *testing.T) {
	for _, pg := range []bool{false, true} {
		t.Run(map[bool]string{true: "postgres", false: "sqlite"}[pg], func(t *testing.T) {
			ctx := t.Context()
			source, _ := testdb.Domain(t, pg, testdb.Location(t, pg), OutboxMigration(pg))
			target, _ := receiver(t, !pg, testdb.Location(t, !pg))
			o := Outbox{Source: source}
			i := consumer(target, source.Namespace(), "s", "one")
			must(t, o.Subscribe(ctx, "s", "one"))
			publish(t, o, "s", 1)
			publish(t, o, "s", 2)
			first := claim(t, o)
			must(t, i.Consume(ctx, first))
			must(t, i.Consume(ctx, first))
			change := func(n int) {
				must(t, source.Update(ctx, func(c context.Context, tx storage.Tx) error {
					_, err := tx.Exec(c, "UPDATE event_subscriptions SET acknowledged_sequence=?", n)
					return err
				}))
			}
			// Even when the delivery CAS matches, a changed subscription must
			// abort that update and must not expose a successor.
			change(1)
			next, err := o.AcknowledgeAndClaim(ctx, first)
			conflict(t, err)
			if next != nil {
				t.Fatal("returned a claim after CAS failure")
			}
			testdb.Count(t, source, "SELECT COUNT(*) FROM outbox_deliveries WHERE state='dispatching' AND attempt=1", 1)
			testdb.Count(t, source, "SELECT COUNT(*) FROM outbox_deliveries WHERE state='pending' AND attempt=0", 1)
			change(0)
			next, err = o.AcknowledgeAndClaim(ctx, first)
			must(t, err)
			if next == nil || next.Event.Sequence != 2 {
				t.Fatal("missing successor")
			}

			reused := *next
			reused.Event.ID = first.Event.ID
			reused.Event.Digest, err = reused.Event.digest()
			must(t, err)
			identity := func(in Inbox, d Delivery) {
				t.Helper()
				e := in.Consume(ctx, d)
				if e == nil || fault.Public(e).Reason != "event.identity" {
					t.Fatal("accepted a used identity", e)
				}
			}
			identity(i, reused)
			// Event IDs are unique per consumer across streams in this namespace.
			other := consumer(target, source.Namespace(), "other", "one")
			reused.Event.Stream = "other"
			reused.Event.Sequence = 1
			reused.Event.Digest, err = reused.Event.digest()
			must(t, err)
			identity(other, reused)
			testdb.Count(t, target, "SELECT streams FROM consumer_capacity", 1)
			testdb.Count(t, target, "SELECT last_sequence FROM consumer_offsets", 1)
			testdb.Count(t, target, "SELECT n FROM effects", 1)
			// An unseen ID below the watermark cannot be acknowledged as a duplicate.
			ghost := first
			ghost.Event.ID = core.Identity()
			ghost.Event.Digest, err = ghost.Event.digest()
			must(t, err)
			conflict(t, i.Consume(ctx, ghost))
			must(t, i.Consume(ctx, *next))
			must(t, o.Finish(ctx, *next, nil))
			// A previously applied ID at another ordinal must be diagnosed
			// even when the requested sequence is already below the watermark.
			reused = *next
			reused.Event.ID = first.Event.ID
			reused.Event.Digest, err = reused.Event.digest()
			must(t, err)
			identity(i, reused)
			must(t, i.Consume(ctx, first))
			testdb.Count(t, target, "SELECT n FROM effects", 2)
			testdb.Count(t, target, "SELECT COUNT(*) FROM inbox_receipts", 2)
			testdb.Count(t, source, "SELECT acknowledged_sequence FROM event_subscriptions", 2)
		})
	}
}
