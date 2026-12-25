//go:build fons_data

package workspace

import (
	"bufio"
	"io"
	"net"
	"path/filepath"
	"testing"
	"time"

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

func TestPausedRedisCommit(t *testing.T) {
	o, cache := readyCache(t, "sqlite")
	o.expectWarmup(time.Now(), o.save("hot", "0", "first"))
	if got := o.call("cache.get", args{"record_id": "hot"}); got["cached"] != true || got["data"].(args)["revision"] != "1" {
		t.Fatal("cache not ready", got)
	}
	cmd := args{"operation_id": o.newOp(), "input": args{"record_id": "hot", "expected_revision": "1", "text": "second"}}
	// Use the private test service only. Keep the pause well beyond the
	// normal cache timeout. Start the clock after the server acknowledges.
	c, err := net.DialTimeout("unix", filepath.Join(cache.Dir, "socket"), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err = c.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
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
	started := time.Now()
	v := o.call("record.put", cmd)
	elapsed := time.Since(started)
	control("CLIENT UNPAUSE")
	if elapsed >= 150*time.Millisecond || v["value"].(args)["revision"] != "2" {
		t.Fatal("optional cache delayed the durable write", elapsed, v)
	}
	if got := o.call("record.result", args{"operation_id": cmd["operation_id"]}); got["value"].(args)["text"] != "SECOND" {
		t.Fatal("missing receipt", got)
	}
	o.call("record.put", cmd)
	if got := o.call("record.get", args{"record_id": "hot"}); got["revision"] != "2" {
		t.Fatal("duplicate effect", got)
	}
	if got := o.call("cache.get", args{"record_id": "hot"}); got["cached"] != true || got["data"].(args)["revision"] != "2" {
		t.Fatal("cache did not recover", got)
	}
	t.Logf("A09-05 pause_ms=2000 committed_us=%d budget_ms=%d revision=2", elapsed.Microseconds(), cacheWriteBudget.Milliseconds())
}
