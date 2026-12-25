//go:build fons_data

package workspace

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	driver "github.com/redis/go-redis/v9"

	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/testdb"
)

// A missing entry, a caller's deadline and a failure from a retired
// client must leave the live generation immediately available.
func TestCacheProbeScope(t *testing.T) {
	t.Setenv("FONS_SOURCE_RECORDS", testdb.Postgres(t))
	cache := testdb.StartRedis(t, "cache")
	t.Setenv("FONS_CACHE", cache.URL)
	dir := t.TempDir()
	cfg, err := Init(t.Context(), dir, Config{App: "studio", Driver: "sqlite", Sources: true, Cache: true})
	if err != nil {
		t.Fatal(err)
	}
	o, _ := start(t, dir, cfg)
	o.call("source.register", args{"source_id": "records", "connection_ref": "FONS_SOURCE_RECORDS", "operation_id": "register"})
	r := &o.h.data.redis
	ctx := t.Context()
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	expired, done := context.WithDeadline(ctx, time.Now().Add(-time.Second))
	defer done()
	if err := o.h.active(ctx, func(_ context.Context, d *core.Domain, _ int64) error {
		for _, closed := range []context.Context{canceled, expired} {
			if o.h.cache(closed, d, true) != nil || !r.retry.IsZero() {
				t.Fatal("canceled open delayed other readers")
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	read := args{"record_id": "absent"}
	if got := o.call("cache.get", read); got["cached"] != false || got["data"].(args)["revision"] != "0" || r.cache == nil || !r.retry.IsZero() {
		t.Fatal("ordinary miss delayed other readers")
	}
	old := r.cache
	generation := r.generation
	r.delayDisplay(canceled, old, context.DeadlineExceeded)
	r.delayDisplay(expired, old, context.DeadlineExceeded)
	r.delayDisplay(ctx, old, context.Canceled)
	r.delayDisplay(ctx, old, fault.New("CONFLICT", "cache.value"))
	if !r.retry.IsZero() {
		t.Fatal("local error blocked the pool")
	}
	r.delayDisplay(ctx, old, context.DeadlineExceeded)
	if r.retry.IsZero() {
		t.Fatal("cache timeout did not defer display")
	}
	o.bind(records.Owner, records.ID, "records", "1")
	if got := o.call("cache.get", read); got["cached"] != false || got["data"].(args)["revision"] != "0" || r.cache == nil || r.cache == old || r.generation == generation || !r.retry.IsZero() {
		t.Fatal("retry state survived a rebind")
	}
	r.delayDisplay(ctx, old, fault.New("DEPENDENCY_BLOCKED", "redis.connection"))
	if !r.retry.IsZero() {
		t.Fatal("retired client delayed new display")
	}
}

func TestCacheOpening(t *testing.T) {
	o, healthy := cacheFixture(t, "sqlite")
	// Hold the first display request in the Redis handshake. The writer
	// must return while the display still owns the connection attempt.
	address := &net.UnixAddr{Name: filepath.Join(t.TempDir(), "slow.sock"), Net: "unix"}
	l, err := net.ListenUnix("unix", address)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if err = l.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FONS_CACHE", "unix://"+address.Name)
	cmd := args{"operation_id": o.newOp(), "input": args{"record_id": "hot", "expected_revision": "0", "text": "durable"}}
	read := args{"record_id": "hot"}
	done := make(chan error, 1)
	go func() {
		_, err := o.h.display(t.Context(), encoded(read))
		done <- err
	}()
	conn, err := l.AcceptUnix()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if v := o.call("record.put", cmd); v["value"].(args)["text"] != "DURABLE" {
		t.Fatal(v)
	}
	r := &o.h.data.redis
	r.mu.Lock()
	opening := r.opening
	r.mu.Unlock()
	if !opening {
		t.Fatal("command waited for the optional connection")
	}
	if err = conn.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case err = <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("display failed to fall back to SQL")
	}
	t.Setenv("FONS_CACHE", healthy.URL)
	if got := o.wait("cache.get", read, "cached", true); got["data"].(args)["text"] != "DURABLE" {
		t.Fatal("cache did not open after the retry interval", got)
	}
}

// Keep the first network handshake outside assertions about an already
// available cache. TestCacheOpening covers the concurrent handshake itself.
func readyCache(t *testing.T, db string) (operator, *testdb.Redis) {
	t.Helper()
	o, service := cacheFixture(t, db)
	v := o.call("cache.get", args{"record_id": "absent"})
	if v["cached"] != false || v["data"].(args)["revision"] != "0" || o.h.data.redis.cache == nil {
		t.Fatal("cache did not open for a cold display", v)
	}
	return o, service
}

// Use a real committed receipt under its binding lease, with no command
// deadline. This tests the projection policy, not the time taken by SQL.
func (o operator) projectReceipt(op args, fill bool) {
	o.t.Helper()
	result := o.call("record.result", args{"operation_id": op["operation_id"]})
	if err := o.h.active(o.t.Context(), func(c context.Context, d *core.Domain, _ int64) error {
		cache := o.h.cache(c, d, false)
		if cache == nil {
			o.t.Fatal("missing cache")
		}
		o.h.refreshProjection(c, d, cache, encoded(result["value"]), fill)
		return c.Err()
	}); err != nil {
		o.t.Fatal(err)
	}
}

func TestDisplayWarmup(t *testing.T) {
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			o, _ := readyCache(t, driver)
			check := func(id string, want int64) {
				t.Helper()
				// Inspect the adapter directly so assertions do not grant
				// additional speculative work to the next command.
				cache := o.h.data.redis.cache
				if cache == nil {
					t.Fatal("missing cache")
				}
				entry, hit, err := cache.Get(t.Context(), recordKey(id))
				if err != nil || hit != (want != 0) || entry.Revision != want {
					t.Fatal("unexpected cached revision", id, hit, entry.Revision, err)
				}
			}
			began := time.Now()
			o.expectWarmup(began, o.save("first", "0", "one"))
			check("first", 1)
			o.save("other", "0", "two")
			check("other", 0)
			o.save("first", "1", "latest")
			check("first", 2)
			for _, hit := range []bool{false, true, true} {
				v := o.call("cache.get", args{"record_id": "other"})
				if v["cached"] != hit || v["data"].(args)["text"] != "TWO" {
					t.Fatal(v)
				}
			}
			check("other", 1)
			began = time.Now()
			o.expectWarmup(began, o.save("next", "0", "three"))
			o.save("last", "0", "four")
			check("next", 1)
			check("last", 0)
			o.save("next", "1", "fresh")
			check("next", 2)
		})
	}
}

func TestFirstProjection(t *testing.T) {
	for _, db := range []string{"sqlite", "postgres"} {
		t.Run(db, func(t *testing.T) {
			o, service := readyCache(t, db)
			opts, err := driver.ParseURL(service.URL)
			if err != nil {
				t.Fatal(err)
			}
			client := driver.NewClient(opts)
			defer client.Close()
			// Count real Redis scripts on the private fixture. INFO does
			// not itself read the projection or consume a warm-up.
			calls := func() int {
				t.Helper()
				stats, err := client.Info(t.Context(), "commandstats").Result()
				if err != nil {
					t.Fatal(err)
				}
				_, line, ok := strings.Cut(stats, "cmdstat_eval:calls=")
				if !ok {
					return 0
				}
				var n int
				if _, err := fmt.Sscanf(line, "%d,", &n); err != nil {
					t.Fatal(err)
				}
				return n
			}
			check := func(before, want int) {
				t.Helper()
				if n := calls() - before; n != want {
					t.Fatalf("Redis calls %d, want %d", n, want)
				}
			}
			// Measure the actual scripts on completed projections separately
			// from the optional 25 ms post-commit deadline. A client deadline
			// may expire after reserving a key but before its SQL reread.
			o.save("seed", "0", "start")
			if !o.h.data.redis.prefetched.Load() {
				t.Fatal("first write did not consume warm-up")
			}
			before := calls()
			hot := o.save("hot", "0", "one")
			o.save("cold", "0", "one")
			check(before, 0) // Both first revisions and both replays.
			o.projectReceipt(hot, true)
			check(before, 2) // Reservation and authoritative refill.
			update := o.save("hot", "1", "two")
			before = calls()
			o.projectReceipt(update, false)
			o.projectReceipt(update, false)
			check(before, 2) // Two projections of the same hot receipt.
			before = calls()
			if v := o.call("record.put", hot); v["value"].(args)["revision"] != "1" {
				t.Fatal(v)
			}
			check(before, 0)
			v := o.call("cache.get", args{"record_id": "hot"})
			if v["cached"] != true || v["data"].(args)["revision"] != "2" {
				t.Fatal(v)
			}
			before = calls()
			func() {
				other := operationKey{1}
				if err := o.h.locks.acquire(t.Context(), other); err != nil {
					t.Fatal(err)
				}
				defer o.h.locks.release(other)
				o.save("busy", "0", "one")
			}()
			check(before, 0)
			if o.h.data.redis.prefetched.Load() {
				t.Fatal("busy command consumed the next warm-up")
			}
			o.save("after", "0", "one")
			if !o.h.data.redis.prefetched.Load() {
				t.Fatal("next unopposed command missed its warm-up")
			}
			before = calls()
			o.save("following", "0", "one")
			check(before, 0)
			before = calls()
			for _, hit := range []bool{false, true} {
				v := o.call("cache.get", args{"record_id": "busy"})
				if v["cached"] != hit || v["data"].(args)["revision"] != "1" {
					t.Fatal(v)
				}
			}
			check(before, 4) // miss, reserve, refill and hit
		})
	}
}

func TestInterruptedProjection(t *testing.T) {
	for _, db := range []string{"sqlite", "postgres"} {
		t.Run(db, func(t *testing.T) {
			o, service := readyCache(t, db)
			// Keep the key cold through both commits. Use the earlier
			// receipt to prove that a retry must read the current value.
			var original args
			func() {
				other := operationKey{1}
				if err := o.h.locks.acquire(t.Context(), other); err != nil {
					t.Fatal(err)
				}
				defer o.h.locks.release(other)
				original = o.save("cold", "0", "first")
				o.save("cold", "1", "current")
			}()
			op := args{"operation_id": original["operation_id"]}
			result := o.call("record.result", op)
			if result["value"].(args)["revision"] != "1" {
				t.Fatal(result)
			}
			opts, err := driver.ParseURL(service.URL)
			if err != nil {
				t.Fatal(err)
			}
			client := driver.NewClient(opts)
			defer client.Close()
			err = o.h.active(t.Context(), func(c context.Context, d *core.Domain, _ int64) error {
				cache := o.h.cache(c, d, false)
				if cache == nil {
					t.Fatal("cache unavailable")
				}
				// The lease check runs inside the SQL loader, after Redis
				// confirmed the reservation and before a second script.
				load, cancel := context.WithCancel(c)
				defer cancel()
				interrupted := d.Lease(func() error {
					cancel()
					return load.Err()
				})
				o.h.refreshProjection(load, interrupted, cache, encoded(result["value"]), true)
				if load.Err() != context.Canceled {
					t.Fatal("did not interrupt the reserved load")
				}
				key := "fons:cache:v1:" + d.ID() + ":" + d.Generation()
				raw, err := client.HGet(c, key, recordKey("cold")).Result()
				if err != nil || !strings.HasPrefix(raw, "!") {
					t.Fatal("missing pending reservation", err)
				}
				if _, hit, err := cache.Get(c, recordKey("cold")); err != nil || hit {
					t.Fatal("reservation was visible", hit, err)
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if v := o.expectRebuild("cold"); v["revision"] != "2" || v["text"] != "CURRENT" {
				t.Fatal(v)
			}
			if v := o.call("record.result", op); !bytes.Equal(encoded(v), encoded(result)) {
				t.Fatal("changed receipt")
			}
		})
	}
}
