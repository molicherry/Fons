//go:build fons_data

package workspace

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"fons.dev/fons/internal/fault"
	ex "fons.dev/fons/internal/modules/execution"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/testdb"
)

// Use real sources with no background workers. A busy first source must
// yield to the second before requesting another turn.
func TestEventTurnFairness(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	t.Setenv("FONS_SOURCE_EXTRA", testdb.Postgres(t))
	cfg, err := Init(ctx, root, Config{App: "fair", Driver: "sqlite", Sources: true, Events: true})
	if err != nil {
		t.Fatal(err)
	}
	h, err := open(ctx, root, cfg, false, "")
	if err != nil {
		t.Fatal(err)
	}
	defer h.close()
	o := operator{t, h}
	o.call("source.register", args{"source_id": "extra", "connection_ref": "FONS_SOURCE_EXTRA", "operation_id": "register"})
	for n := range 2*ex.Batch + 1 {
		o.save(fmt.Sprintf("first.%d", n), "0", "turn")
	}
	o.bind(records.Owner, records.ID, "extra", "1")
	o.save("other", "0", "turn")
	d, err := h.eventSource(ctx, "extra")
	if err != nil {
		t.Fatal(err)
	}
	more, err := h.pumpEvents(ctx)
	if err != nil || !more {
		t.Fatal("no continuation", more, err)
	}
	testdb.Count(t, h.primary, "SELECT acknowledged_sequence FROM event_subscriptions", ex.Batch)
	testdb.Count(t, d, "SELECT acknowledged_sequence FROM event_subscriptions", 1)
	testdb.Count(t, h.primary, "SELECT COUNT(*) FROM outbox_deliveries WHERE attempt=0 AND state='pending'", ex.Batch+1)
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	if more, err = h.pumpEvents(stopped); more || !errors.Is(err, context.Canceled) {
		t.Fatal("cancelled turn", more, err)
	}
	testdb.Count(t, h.primary, "SELECT acknowledged_sequence FROM event_subscriptions", ex.Batch)
	// A full turn on the first source must not cause a retry loop on
	// another source that has just reported a failed integrity check.
	o.save("other2", "0", "turn")
	var digest string
	if err = d.Update(ctx, func(c context.Context, tx storage.Tx) error {
		if e := tx.QueryRow(c, "SELECT payload_digest FROM outbox_events WHERE stream_sequence=2").Scan(&digest); e != nil {
			return e
		}
		return ex.Changed(tx.Exec(c, "UPDATE outbox_events SET payload_digest=(SELECT payload_digest FROM outbox_events WHERE stream_sequence=1) WHERE stream_sequence=2"))
	}); err != nil {
		t.Fatal(err)
	}
	if more, err = h.pumpEvents(ctx); more || err == nil || fault.Public(err).Reason != "event.digest" {
		t.Fatal("immediate retry after error", more, err)
	}
	testdb.Count(t, h.primary, "SELECT acknowledged_sequence FROM event_subscriptions", 2*ex.Batch)
	testdb.Count(t, d, "SELECT acknowledged_sequence FROM event_subscriptions", 1)
	testdb.Count(t, d, "SELECT COUNT(*) FROM outbox_deliveries WHERE attempt=0 AND state='pending'", 1)
	if err = d.Update(ctx, func(c context.Context, tx storage.Tx) error {
		return ex.Changed(tx.Exec(c, "UPDATE outbox_events SET payload_digest=? WHERE stream_sequence=2", digest))
	}); err != nil {
		t.Fatal(err)
	}
	if more, err = h.pumpEvents(ctx); more || err != nil {
		t.Fatal("partial turn", more, err)
	}
	testdb.Count(t, h.primary, "SELECT SUM(saved) FROM example_event_counts", 2*ex.Batch+3)
	if more, err = h.pumpEvents(ctx); more || err != nil {
		t.Fatal("idle turn", more, err)
	}
}
