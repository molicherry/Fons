//go:build fons_data

package events

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"testing"
	"time"

	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/fault"
	ex "fons.dev/fons/internal/modules/execution"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/testdb"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func conflict(t *testing.T, e error) {
	t.Helper()
	if e == nil || fault.Public(e).Code != "CONFLICT" {
		t.Fatal("want conflict", e)
	}
}
func publish(t *testing.T, o Outbox, stream string, rev int64) Event {
	t.Helper()
	var ev Event
	must(t, o.Source.Update(t.Context(), func(c context.Context, tx storage.Tx) error {
		var e error
		ev, e = o.Publish(c, tx, Message{Stream: stream, Owner: "owner", Contract: "count", Version: "1", Resource: "item", Revision: rev, Payload: json.RawMessage(`{"value":1}`)})
		return e
	}))
	return ev
}
func claim(t *testing.T, o Outbox) Delivery {
	t.Helper()
	d, e := o.Claim(t.Context())
	must(t, e)
	if d == nil {
		t.Fatal("no claim")
	}
	return *d
}
func consumer(d *core.Domain, ns, stream, consumer string) Inbox {
	return Inbox{Target: d, Namespace: ns, Stream: stream, Owner: "owner", Contract: "count", Version: "1", Consumer: consumer, Effect: func(c context.Context, tx storage.Tx, e Event) error {
		_, err := tx.Exec(c, "UPDATE effects SET n=n+1")
		return err
	}}
}
func receiver(t *testing.T, pg bool, path string) (*core.Domain, storage.Database) {
	return testdb.Domain(t, pg, path, InboxMigration(pg), storage.Migration{Owner: "test", ID: "1", SQL: "CREATE TABLE effects(n INTEGER); INSERT INTO effects VALUES(0)"})
}
func TestOrderingAndRetention(t *testing.T) {
	for _, pg := range []bool{false, true} {
		t.Run(map[bool]string{false: "sqlite-pg", true: "pg-sqlite"}[pg], func(t *testing.T) {
			ctx := t.Context()
			source, _ := testdb.Domain(t, pg, testdb.Location(t, pg), OutboxMigration(pg))
			target, _ := receiver(t, !pg, testdb.Location(t, !pg))
			now := time.Now()
			o := Outbox{source, func() time.Time { return now }}
			i := consumer(target, source.Namespace(), "stream", "one")
			must(t, o.Subscribe(ctx, "stream", "one"))
			fail := errors.New("rolled back")
			err := source.Update(ctx, func(c context.Context, tx storage.Tx) error {
				if _, e := o.Publish(c, tx, Message{Stream: "stream", Owner: "owner", Contract: "count", Version: "1", Payload: json.RawMessage(`{}`)}); e != nil {
					return e
				}
				return fail
			})
			if !errors.Is(err, fail) {
				t.Fatal(err)
			}
			first := publish(t, o, "stream", 1)
			second := publish(t, o, "stream", 5)
			third := publish(t, o, "stream", 9)
			if first.Sequence != 1 || second.Sequence != 2 || third.Sequence != 3 {
				t.Fatal("stream gap")
			}
			old := claim(t, o)
			if next, err := o.Claim(ctx); next != nil || err != nil {
				t.Fatal("two live claims", err)
			}
			now = now.Add(ex.LeaseMS * time.Millisecond)
			live := claim(t, o)
			if live.ClaimID == old.ClaimID || live.Attempt != 2 || live.Event.ID != old.Event.ID {
				t.Fatal("claim recovery")
			}
			conflict(t, o.Finish(ctx, old, nil))
			done := make(chan error, 2)
			for range 2 {
				go func() { done <- i.Consume(ctx, live) }()
			}
			must(t, <-done)
			must(t, <-done)
			must(t, o.Finish(ctx, live, nil))
			conflict(t, i.Consume(ctx, Delivery{Consumer: "one", Event: third}))
			altered := live
			altered.Event.Payload = json.RawMessage(`{"value":2}`)
			conflict(t, i.Consume(ctx, altered))
			altered.Event.Digest, _ = altered.Event.digest()
			conflict(t, i.Consume(ctx, altered))
			testdb.Count(t, target, "SELECT n FROM effects", 1)
			for _, want := range []Event{second, third} {
				d := claim(t, o)
				if d.Event.ID != want.ID {
					t.Fatal("order")
				}
				must(t, i.Consume(ctx, d))
				must(t, o.Finish(ctx, d, nil))
			}
			must(t, i.Consume(ctx, live))
			must(t, o.Subscribe(ctx, "other", "one"))
			publish(t, o, "other", 42)
			j := consumer(target, source.Namespace(), "other", "one")
			x := claim(t, o)
			must(t, j.Consume(ctx, x))
			must(t, o.Finish(ctx, x, nil))
			testdb.Count(t, target, "SELECT n FROM effects", 4)
			targets := map[string]Inbox{"one": i}
			conflict(t, o.Retire(ctx, "stream", "clean", 4, targets))
			now = now.Add(25 * time.Hour)
			if err = o.Retire(ctx, "stream", "clean", 4, nil); fault.Public(err).Code != "DEPENDENCY_BLOCKED" {
				t.Fatal(err)
			}
			testdb.Count(t, source, "SELECT count(*) FROM outbox_events", 4)
			must(t, o.Retire(ctx, "stream", "clean", 4, targets))
			must(t, o.Retire(ctx, "stream", "clean", 4, targets))
			testdb.Count(t, target, "SELECT count(*) FROM inbox_receipts", 1)
			testdb.Count(t, source, "SELECT count(*) FROM outbox_events", 1)
			if err = i.Consume(ctx, live); fault.Public(err).Reason != "event.retention-expired" {
				t.Fatal(err)
			}
			conflict(t, o.Subscribe(ctx, "stream", "fresh"))
			must(t, o.Subscribe(ctx, "stream", "one"))
			if e := publish(t, o, "stream", 77); e.Sequence != 4 {
				t.Fatal("stream sequence reused")
			}
		})
	}
}

func TestDrainingBoundary(t *testing.T) {
	ctx := t.Context()
	d, _ := testdb.Domain(t, false, testdb.Location(t, false), OutboxMigration(false))
	target, _ := receiver(t, false, testdb.Location(t, false))
	now := time.Now()
	o := Outbox{d, func() time.Time { return now }}
	must(t, o.Subscribe(ctx, "s", "first"))
	publish(t, o, "s", 1)
	must(t, o.Subscribe(ctx, "s", "second"))
	must(t, o.Drain(ctx, "s", "first", 1))
	publish(t, o, "s", 2)
	m := map[string]Inbox{}
	for _, k := range []string{"first", "second"} {
		m[k] = consumer(target, d.Namespace(), "s", k)
	}
	for range 3 {
		a := claim(t, o)
		must(t, m[a.Consumer].Consume(ctx, a))
		must(t, o.Finish(ctx, a, nil))
	}
	now = now.Add(25 * time.Hour)
	if err := o.Retire(ctx, "s", "both", 3, m); fault.Public(err).Reason != "event.split-at-drain" {
		t.Fatal(err)
	}
	if err := o.Retire(ctx, "s", "first-only", 2, map[string]Inbox{"first": m["first"]}); err == nil {
		t.Fatal("missing second confirmation")
	}
	testdb.Count(t, d, "SELECT count(*) FROM outbox_events", 2)
	must(t, o.Retire(ctx, "s", "first-only", 2, m))
	must(t, o.Retire(ctx, "s", "finish", 3, m))
	testdb.Count(t, d, "SELECT count(*) FROM outbox_events", 0)
}

// The child exits without defers at the real transaction boundary.
func TestCrashRedelivery(t *testing.T) {
	if point := os.Getenv("FONS_EVENT_CHILD"); point != "" {
		var d Delivery
		must(t, json.Unmarshal([]byte(os.Getenv("FONS_ENVELOPE")), &d))
		target, _ := receiver(t, os.Getenv("FONS_TARGET_PG") == "true", os.Getenv("FONS_TARGET_PATH"))
		i := consumer(target, d.Event.Namespace, d.Event.Stream, d.Consumer)
		if point == "P8" {
			effect := i.Effect
			i.Effect = func(ctx context.Context, tx storage.Tx, event Event) error {
				if err := effect(ctx, tx, event); err != nil {
					return err
				}
				// P8 is after both changes are visible inside the transaction.
				// The distinct exit status proves both checks ran before COMMIT.
				var n, receipts int
				must(t, tx.QueryRow(ctx, "SELECT n,(SELECT count(*) FROM inbox_receipts) FROM effects").Scan(&n, &receipts))
				if int64(n) != d.Event.Sequence || receipts != n {
					t.Fatalf("P8 pending effects=%d receipts=%d", n, receipts)
				}
				os.Exit(86)
				return nil
			}
		}
		must(t, i.Consume(t.Context(), d))
		os.Exit(87)
	}
	for _, name := range []string{"sqlite", "postgres", "postgres-next"} {
		t.Run(name, func(t *testing.T) {
			pg := name != "sqlite"
			path := testdb.Location(t, pg)
			sourcePath := testdb.Location(t, false)
			source, store := testdb.Domain(t, false, sourcePath, OutboxMigration(false))
			o := Outbox{Source: source}
			must(t, o.Subscribe(t.Context(), "s", "receiver"))
			before := 0
			if name == "postgres-next" {
				// Keep the same P8 and lost-reply cuts for an established
				// stream, where the lock and receipt share a statement.
				target, db := receiver(t, pg, path)
				publish(t, o, "s", 1)
				first := claim(t, o)
				i := consumer(target, first.Event.Namespace, "s", first.Consumer)
				must(t, i.Consume(t.Context(), first))
				must(t, o.Finish(t.Context(), first, nil))
				must(t, db.Close())
				before = 1
			}
			ev := publish(t, o, "s", int64(before+1))
			old := claim(t, o)
			must(t, store.Close())
			source, _ = testdb.Domain(t, false, sourcePath, OutboxMigration(false))
			o.Source = source
			d := claim(t, o)
			if d.Attempt != 2 || d.Event.ID != ev.ID {
				t.Fatal("old epoch not reclaimed")
			}
			conflict(t, o.Finish(t.Context(), old, nil))
			raw, _ := json.Marshal(d)
			for _, point := range []string{"P8", "after-commit"} {
				command := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestCrashRedelivery$")
				command.Env = append(os.Environ(), "FONS_EVENT_CHILD="+point, "FONS_ENVELOPE="+string(raw), "FONS_TARGET_PATH="+path, "FONS_TARGET_PG="+map[bool]string{true: "true", false: "false"}[pg])
				log, err := command.CombinedOutput()
				var killed *exec.ExitError
				committed := map[string]int{"P8": 0, "after-commit": 1}[point]
				if !errors.As(err, &killed) || killed.ExitCode() != 86+committed {
					t.Fatalf("child %s: %v %s", point, err, log)
				}
				want := before + committed
				t.Logf("A10-01 point=%s child_exit=%d attempt=%d observed_in_child=%d expected_after_exit=%d", point, killed.ExitCode(), d.Attempt, before+1, want)
				target, db := receiver(t, pg, path)
				testdb.Count(t, target, "SELECT n FROM effects", want)
				testdb.Count(t, target, "SELECT count(*) FROM inbox_receipts", want)
				testdb.Count(t, target, "SELECT COALESCE(SUM(last_sequence),0) FROM consumer_offsets", want)
				if committed == 1 {
					i := consumer(target, d.Event.Namespace, d.Event.Stream, d.Consumer)
					must(t, i.Consume(t.Context(), d))
					must(t, o.Finish(t.Context(), d, nil))
					testdb.Count(t, target, "SELECT n FROM effects", want)
					testdb.Count(t, target, "SELECT count(*) FROM inbox_receipts", want)
					testdb.Count(t, source, "SELECT acknowledged_sequence FROM event_subscriptions", want)
				}
				must(t, db.Close())
			}
		})
	}
}
