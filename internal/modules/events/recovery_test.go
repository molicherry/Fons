//go:build fons_data

package events

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	ex "fons.dev/fons/internal/modules/execution"
	"fons.dev/fons/internal/modules/tasks"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/testdb"
)

// Terminate the dispatcher without closing its pool after the committed
// claim and before the target even opens.
func TestCrashBeforeSend(t *testing.T) {
	if path := os.Getenv("FONS_DISPATCH_PATH"); path != "" {
		pg := os.Getenv("FONS_DISPATCH_PG") == "true"
		source, _ := testdb.Domain(t, pg, path, OutboxMigration(pg))
		d := claim(t, Outbox{Source: source})
		data, e := json.Marshal(d)
		must(t, e)
		must(t, os.WriteFile(os.Getenv("FONS_DISPATCH_PROOF"), data, 0600))
		os.Exit(85)
	}
	for _, pg := range []bool{false, true} {
		t.Run(map[bool]string{true: "postgres", false: "sqlite"}[pg], func(t *testing.T) {
			ctx := t.Context()
			path, proof := testdb.Location(t, pg), filepath.Join(t.TempDir(), "claim.json")
			source, db := testdb.Domain(t, pg, path, OutboxMigration(pg))
			out := Outbox{Source: source}
			must(t, out.Subscribe(ctx, "s", "one"))
			original := publish(t, out, "s", 2)
			must(t, db.Close())
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestCrashBeforeSend$")
			cmd.Env = append(os.Environ(), "FONS_DISPATCH_PATH="+path, "FONS_DISPATCH_PG="+strconv.FormatBool(pg), "FONS_DISPATCH_PROOF="+proof)
			log, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 85 {
				t.Fatalf("child: %v %s", err, log)
			}
			raw, err := os.ReadFile(proof)
			must(t, err)
			var old Delivery
			must(t, json.Unmarshal(raw, &old))
			out.Source, _ = testdb.Domain(t, pg, path, OutboxMigration(pg))
			testdb.Count(t, out.Source, "SELECT COUNT(*) FROM outbox_deliveries WHERE state='dispatching' AND attempt=1 AND claim_id=?", 1, old.ClaimID)
			live := claim(t, out)
			if live.Attempt != 2 || live.Event.ID != original.ID || live.Event.ID != old.Event.ID || live.ClaimID == old.ClaimID {
				t.Fatal("changed event or reused claim")
			}
			conflict(t, out.Finish(ctx, old, nil))
			tampered := live
			tampered.Event.Payload = json.RawMessage(`{"value":42}`)
			conflict(t, out.Finish(ctx, tampered, nil))
			tampered.Event.Digest, err = tampered.Event.digest()
			must(t, err)
			conflict(t, out.Finish(ctx, tampered, errors.New("send error")))
			testdb.Count(t, out.Source, "SELECT COUNT(*) FROM outbox_deliveries WHERE state='dispatching' AND attempt=2 AND claim_id=?", 1, live.ClaimID)
			target, _ := receiver(t, !pg, testdb.Location(t, !pg))
			in := consumer(target, out.Source.Namespace(), "s", "one")
			must(t, in.Consume(ctx, old))
			must(t, in.Consume(ctx, live))
			must(t, out.Finish(ctx, live, nil))
			testdb.Count(t, target, "SELECT n FROM effects", 1)
			testdb.Count(t, out.Source, "SELECT acknowledged_sequence FROM event_subscriptions", 1)
		})
	}
}

func TestInboxEnqueueAndRepair(t *testing.T) {
	for _, pg := range []bool{false, true} {
		t.Run(map[bool]string{true: "postgres", false: "sqlite"}[pg], func(t *testing.T) {
			ctx := t.Context()
			now := time.Now()
			source, _ := testdb.Domain(t, !pg, testdb.Location(t, !pg), OutboxMigration(!pg))
			target, _ := testdb.Domain(t, pg, testdb.Location(t, pg), InboxMigration(pg), tasks.Migration(pg))
			out := Outbox{Source: source, Clock: func() time.Time { return now }}
			must(t, out.Subscribe(ctx, "s", "one"))
			ev := publish(t, out, "s", 1)
			next := publish(t, out, "s", 5)
			in := consumer(target, source.Namespace(), "s", "one")
			q := tasks.Queue{Source: target, Authorize: func(context.Context, storage.Tx, tasks.Spec, string) error { return nil }}
			fail := true
			in.Effect = func(c context.Context, tx storage.Tx, e Event) error {
				_, err := q.Enqueue(c, tx, tasks.Spec{Owner: "owner", Contract: "count", Version: "1", Scope: e.Namespace, Key: e.ID, Input: e.Payload, Initiator: "one", Identity: "one", Resource: json.RawMessage(`{"counter":"local"}`), Release: "v1", Policy: tasks.Local})
				if err != nil {
					return err
				}
				if fail {
					return errors.New("after task insert")
				}
				return nil
			}
			for attempt := int64(1); attempt <= ex.Attempts+1; attempt++ {
				d := claim(t, out)
				if d.Attempt != attempt || d.Event.ID != ev.ID {
					t.Fatal(d)
				}
				err := in.Consume(ctx, d)
				if err == nil || err.Error() != "after task insert" {
					t.Fatal(err)
				}
				must(t, out.Finish(ctx, d, err))
				testdb.Count(t, target, "SELECT count(*) FROM inbox_receipts", 0)
				testdb.Count(t, target, "SELECT count(*) FROM tasks", 0)
				testdb.Count(t, target, "SELECT active FROM task_capacity", 0)
				now = now.Add(time.Minute)
				if attempt >= ex.Attempts {
					if claim, e := out.Claim(ctx); claim != nil || e != nil {
						t.Fatal("retry limit lost", e)
					}
					conflict(t, out.Resume(ctx, "one", ev.ID, attempt-1))
					must(t, out.Resume(ctx, "one", ev.ID, attempt))
					conflict(t, out.Resume(ctx, "one", ev.ID, attempt))
				}
			}
			fail = false
			d := claim(t, out)
			must(t, in.Consume(ctx, d))
			must(t, in.Consume(ctx, d))
			must(t, out.Finish(ctx, d, nil))
			testdb.Count(t, target, "SELECT count(*) FROM inbox_receipts", 1)
			testdb.Count(t, target, "SELECT count(*) FROM tasks WHERE state='queued'", 1)
			testdb.Count(t, target, "SELECT count(*) FROM task_attempts", 0)
			if d = claim(t, out); d.Event.ID != next.ID {
				t.Fatal("stream did not resume")
			}
		})
	}
}
