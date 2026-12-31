//go:build fons_data

package redis

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/testdb"
)

// Redirect only the next private socket connection. Keep the original
// client alive so a one-time check at OpenCache cannot pass this test.
func TestCacheReconnect(t *testing.T) {
	for _, mode := range []string{"restart", "grow"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			good := testdb.StartRedis(t, "cache")
			facts := testdb.StartRedis(t, "facts")
			link := filepath.Join(t.TempDir(), "cache")
			point := func(s *testdb.Redis) {
				t.Helper()
				next := link + ".next"
				must(t, os.Symlink(filepath.Join(s.Dir, "socket"), next))
				must(t, os.Rename(next, link))
			}
			point(good)
			item := Entry{"business", core.Identity(), "one", 1, false, json.RawMessage(`{"n":1}`)}
			c, e := OpenCache(ctx, "unix://"+link, item.Source, item.Generation)
			must(t, e)
			defer c.Close()
			if mode == "grow" {
				// Pin the first physical connection while the pool opens another.
				live := c.c.Conn()
				defer live.Close()
				must(t, live.Ping(ctx).Err())
			} else {
				good.Kill()
				if _, _, e := c.Get(ctx, item.Key); e == nil {
					t.Fatal("expected unavailable endpoint")
				}
			}
			point(facts)
			_, found, getErr := c.Get(ctx, item.Key)
			loaded := 0
			load := func(context.Context, string) (Entry, error) { loaded++; return item, nil }
			writeErr := c.Refresh(ctx, item, load)
			inspector, e := client(facts.URL, time.Second)
			must(t, e)
			defer inspector.Close()
			size, e := inspector.DBSize(ctx).Result()
			must(t, e)
			t.Logf("A09 cache link=%s read_blocked=%t write_blocked=%t loads=%d fact_keys=%d", mode, getErr != nil, writeErr != nil, loaded, size)
			if getErr == nil || found || writeErr == nil || loaded != 0 || size != 0 {
				t.Fatal("wrong server accepted as a cache")
			}
			if mode == "restart" {
				good.Start()
			}
			point(good)
			must(t, c.Refresh(ctx, item, load))
			got, ok, e := c.Get(ctx, item.Key)
			must(t, e)
			if !ok || got.Revision != 1 || loaded != 1 {
				t.Fatal("reconnected cache did not rebuild")
			}
		})
	}
}

// Existing cache installations need no extra command privilege for
// connecting. Restrict only a new disposable fixture after it is ready.
func TestCacheAccess(t *testing.T) {
	ctx := t.Context()
	service := testdb.StartRedis(t, "cache")
	admin, e := client(service.URL, time.Second)
	must(t, e)
	defer admin.Close()
	must(t, admin.Do(ctx, "ACL", "SETUSER", "default", "-ping").Err())
	if err := admin.Ping(ctx).Err(); err == nil || !strings.HasPrefix(err.Error(), "NOPERM ") {
		t.Fatal("PING restriction missing")
	}
	item := Entry{"business", core.Identity(), "one", 1, false, json.RawMessage(`{"n":1}`)}
	c, e := OpenCache(ctx, service.URL, item.Source, item.Generation)
	must(t, e)
	defer c.Close()
	must(t, c.Refresh(ctx, item, func(context.Context, string) (Entry, error) { return item, nil }))
	v, ok, e := c.Get(ctx, item.Key)
	must(t, e)
	if !ok || v.Revision != 1 {
		t.Fatal("restricted cache could not serve its projection")
	}
}

// A pipeline may return some valid replies even when another command
// failed. Change one precondition at a time on disposable caches.
func TestCacheConnectionChecks(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		change       []any
	}{
		{"server", "redis.connection", []any{"ACL", "SETUSER", "default", "-info"}},
		{"policy", "redis.maxmemory-policy", []any{"CONFIG", "SET", "maxmemory-policy", "noeviction"}},
		{"aof", "redis.appendonly", []any{"CONFIG", "SET", "appendonly", "yes"}},
		{"memory", "cache.memory", []any{"CONFIG", "SET", "maxmemory", "0"}},
		{"facts", "cache.fact-dataset", []any{"SET", factKey, "reserved"}},
		{"denied", "redis.maxmemory-policy", []any{"ACL", "SETUSER", "default", "-config|get"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			service := testdb.StartRedis(t, "cache")
			admin, err := client(service.URL, time.Second)
			must(t, err)
			defer admin.Close()
			conn := admin.Conn()
			defer conn.Close()
			must(t, checkCache(ctx, conn))
			must(t, conn.Do(ctx, tc.change...).Err())
			err = checkCache(ctx, conn)
			if err == nil || fault.Public(err).Reason != tc.reason {
				t.Fatalf("expected %s, got %v", tc.reason, err)
			}
			if c, err := OpenCache(ctx, service.URL, "business", core.Identity()); err == nil {
				_ = c.Close()
				t.Fatal("new connection accepted invalid cache")
			}
		})
	}
}
