//go:build fons_data

package core

import (
	"context"
	"errors"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/storage/sqlite"
)

func TestOrderedWriteAdmission(t *testing.T) {
	for _, reason := range []string{"cancel", "rebind", "pending", "blocked", "stopped", "resume"} {
		t.Run(reason, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			db, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "commands.db"), "ordered", true)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			a := NewAdmission(db)
			d, err := a.Attach("primary", db)
			if err != nil {
				t.Fatal(err)
			}
			slots := make(chan struct{}, 2)
			for range cap(slots) {
				slots <- struct{}{}
			}
			var stale atomic.Bool
			scoped := d.WithWriteLimit(slots).Lease(func() error {
				if stale.Load() {
					return fault.New("STALE_PLAN", "binding.changed")
				}
				return nil
			})
			// A blocked publisher reserves one source queue slot only. Neither
			// general admission nor the physical pool is held.
			var ran atomic.Bool
			child, stop := context.WithCancel(ctx)
			defer stop()
			done := make(chan error, 1)
			go func() {
				done <- scoped.Update(child, func(context.Context, storage.Tx) error { ran.Store(true); return nil })
			}()
			for len(d.budget.queued) != 1 && ctx.Err() == nil && !ran.Load() {
				runtime.Gosched()
			}
			if ctx.Err() != nil || ran.Load() || len(d.budget.queued) != 1 || len(d.budget.active)+len(a.host.active)+len(a.host.queued) != 0 {
				t.Fatal("writer held regular permits while waiting")
			}
			probe := func(c context.Context, tx storage.Tx) error {
				var one int
				return tx.QueryRow(c, "SELECT 1").Scan(&one)
			}
			if err = scoped.Read(ctx, probe); err != nil {
				t.Fatal("read", err)
			}
			if err = d.Update(ctx, probe); err != nil {
				t.Fatal("independent write", err)
			}
			expected := ""
			switch reason {
			case "cancel":
				stop()
			case "rebind":
				stale.Store(true)
				expected = "STALE_PLAN"
			case "pending":
				a.pending.Store(true)
				expected = "COMMIT_UNKNOWN"
			case "blocked":
				a.Block()
				expected = "OWNERSHIP_LOST"
			case "stopped":
				d.Stop()
				expected = "NOT_READY"
			}
			if reason != "cancel" {
				<-slots
			}
			err = <-done
			if reason == "cancel" {
				if !errors.Is(err, context.Canceled) {
					t.Fatal("writer did not cancel", err)
				}
				<-slots
			} else if expected != "" {
				if fault.Public(err).Code != expected {
					t.Fatal("wrong outcome", expected, err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if ran.Load() != (reason == "resume") || len(slots) != 1 || len(a.host.active)+len(a.host.queued)+len(d.budget.active)+len(d.budget.queued) != 0 {
				t.Fatal("unexpected execution or leaked permit")
			}
			if reason == "cancel" || reason == "resume" {
				if err = scoped.Update(ctx, probe); err != nil || len(slots) != 1 {
					t.Fatal("retry", err)
				}
			}
		})
	}
}

// A hot stream may fill the shared wait queue. Reads and other effects can
// use every ordinary execution slot without joining that stream.
func TestPublisherSaturation(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	db, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "busy.db"), "ordered", true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a := NewAdmission(db)
	d, err := a.Attach("primary", db)
	if err != nil {
		t.Fatal(err)
	}
	slots := make(chan struct{}, 2)
	for range cap(slots) {
		slots <- struct{}{}
	}
	stream := d.WithWriteLimit(slots)
	probe := func(c context.Context, tx storage.Tx) error {
		var one int
		return tx.QueryRow(c, "SELECT 1").Scan(&one)
	}
	const count = 32
	done := make(chan error, count)
	even, drop := context.WithCancel(ctx)
	defer drop()
	for i := range count {
		c := ctx
		if i%2 == 0 {
			c = even
		}
		go func() { done <- stream.Update(c, probe) }()
	}
	for len(d.budget.queued) != count && len(done) == 0 && ctx.Err() == nil {
		runtime.Gosched()
	}
	if len(d.budget.queued) != count || len(d.budget.active)+len(a.host.active)+len(a.host.queued) != 0 {
		t.Fatal("publication queue")
	}
	if err = stream.Update(ctx, probe); fault.Public(err).Code != "RESOURCE_EXHAUSTED" {
		t.Fatal("admitted above queue bound", err)
	}
	if err = stream.Read(ctx, probe); err != nil {
		t.Fatal("blocked independent read", err)
	}
	if err = d.Update(ctx, probe); err != nil {
		t.Fatal("blocked independent write", err)
	}
	var releases []func()
	for range 16 {
		release, e := d.budget.enter(ctx)
		if e != nil {
			t.Fatal("missing active budget", e)
		}
		releases = append(releases, release)
	}
	if err = d.Read(ctx, probe); fault.Public(err).Code != "RESOURCE_EXHAUSTED" {
		t.Fatal("independent admission bypassed full budget", err)
	}
	for _, release := range releases {
		release()
	}
	drop()
	for range count / 2 {
		if err = <-done; !errors.Is(err, context.Canceled) {
			t.Fatal("wrong cancellation", err)
		}
	}
	if len(d.budget.queued) != count/2 {
		t.Fatal("cancellation did not reclaim queue")
	}
	<-slots
	<-slots
	for range count / 2 {
		if err = <-done; err != nil {
			t.Fatal("did not recover", err)
		}
	}
	if len(d.budget.queued)+len(d.budget.active)+len(a.host.active)+len(a.host.queued)+len(slots) != 0 {
		t.Fatal("leaked permits")
	}
}
