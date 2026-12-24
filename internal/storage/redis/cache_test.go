//go:build fons_data

package redis

import (
	"context"
	"encoding/json"
	"math"
	"testing"

	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/testdb"
)

func must(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}
func code(t *testing.T, e error, want string) {
	t.Helper()
	if e == nil || fault.Public(e).Code != want {
		t.Fatalf("wanted %s got %v", want, e)
	}
}

func TestDelayedFillAndRebuild(t *testing.T) {
	s := testdb.StartRedis(t, "cache")
	ctx := t.Context()
	base := Entry{"business", core.Identity(), "record", 1, false, json.RawMessage(`{"text":"first"}`)}
	c, e := OpenCache(ctx, s.URL, base.Source, base.Generation)
	must(t, e)
	defer c.Close()
	old := base
	old.Revision = 2
	old.Payload = json.RawMessage(`{"text":"second"}`)
	deleted := base
	deleted.Revision = 3
	deleted.Deleted = true
	deleted.Payload = json.RawMessage("null")
	started, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		done <- c.Refresh(ctx, base, func(context.Context, string) (Entry, error) { close(started); <-release; return base, nil })
	}()
	select {
	case <-started:
	case err := <-done:
		t.Fatal("loader not called", err)
	}
	must(t, c.Refresh(ctx, deleted, func(context.Context, string) (Entry, error) { return deleted, nil }))
	close(release)
	must(t, <-done)
	must(t, c.Refresh(ctx, old, nil))
	v, ok, e := c.Get(ctx, base.Key)
	must(t, e)
	if !ok || !v.Deleted || v.Revision != 3 {
		t.Fatal("tombstone lost", v, ok)
	}
	bad := old
	bad.Revision = 3
	code(t, c.Refresh(ctx, bad, nil), "CONFLICT")
	bad.Generation = core.Identity()
	code(t, c.Refresh(ctx, bad, nil), "STALE_PLAN")
	must(t, c.c.Del(ctx, c.key).Err())
	loaded := 0
	must(t, c.Refresh(ctx, old, func(context.Context, string) (Entry, error) { loaded++; return deleted, nil }))
	v, ok, e = c.Get(ctx, base.Key)
	must(t, e)
	if loaded != 1 || !ok || !v.Deleted {
		t.Fatal("replayed stale payload on miss")
	}
	large := old
	large.Revision = math.MaxInt64
	must(t, c.Refresh(ctx, large, nil))
	old.Revision = math.MaxInt64 - 1
	must(t, c.Refresh(ctx, old, nil))
	v, ok, e = c.Get(ctx, base.Key)
	must(t, e)
	if !ok || v.Revision != math.MaxInt64 {
		t.Fatal("lossy Lua revision")
	}
	s.Kill()
	if _, _, e = c.Get(ctx, base.Key); e == nil {
		t.Fatal("cache outage unreported")
	}
	s.Start()
	must(t, c.Refresh(ctx, old, func(context.Context, string) (Entry, error) { return large, nil }))
	v, ok, e = c.Get(ctx, base.Key)
	must(t, e)
	if !ok || v.Revision != large.Revision {
		t.Fatal("rebuild")
	}
}

func TestUpdatePresent(t *testing.T) {
	s := testdb.StartRedis(t, "cache")
	ctx := t.Context()
	v := Entry{"business", core.Identity(), "doc", 1, false, json.RawMessage(`{"text":"one"}`)}
	c, err := OpenCache(ctx, s.URL, v.Source, v.Generation)
	must(t, err)
	defer c.Close()
	missing := func() {
		t.Helper()
		n, err := c.c.HLen(ctx, c.key).Result()
		must(t, err)
		if n != 0 {
			t.Fatal("cold update left a value or reservation", n)
		}
	}
	must(t, c.UpdatePresent(ctx, v))
	missing()
	next := v
	next.Revision, next.Payload = 2, json.RawMessage(`{"text":"two"}`)
	loaded := false
	must(t, c.Refresh(ctx, v, func(context.Context, string) (Entry, error) {
		loaded = true
		// Interleave an update after the reservation but before the old
		// authoritative read completes. The old token must stop working.
		must(t, c.UpdatePresent(ctx, next))
		missing()
		return v, nil
	}))
	if !loaded {
		t.Fatal("did not reserve the missing field")
	}
	missing()
	must(t, c.Refresh(ctx, v, func(context.Context, string) (Entry, error) { return next, nil }))
	deleted := next
	deleted.Revision, deleted.Deleted, deleted.Payload = 3, true, json.RawMessage("null")
	must(t, c.UpdatePresent(ctx, deleted))
	must(t, c.UpdatePresent(ctx, v))
	bad := next
	bad.Revision = 3
	code(t, c.UpdatePresent(ctx, bad), "CONFLICT")
	bad.Generation = core.Identity()
	code(t, c.UpdatePresent(ctx, bad), "STALE_PLAN")
	got, ok, err := c.Get(ctx, v.Key)
	must(t, err)
	if !ok || !got.Deleted || got.Revision != 3 {
		t.Fatal("lost deletion after delayed update", got)
	}
	// Expire the field synchronously. An old replay must not repopulate
	// an expired tombstone without re-reading the current authority.
	must(t, c.c.Do(ctx, "HPEXPIRE", c.key, 0, "FIELDS", 1, v.Key).Err())
	must(t, c.UpdatePresent(ctx, v))
	missing()
	must(t, c.Refresh(ctx, v, func(context.Context, string) (Entry, error) { return deleted, nil }))
	got, ok, err = c.Get(ctx, v.Key)
	must(t, err)
	if !ok || !got.Deleted || got.Revision != 3 {
		t.Fatal("lost deletion on refill after expiry", got)
	}
}
