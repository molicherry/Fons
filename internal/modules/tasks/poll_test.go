//go:build fons_data

package tasks

import (
	"context"
	"testing"
	"time"

	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/fault"
	ex "fons.dev/fons/internal/modules/execution"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/testdb"
)

func TestTaskWorkerProbe(t *testing.T) {
	for _, pg := range []bool{false, true} {
		t.Run(map[bool]string{true: "postgres", false: "sqlite"}[pg], func(t *testing.T) {
			ctx := t.Context()
			q, db := queue(t, pg, testdb.Location(t, pg))
			now := time.Now().Truncate(time.Minute)
			q.Clock = func() time.Time { return now }
			check := func(want bool) {
				t.Helper()
				got, e := q.MayHaveWork(ctx)
				if e != nil || got != want {
					t.Fatalf("task work=%t want %t, %v", got, want, e)
				}
			}
			check(false)
			id := submit(t, q, spec("sample"))
			check(true)
			authorize := q.Authorize
			q.Authorize = func(context.Context, storage.Tx, Spec, string) error {
				return fault.New("FORBIDDEN", "test.revoked")
			}
			// A positive probe must not grant authority to the next claim.
			none(t, q)
			q.Authorize = authorize
			state(t, q, id, "blocked")
			check(false)
			must(t, q.Resume(ctx, id))
			check(true)
			old := one(t, q)
			if old.Task.ID != id {
				t.Fatal("task identity")
			}
			now = now.Add(ex.LeaseMS * time.Millisecond)
			check(true)
			recovered, err := q.RecoverOne(ctx)
			must(t, err)
			if recovered != id {
				t.Fatal("missing recovery")
			}
			state(t, q, id, "retry-wait")
			check(false)
			now = now.Add(time.Duration(ex.BackoffMS(old.Task.Number)) * time.Millisecond)
			check(true)
			must(t, q.RunLocal(ctx, one(t, q), count))
			check(false)
			v := Schedule{ID: "minute", Template: spec("template"), Expression: "* * * * *", Zone: "UTC", Policy: "coalesce", Limit: 1, Enabled: true}
			must(t, q.SaveSchedule(ctx, v, 0))
			check(false)
			now = now.Truncate(time.Minute).Add(time.Minute)
			check(true)
			ids, e := q.Due(ctx)
			must(t, e)
			if len(ids) != 1 || ids[0] != v.ID {
				t.Fatal("missed schedule")
			}
			result, e := q.Scan(ctx, v.ID)
			must(t, e)
			if len(result.Firings) != 1 {
				t.Fatal("missed firing")
			}
			check(true)
			must(t, q.RunLocal(ctx, one(t, q), count))
			check(false)
			v.Enabled = false
			must(t, q.SaveSchedule(ctx, v, 1))
			now = now.Add(time.Minute)
			check(false)
			testdb.Count(t, q.Source, "SELECT n FROM counter", 2)

			// A fresh source generation must notice an interrupted
			// attempt even before its wall-clock lease has expired.
			id = submit(t, q, spec("interrupted"))
			a := one(t, q)
			q.Source.Stop()
			q.Source, e = core.NewAdmission(db).Attach("primary", db)
			must(t, e)
			check(true)
			recovered, e = q.RecoverOne(ctx)
			must(t, e)
			if recovered != id || a.Deadline <= now.UnixMilli() {
				t.Fatal("old generation not recovered")
			}
			denied(t, q.RunLocal(ctx, a, count))
			state(t, q, id, "retry-wait")
			check(false)
			testdb.Count(t, q.Source, "SELECT n FROM counter", 2)
		})
	}
}
