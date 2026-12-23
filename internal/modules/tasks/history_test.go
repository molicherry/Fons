//go:build fons_data

package tasks

import (
	"context"
	"fmt"
	"testing"
	"time"

	"fons.dev/fons/internal/fault"
	ex "fons.dev/fons/internal/modules/execution"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/testdb"
)

func TestTaskRetention(t *testing.T) {
	for _, pg := range []bool{false, true} {
		t.Run(map[bool]string{true: "postgres", false: "sqlite"}[pg], func(t *testing.T) {
			q, _ := queue(t, pg, testdb.Location(t, pg))
			ctx := t.Context()
			now := time.Date(2026, 1, 9, 0, 0, 0, 0, time.UTC)
			q.Clock = func() time.Time { return now }
			id := submit(t, q, spec("manual"))
			must(t, q.RunLocal(ctx, one(t, q), count))
			v := schedule("skip")
			must(t, q.SaveSchedule(ctx, v, 0))
			now = now.Add(time.Minute)
			due, e := q.Scan(ctx, v.ID)
			must(t, e)
			scheduled := due.Firings[0]
			must(t, q.RunLocal(ctx, one(t, q), count))
			external := spec("external")
			external.Policy = Lookup
			external.Target = "remote"
			outside := submit(t, q, external)
			must(t, q.Cancel(ctx, outside))
			queued := submit(t, q, spec("unresolved"))
			first, e := q.List(ctx, "")
			must(t, e)
			if len(first) != 4 {
				t.Fatal(first)
			}
			rest, e := q.List(ctx, first[1].ID)
			must(t, e)
			if len(rest) != 2 || rest[0] != first[2] || rest[1] != first[3] {
				t.Fatal(rest)
			}
			now = now.Add(24*time.Hour - time.Millisecond)
			denied(t, q.RetireLocal(ctx, []string{id, scheduled}))
			now = now.Add(time.Millisecond)
			for _, ids := range [][]string{{}, {id, id}, {id, queued}, {id, outside}} {
				denied(t, q.RetireLocal(ctx, ids))
			}
			revoke := q
			revoke.Authorize = func(context.Context, storage.Tx, Spec, string) error { return fault.New("FORBIDDEN", "operator") }
			if page, err := revoke.List(ctx, ""); page != nil || fault.Public(err).Code != "FORBIDDEN" {
				t.Fatal(page, err)
			}
			denied(t, revoke.RetireLocal(ctx, []string{id}))
			_, e = q.Submit(ctx, spec("manual"))
			if fault.Public(e).Reason != "task.retention-expired" {
				t.Fatal("expired key not rejected", e)
			}
			testdb.Count(t, q.Source, "SELECT retained FROM task_capacity", 4)
			testdb.Count(t, q.Source, "SELECT COUNT(*) FROM task_attempts", 2)
			// A rolled-back watermark is an inconsistent recovery point. Do not
			// erase the last evidence of the occurrence until it is repaired.
			watermark := func(at int64) {
				must(t, q.Source.Update(ctx, func(c context.Context, tx storage.Tx) error {
					_, err := tx.Exec(c, "UPDATE task_schedules SET last_evaluated_at=?", at)
					return err
				}))
			}
			watermark(due.Watermark - minute)
			denied(t, q.RetireLocal(ctx, []string{id, scheduled}))
			watermark(due.Watermark)
			must(t, q.RetireLocal(ctx, []string{id, scheduled}))
			testdb.Count(t, q.Source, "SELECT retained FROM task_capacity", 2)
			testdb.Count(t, q.Source, "SELECT active FROM task_capacity", 1)
			testdb.Count(t, q.Source, "SELECT COUNT(*) FROM task_attempts", 0)
			testdb.Count(t, q.Source, "SELECT COUNT(*) FROM schedule_firings", 0)
			testdb.Count(t, q.Source, "SELECT n FROM counter", 2)
			state(t, q, queued, "queued")
			state(t, q, outside, "cancelled")
			again, e := q.Scan(ctx, v.ID)
			must(t, e)
			if len(again.Firings) > 0 {
				t.Fatal("retired occurrence replayed")
			}
			if other := submit(t, q, spec("manual")); other == id {
				t.Fatal("reused task identity")
			}
		})
	}
}

func TestScheduleLimit(t *testing.T) {
	q, _ := queue(t, false, testdb.Location(t, false))
	s := schedule("skip")
	for n := range ex.Batch {
		s.ID = fmt.Sprint("every", n)
		must(t, q.SaveSchedule(t.Context(), s, 0))
	}
	must(t, q.SaveSchedule(t.Context(), s, 1))
	s.ID = "blocked"
	if e := q.SaveSchedule(t.Context(), s, 0); fault.Public(e).Code != "RESOURCE_EXHAUSTED" {
		t.Fatal(e)
	}
	testdb.Count(t, q.Source, "SELECT count(*) FROM task_schedules", ex.Batch)
}
