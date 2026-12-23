//go:build fons_data

package tasks

import (
	"context"
	"crypto/sha256"
	"fmt"
	"testing"
	"time"

	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/testdb"
)

func schedule(policy string) Schedule {
	return Schedule{ID: "every", Template: spec("template"), Expression: "* * * * *", Zone: "UTC", Policy: policy, Limit: 2, Enabled: true}
}
func TestCronCalendar(t *testing.T) {
	if fmt.Sprintf("%x", sha256.Sum256(zones)) != "8f55634d05f8bca1f7bc7c69c5933428c69357e0bdf565e5ba224e3f88ff12e8" {
		t.Fatal("tzdb lock")
	}
	v := schedule("bounded-catch-up")
	for _, expr := range []string{"0 1 3 * 1", "1 2 3 * mon", "1 2 3 0 *", "1 2 3 * * *", "@daily", "60 * * * *", "*/0 * * * *", "-1 * * * *", "0 22-2 * * *", "1, * * * *", "* * * * 7"} {
		v.Expression = expr
		_, e := parseCalendar(v)
		if e == nil {
			t.Fatal(expr)
		}
	}
	v.Expression = "2,15-59/15 0-23/3 * */2 1,5"
	c, e := parseCalendar(v)
	must(t, e)
	if !c.matches(time.Date(2026, 1, 2, 3, 30, 0, 0, time.UTC).UnixMilli()) || c.matches(time.Date(2026, 1, 2, 4, 30, 0, 0, time.UTC).UnixMilli()) {
		t.Fatal("step or union")
	}
	v.Zone = "America/New_York"
	for _, item := range []struct {
		month time.Month
		day   int
		expr  string
		hours []int
	}{{3, 8, "30 2 * * *", nil}, {11, 1, "30 1 * * *", []int{5, 6}}} {
		v.Expression = item.expr
		from := time.Date(2026, item.month, item.day, 0, 0, 0, 0, time.UTC).UnixMilli()
		due, _, e := evaluate(t.Context(), v, from, from+12*60*minute)
		must(t, e)
		if len(due) != len(item.hours) {
			t.Fatal(item.expr, due)
		}
		for n, h := range item.hours {
			if due[n] != from+int64(h*60+30)*minute {
				t.Fatal("DST", due)
			}
		}
	}
	v.Zone = "UTC"
	v.Expression = "0 12 1 1 *"
	v.Policy = "coalesce"
	end := time.Date(2026, 12, 31, 23, 59, 0, 0, time.UTC).UnixMilli()
	due, until, e := evaluate(t.Context(), v, end-365*1440*minute, end)
	must(t, e)
	if len(due) != 1 || due[0] != time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC).UnixMilli() || until != end {
		t.Fatal(due)
	}
}

func TestDurableSchedule(t *testing.T) {
	for _, pg := range []bool{false, true} {
		for _, policy := range []string{"skip", "coalesce", "bounded-catch-up"} {
			t.Run(fmt.Sprintf("%s/postgres=%v", policy, pg), func(t *testing.T) {
				q, _ := queue(t, pg, testdb.Location(t, pg))
				ctx := t.Context()
				v := schedule(policy)
				start := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
				now := start
				q.Clock = func() time.Time { return now }
				must(t, q.SaveSchedule(ctx, v, 0))
				now = start.Add(5 * time.Minute)
				batches := map[string][]int{"skip": {0}, "coalesce": {1}, "bounded-catch-up": {2, 2, 1}}
				total := 0
				for _, n := range batches[policy] {
					scan, e := q.Scan(ctx, v.ID)
					must(t, e)
					if len(scan.Firings) != n {
						t.Fatal("batch", scan)
					}
					total += n
					if policy == "bounded-catch-up" && scan.Watermark != start.UnixMilli()+int64(total)*minute {
						t.Fatal("watermark", scan)
					}
				}
				testdb.Count(t, q.Source, "SELECT count(*) FROM schedule_firings", total)
				if policy == "coalesce" {
					testdb.Count(t, q.Source, "SELECT count(*) FROM schedule_firings WHERE scheduled_at_utc=?", 1, now.UnixMilli())
				}
				now = start.Add(-time.Minute)
				back, e := q.Scan(ctx, v.ID)
				must(t, e)
				if !back.ClockRollback || back.Watermark != start.UnixMilli()+5*minute || len(back.Firings) != 0 {
					t.Fatal("clock rollback", back)
				}
				now = start.Add(9 * time.Minute)
				must(t, q.SaveSchedule(ctx, v, 1))
				denied(t, q.SaveSchedule(ctx, v, 1))
				noneYet, e := q.Scan(ctx, v.ID)
				must(t, e)
				if len(noneYet.Firings) > 0 {
					t.Fatal("revision reused minute")
				}
				now = now.Add(time.Minute)
				ids, e := q.Due(ctx)
				must(t, e)
				if len(ids) != 1 {
					t.Fatal("due")
				}
				good := q.Authorize
				q.Authorize = func(context.Context, storage.Tx, Spec, string) error {
					return fault.New("FORBIDDEN", "schedule.revoked")
				}
				_, e = q.Scan(ctx, v.ID)
				denied(t, e)
				testdb.Count(t, q.Source, "SELECT count(*) FROM tasks", total)
				q.Authorize = good
				finished := make(chan error, 2)
				for range 2 {
					go func() { _, err := q.Scan(ctx, v.ID); finished <- err }()
				}
				for range 2 {
					if e := <-finished; e != nil && fault.Public(e).Code != "CONFLICT" {
						t.Fatal(e)
					}
				}
				testdb.Count(t, q.Source, "SELECT count(*) FROM schedule_firings WHERE schedule_revision=2", 1)
				testdb.Count(t, q.Source, "SELECT count(*) FROM tasks", total+1)
			})
		}
	}
}
