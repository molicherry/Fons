//go:build fons_recovery && fons_data && fons_web && (linux || windows)

package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/storage/sqlite"
)

// Exercise the actual two semaphores independently. With eight sources
// sharing the Host, per-source admission can mask a full Host wait queue.
// Directly reserving permits makes both boundaries reproducible.
func TestNativeAdmissionRecovery(t *testing.T) {
	raw, e := os.ReadFile("../../tests/f3/budget.json")
	if e != nil {
		t.Fatal(e)
	}
	var cfg struct {
		Queue struct {
			Host, Source        [2]int
			Excess, Repetitions int
			Cancel              float64 `json:"cancel_fraction"`
			Reclaim             int64   `json:"reclaim_ms"`
			Finish              int64   `json:"finish_ms"`
			Remaining           int     `json:"max_remaining"`
		}
	}
	if e = json.Unmarshal(raw, &cfg); e != nil {
		t.Fatal(e)
	}
	q := cfg.Queue
	if q.Cancel != 0.5 || q.Excess != 16 || q.Repetitions != 3 || q.Remaining != 0 {
		t.Fatal("incorrect queue budget")
	}
	db, e := sqlite.Open(t.Context(), filepath.Join(t.TempDir(), "pressure.db"), "test", true)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	a := NewAdmission(db)
	d, e := a.Attach("primary", db)
	if e != nil {
		t.Fatal(e)
	}
	type sample map[string]any
	reports := []sample{}
	for _, tc := range []struct {
		name   string
		b      limit
		bounds [2]int
	}{{"source", d.budget, q.Source}, {"host", a.host, q.Host}} {
		l := tc.b
		active, queued := tc.bounds[0], tc.bounds[1]
		if cap(l.active) != active || cap(l.queued) != queued {
			t.Fatal("capacity changed", tc.name)
		}
		for repeat := 1; repeat <= q.Repetitions; repeat++ {
			t.Run(fmt.Sprintf("%s-%d", tc.name, repeat), func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), time.Duration(q.Finish)*time.Millisecond)
				defer cancel()
				started := time.Now()
				var held []func()
				for range active {
					release, e := l.enter(ctx)
					if e != nil {
						t.Fatal(e)
					}
					held = append(held, release)
				}
				type done struct {
					cancelled bool
					err       error
					us        int64
				}
				results := make(chan done, 2*queued)
				cancels := make([]context.CancelFunc, queued)
				enqueue := func(c context.Context, drop bool) {
					go func() {
						began := time.Now()
						release, err := l.enter(c)
						if err == nil {
							release()
						}
						results <- done{drop, err, time.Since(began).Microseconds()}
					}()
				}
				for i := range queued {
					c, stop := context.WithCancel(ctx)
					cancels[i] = stop
					enqueue(c, i%2 == 0)
				}
				awaitFull := func() {
					for len(l.queued) != cap(l.queued) && ctx.Err() == nil {
						runtime.Gosched()
					}
					if ctx.Err() != nil || len(l.active) != active {
						t.Fatal("did not reach configured bounds")
					}
				}
				awaitFull()
				reject := func() {
					for range q.Excess {
						if release, err := l.enter(ctx); err == nil {
							release()
							t.Fatal("admitted above capacity")
						} else if fault.Public(err).Code != "RESOURCE_EXHAUSTED" {
							t.Fatal("unexpected rejection", err)
						}
					}
				}
				reject()
				stopped := time.Now()
				for i, c := range cancels {
					if i%2 == 0 {
						c()
					}
				}
				next := func() done {
					select {
					case r := <-results:
						return r
					case <-ctx.Done():
						t.Fatal("stalled")
						return done{}
					}
				}
				for range queued / 2 {
					r := next()
					if !r.cancelled || !errors.Is(r.err, context.Canceled) {
						t.Fatal("wrong cancellation", r.err)
					}
				}
				reclaimed := time.Since(stopped)
				if reclaimed > time.Duration(q.Reclaim)*time.Millisecond || len(l.queued) != queued/2 || len(l.active) != active {
					t.Fatal("slow cancellation or lost capacity", reclaimed)
				}
				for range queued / 2 {
					enqueue(ctx, false)
				}
				awaitFull()
				reject()
				for _, release := range held {
					release()
				}
				var waits []int64
				for range queued {
					r := next()
					if r.cancelled || r.err != nil {
						t.Fatal("queue did not drain", r.err)
					}
					waits = append(waits, r.us)
				}
				if len(l.active) != q.Remaining || len(l.queued) != q.Remaining {
					t.Fatal("permits leaked")
				}
				// A physical transaction on this same domain must work after
				// every fill, cancellation and refill.
				var count int
				if e := d.Read(ctx, func(c context.Context, tx storage.Tx) error {
					return tx.QueryRow(c, "SELECT COUNT(*) FROM fons_ownership WHERE slot=1").Scan(&count)
				}); e != nil || count != 1 {
					t.Fatal("domain unusable", count, e)
				}
				if ctx.Err() != nil {
					t.Fatal(ctx.Err())
				}
				slices.Sort(waits)
				percentile := func(p int) int64 { return waits[(p*len(waits)-1)/100] }
				reports = append(reports, sample{"layer": tc.name, "run": repeat, "peak_active": active, "peak_queued": queued,
					"rejected": q.Excess * 2, "cancelled": queued / 2, "refilled": queued / 2, "remaining": len(l.active) + len(l.queued),
					"reclaim_us": reclaimed.Microseconds(), "elapsed_us": time.Since(started).Microseconds(),
					"p50_wait_us": percentile(50), "p95_wait_us": percentile(95), "p99_wait_us": percentile(99)})
			})
		}
	}
	if dir := os.Getenv("FONS_F3_REPORT"); dir != "" && !t.Failed() {
		b, e := json.MarshalIndent(reports, "", "  ")
		if e != nil {
			t.Fatal(e)
		}
		if e = os.WriteFile(filepath.Join(dir, "pressure.json"), append(b, '\n'), 0600); e != nil {
			t.Fatal(e)
		}
	}
}
