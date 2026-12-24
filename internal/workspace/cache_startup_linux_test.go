//go:build fons_data

package workspace

import (
	"fmt"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	driver "github.com/redis/go-redis/v9"
)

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

func TestDisplayWarmup(t *testing.T) {
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			o, _ := cacheFixture(t, driver)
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
			o.save("first", "0", "one")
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
			o.save("next", "0", "three")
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
			o, service := cacheFixture(t, db)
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
			start := calls()
			hot := o.save("hot", "0", "one")
			check(start, 2) // reserve, refill. save also replays the receipt.
			before := calls()
			o.save("cold", "0", "one")
			check(before, 0)
			o.save("hot", "1", "two")
			check(before, 2)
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
			o.save("after", "0", "one")
			check(before, 2)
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
