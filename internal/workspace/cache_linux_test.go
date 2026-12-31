//go:build fons_data

package workspace

import (
	"bufio"
	"bytes"
	"io"
	"net"
	"path/filepath"
	"testing"
	"time"

	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/testdb"
)

func cacheFixture(t *testing.T, driver string) (operator, *testdb.Redis) {
	t.Helper()
	if driver == "postgres" {
		t.Setenv("FONS_PRIMARY", testdb.Postgres(t))
	}
	cache := testdb.StartRedis(t, "cache")
	t.Setenv("FONS_CACHE", cache.URL)
	dir := t.TempDir()
	cfg, err := Init(t.Context(), dir, Config{App: "test", Driver: driver, Cache: true})
	if err != nil {
		t.Fatal(err)
	}
	o, _ := start(t, dir, cfg)
	return o, cache
}

func TestConcurrentProjection(t *testing.T) {
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			o, _ := readyCache(t, driver)
			display := func(id, rev, text string, hit bool) {
				t.Helper()
				v := o.call("cache.get", args{"record_id": id})
				if data := v["data"].(args); v["cached"] != hit || data["revision"] != rev || data["text"] != text {
					t.Fatal(v)
				}
			}
			began := time.Now()
			o.expectWarmup(began, o.save("hot", "0", "one"))
			display("hot", "1", "ONE", true)
			var receipt args
			func() {
				// Hold an unrelated guard through the commits, including
				// replays, without depending on scheduler interleavings.
				other := operationKey{1}
				if err := o.h.locks.acquire(t.Context(), other); err != nil {
					t.Fatal(err)
				}
				defer o.h.locks.release(other)
				o.save("hot", "1", "two")
				display("hot", "2", "TWO", true)
				o.save("cold", "0", "one")
				o.save("cold", "1", "two")
				display("cold", "2", "TWO", false)
				display("cold", "2", "TWO", true)
				receipt = o.save("replay", "0", "one")
				o.save("replay", "1", "two")
			}()
			began = time.Now()
			if v := o.call("record.put", receipt); v["value"].(args)["revision"] != "1" {
				t.Fatal("replay did not return the original receipt", v)
			}
			o.expectWarmup(began, receipt)
			display("replay", "2", "TWO", true)
		})
	}
}

func pauseCache(t *testing.T, cache *testdb.Redis) func() {
	t.Helper()
	c, err := net.DialTimeout("unix", filepath.Join(cache.Dir, "socket"), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	if err = c.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(c)
	control := func(command string) {
		t.Helper()
		if _, err := io.WriteString(c, command+"\r\n"); err != nil {
			t.Fatal(err)
		}
		if line, err := reader.ReadString('\n'); err != nil || line != "+OK\r\n" {
			t.Fatal(command, line, err)
		}
	}
	control("CLIENT PAUSE 2000 ALL")
	return func() { control("CLIENT UNPAUSE") }
}

func TestDisplayFallback(t *testing.T) {
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			o, service := readyCache(t, driver)
			o.expectWarmup(time.Now(), o.save("hot", "0", "first"))
			read := args{"record_id": "hot"}
			if o.call("cache.get", read)["cached"] != true {
				t.Fatal("missing initial projection")
			}
			r := &o.h.data.redis
			nextRead := func() time.Time {
				r.mu.Lock()
				defer r.mu.Unlock()
				return r.retry
			}
			unpause := pauseCache(t, service)
			fallback := func(want string) time.Duration {
				t.Helper()
				start := time.Now()
				got := o.call("cache.get", read)
				if got["cached"] != false || got["data"].(args)["text"] != want || got["max_age_ms"] != "0" {
					t.Fatal("expected authoritative SQL result")
				}
				return time.Since(start)
			}
			first := fallback("FIRST")
			retry := nextRead()
			// Confirm the fixed deadline did not slide on each display.
			var later [3]int64
			for i := range later {
				later[i] = fallback("FIRST").Microseconds()
			}
			backoff := time.Now().Before(retry) && nextRead() == retry
			op := o.save("hot", "1", "second")
			fallback("SECOND")
			// Only display lookups are delayed. Check the ordinary update
			// path can still obtain the client while the pause is active.
			o.projectReceipt(op, false)
			began := time.Now()
			unpause()
			t.Logf("A09 display driver=%s first_us=%d later_us=%v backoff=%t control_us=%d", driver, first.Microseconds(), later, backoff, time.Since(began).Microseconds())
			if !backoff {
				t.Fatal("display kept waiting for unavailable cache")
			}
			// Reapply the confirmed revision after connectivity returns.
			o.projectReceipt(op, false)
			v, ok, err := r.cache.Get(t.Context(), recordKey("hot"))
			if err != nil || !ok || v.Revision != 2 {
				t.Fatal("lost conditional update", err)
			}
			got := o.wait("cache.get", read, "cached", true)
			if got["data"].(args)["text"] != "SECOND" {
				t.Fatal("stale cache on recovery")
			}
		})
	}
}

// A timeout can discard the connection. Unlike a display read, Get
// cannot fall back to SQL or refill a miss. The paused update may
// or may not have reached Redis. Retry only a failed connection probe.
func checkPausedProjection(t *testing.T, o operator) {
	t.Helper()
	for probe := range 2 {
		entry, hit, err := o.h.data.redis.cache.Get(t.Context(), recordKey("hot"))
		if err != nil {
			code := fault.Public(err).Code
			if probe == 0 && t.Context().Err() == nil && (code == "DEPENDENCY_BLOCKED" || code == "DEADLINE_EXCEEDED") {
				t.Log("first cache connection unavailable after pause", code)
				continue
			}
			t.Fatal("cache connection did not recover", err)
		}
		var item projection
		want, valid := map[int64]string{1: "FIRST", 2: "SECOND"}[entry.Revision]
		if !hit || entry.Deleted || !valid || decode(entry.Payload, &item) != nil ||
			item.ID != "hot" || item.Revision != entry.Revision || item.Text != want {
			t.Fatal("unexpected hot entry after pause", entry.Revision, hit, item)
		}
		return
	}
}

func TestPausedRedisCommit(t *testing.T) {
	o, cache := readyCache(t, "sqlite")
	o.expectWarmup(time.Now(), o.save("hot", "0", "first"))
	if got := o.call("cache.get", args{"record_id": "hot"}); got["cached"] != true || got["data"].(args)["revision"] != "1" {
		t.Fatal("cache not ready", got)
	}
	cmd := args{"operation_id": o.newOp(), "input": args{"record_id": "hot", "expected_revision": "1", "text": "second"}}
	// Use the private test service only. Keep the pause well beyond the
	// normal cache timeout. Start the clock after the server acknowledges.
	unpause := pauseCache(t, cache)
	started := time.Now()
	v := o.call("record.put", cmd)
	elapsed := time.Since(started)
	unpause()
	if elapsed >= 150*time.Millisecond || v["value"].(args)["revision"] != "2" {
		t.Fatal("optional cache delayed the durable write", elapsed, v)
	}
	checkPausedProjection(t, o)
	receipt := o.call("record.result", args{"operation_id": cmd["operation_id"]})
	if receipt["value"].(args)["text"] != "SECOND" || !bytes.Equal(encoded(v), encoded(receipt)) {
		t.Fatal("missing or changed receipt", receipt)
	}
	if replay := o.call("record.put", cmd); !bytes.Equal(encoded(replay), encoded(receipt)) {
		t.Fatal("replay changed receipt", replay)
	}
	current := o.call("record.get", args{"record_id": "hot"})
	if current["revision"] != "2" || current["text"] != "SECOND" {
		t.Fatal("duplicate or changed effect", current)
	}
	if got := o.call("cache.get", args{"record_id": "hot"}); got["cached"] != true || !bytes.Equal(encoded(got["data"]), encoded(current)) {
		t.Fatal("cache did not recover", got)
	}
	t.Logf("A09-05 pause_ms=2000 committed_us=%d budget_ms=%d revision=2", elapsed.Microseconds(), cacheWriteBudget.Milliseconds())
}
