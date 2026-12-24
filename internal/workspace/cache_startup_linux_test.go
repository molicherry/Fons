//go:build fons_data

package workspace

import (
	"net"
	"path/filepath"
	"testing"
	"time"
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
