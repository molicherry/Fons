//go:build fons_data

package events

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"testing"
	"time"

	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/fault"
	ex "fons.dev/fons/internal/modules/execution"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/testdb"
)

// Interpose only at the commit boundary of the real SQL transaction.
// A failed statement must undo both source writes. A lost reply must
// never return a claim even if the transaction actually committed.
type handoffProbe struct {
	storage.Database
	failSQL, loseReply bool
	calls, commits     int
	wrotePair          bool
}

func (p *handoffProbe) Write(ctx context.Context, epoch string, fn func(context.Context, storage.Tx) error) error {
	p.calls++
	err := p.Database.Write(ctx, epoch, func(c context.Context, tx storage.Tx) error {
		if e := fn(c, tx); e != nil {
			return e
		}
		var ack, claims int
		if e := tx.QueryRow(c, `SELECT acknowledged_sequence,(SELECT COUNT(*) FROM outbox_deliveries WHERE state='dispatching') FROM event_subscriptions`).Scan(&ack, &claims); e != nil {
			return e
		}
		p.wrotePair = ack == 1 && claims == 1
		if p.failSQL {
			_, e := tx.Exec(c, `UPDATE outbox_deliveries SET state='invalid'`)
			return e
		}
		return nil
	})
	if err != nil {
		return err
	}
	p.commits++
	if p.loseReply {
		return storage.ErrCommitUnknown
	}
	return nil
}

func TestEventHandoff(t *testing.T) {
	for _, pg := range []bool{false, true} {
		t.Run(map[bool]string{true: "postgres", false: "sqlite"}[pg], func(t *testing.T) {
			ctx := t.Context()
			location := testdb.Location(t, pg)
			source, db := testdb.Domain(t, pg, location, OutboxMigration(pg))
			target, _ := receiver(t, !pg, testdb.Location(t, !pg))
			now := time.Now()
			o := Outbox{Source: source, Clock: func() time.Time { return now }}
			in := consumer(target, source.Namespace(), "s", "one")
			must(t, o.Subscribe(ctx, "s", "one"))
			first := publish(t, o, "s", 1)
			second := publish(t, o, "s", 2)
			third := publish(t, o, "s", 3)
			expired := claim(t, o)
			now = now.Add(ex.LeaseMS * time.Millisecond)
			active := claim(t, o)
			if active.Event.ID != first.ID || active.ClaimID == expired.ClaimID {
				t.Fatal("claim renewal")
			}
			must(t, in.Consume(ctx, active))
			tampered := active
			tampered.Event.Digest = second.Digest
			for _, bad := range []Delivery{expired, tampered} {
				next, e := o.AcknowledgeAndClaim(ctx, bad)
				conflict(t, e)
				if next != nil {
					t.Fatal("invalid ACK returned work")
				}
			}
			probe := &handoffProbe{Database: db, failSQL: true}
			var err error
			o.Source, err = core.NewAdmission(probe).Attach("primary", probe)
			must(t, err)
			if next, e := o.AcknowledgeAndClaim(ctx, active); e == nil || next != nil || !probe.wrotePair || probe.calls != 1 || probe.commits != 0 {
				t.Fatal("SQL fault did not roll back the pair", e)
			}
			testdb.Count(t, source, "SELECT acknowledged_sequence FROM event_subscriptions", 0)
			testdb.Count(t, source, "SELECT COUNT(*) FROM outbox_deliveries WHERE state='pending' AND attempt=0", 2)
			testdb.Count(t, target, "SELECT n FROM effects", 1)
			probe.failSQL, probe.loseReply, probe.wrotePair = false, true, false
			next, e := o.AcknowledgeAndClaim(ctx, active)
			if next != nil || e == nil || fault.Public(e).Code != "COMMIT_UNKNOWN" || !probe.wrotePair || probe.calls != 2 || probe.commits != 1 || !o.Source.Pending() {
				t.Fatal("lost commit reply leaked next claim", e)
			}
			if next, e = o.Claim(ctx); e == nil || next != nil || probe.calls != 2 {
				t.Fatal("bypassed unknown commit")
			}
			must(t, db.Close())
			o.Source, _ = testdb.Domain(t, pg, location, OutboxMigration(pg))
			testdb.Count(t, o.Source, "SELECT acknowledged_sequence FROM event_subscriptions", 1)
			again := claim(t, o)
			if again.Event.ID != second.ID || again.Attempt != 2 {
				t.Fatal("unexpected recovered lease")
			}
			must(t, in.Consume(ctx, again))
			setDigest := func(digest string) {
				must(t, o.Source.Update(ctx, func(c context.Context, tx storage.Tx) error {
					return ex.Changed(tx.Exec(c, `UPDATE outbox_events SET payload_digest=? WHERE event_id=?`, digest, third.ID))
				}))
			}
			setDigest(first.Digest)
			if next, e = o.AcknowledgeAndClaim(ctx, again); next != nil || e == nil || fault.Public(e).Reason != "event.digest" {
				t.Fatal("bad envelope selected", e)
			}
			testdb.Count(t, o.Source, "SELECT acknowledged_sequence FROM event_subscriptions", 2)
			testdb.Count(t, o.Source, "SELECT COUNT(*) FROM outbox_deliveries WHERE state='pending' AND attempt=0", 1)
			setDigest(third.Digest)
			last := claim(t, o)
			must(t, in.Consume(ctx, last))
			next, e = o.AcknowledgeAndClaim(ctx, last)
			must(t, e)
			if next != nil {
				t.Fatal("unexpected work")
			}
			testdb.Count(t, o.Source, "SELECT acknowledged_sequence FROM event_subscriptions", 3)
			testdb.Count(t, target, "SELECT n FROM effects", 3)
			testdb.Count(t, target, "SELECT COUNT(*) FROM inbox_receipts", 3)
			t.Log("A10 handoff sql_rollback=1 lost_commit=1 claims_exposed=0 malformed_next_blocked=1 effects=3")
		})
	}
}

func TestEventHandoffCrash(t *testing.T) {
	open := func(t *testing.T, pg bool, path string) (Outbox, Inbox, storage.Database) {
		d, db := testdb.Domain(t, pg, path, OutboxMigration(pg), InboxMigration(pg), storage.Migration{Owner: "test", ID: "1", SQL: "CREATE TABLE effects(n INTEGER); INSERT INTO effects VALUES(0)"})
		return Outbox{Source: d}, consumer(d, d.Namespace(), "s", "one"), db
	}
	ctx := t.Context()
	if path := os.Getenv("FONS_HANDOFF_PATH"); path != "" {
		o, i, _ := open(t, os.Getenv("FONS_HANDOFF_PG") == "true", path)
		first := claim(t, o)
		must(t, i.Consume(ctx, first))
		next, e := o.AcknowledgeAndClaim(ctx, first)
		must(t, e)
		if next == nil || next.Event.Sequence != 2 || next.Attempt != 1 {
			t.Fatal("missing new claim")
		}
		os.Exit(88)
	}
	for _, pg := range []bool{false, true} {
		t.Run(map[bool]string{true: "postgres", false: "sqlite"}[pg], func(t *testing.T) {
			path := testdb.Location(t, pg)
			o, _, db := open(t, pg, path)
			must(t, o.Subscribe(ctx, "s", "one"))
			publish(t, o, "s", 1)
			second := publish(t, o, "s", 2)
			must(t, db.Close())
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestEventHandoffCrash$")
			cmd.Env = append(os.Environ(), "FONS_HANDOFF_PATH="+path, "FONS_HANDOFF_PG="+strconv.FormatBool(pg))
			data, e := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(e, &exit) || exit.ExitCode() != 88 {
				t.Fatalf("child %v %s", e, data)
			}
			out, in, _ := open(t, pg, path)
			testdb.Count(t, out.Source, "SELECT acknowledged_sequence FROM event_subscriptions", 1)
			testdb.Count(t, out.Source, "SELECT n FROM effects", 1)
			d := claim(t, out)
			if d.Event.ID != second.ID || d.Attempt != 2 {
				t.Fatal("crash lost next event")
			}
			must(t, in.Consume(ctx, d))
			must(t, in.Consume(ctx, d))
			must(t, out.Finish(ctx, d, nil))
			testdb.Count(t, out.Source, "SELECT n FROM effects", 2)
			testdb.Count(t, out.Source, "SELECT COUNT(*) FROM inbox_receipts", 2)
			testdb.Count(t, out.Source, "SELECT acknowledged_sequence FROM event_subscriptions", 2)
			t.Log("A10 handoff child_exit=88 reclaimed_attempt=2 effects=2")
		})
	}
}
