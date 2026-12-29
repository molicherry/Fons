//go:build fons_data

package workspace

import (
	"context"
	"errors"
	"testing"
	"time"

	"fons.dev/fons/internal/testdb"
)

func TestRecordPublisherBudget(t *testing.T) {
	t.Setenv("FONS_PRIMARY", testdb.Postgres(t))
	root := t.TempDir()
	cfg, err := Init(t.Context(), root, Config{App: "publishing", Driver: "postgres", Events: true})
	if err != nil {
		t.Fatal(err)
	}
	o, stop := start(t, root, cfg)
	defer stop()
	slots := o.h.data.publishers
	if cap(slots) != 2 {
		t.Fatal("publisher budget", cap(slots))
	}
	for range cap(slots) {
		slots <- struct{}{}
	}
	// Planning, snapshots and independent calls must still progress when no
	// publisher can start a write. No new record or receipt may be visible.
	id := o.newOp()
	in := encoded(args{"record_id": "one", "expected_revision": "0", "text": "value"})
	checks := 0
	a := actor{name: "operator", edit: true, current: func() error { checks++; return nil }}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if _, err = o.h.invoke(ctx, a, id, in); !errors.Is(err, context.DeadlineExceeded) || checks < 2 || len(slots) != 2 {
		t.Fatal("expected timeout after planning", err, checks, len(slots))
	}
	verify := func(n int) {
		for _, table := range []string{"example_transform_records", "fons_command_receipts", "outbox_events", "outbox_deliveries"} {
			testdb.Count(t, o.h.primary, "SELECT count(*) FROM "+table, n)
		}
	}
	verify(0)
	<-slots
	first, err := o.h.invoke(t.Context(), a, id, in)
	if err != nil || len(slots) != 1 {
		t.Fatal("retry", err)
	}
	slots <- struct{}{}
	replay, err := o.h.invoke(t.Context(), a, id, in)
	if err != nil || string(encoded(first)) != string(encoded(replay)) || len(slots) != 2 {
		t.Fatal("receipt replay", err)
	}
	verify(1)
	<-slots
	<-slots
}
