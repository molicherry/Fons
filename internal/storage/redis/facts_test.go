//go:build fons_data

package redis

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"

	driver "github.com/redis/go-redis/v9"

	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/testdb"
)

type wireHook struct{ lost atomic.Bool }
type wire struct {
	net.Conn
	hook *wireHook
}

func (w wire) Read(p []byte) (int, error) {
	n, e := w.Conn.Read(p)
	if bytes.Contains(p[:n], []byte("value:{")) && w.hook.lost.CompareAndSwap(false, true) {
		w.Close()
		return 0, io.EOF
	}
	return n, e
}
func (h *wireHook) DialHook(next driver.DialHook) driver.DialHook {
	return func(c context.Context, network, addr string) (net.Conn, error) {
		conn, e := next(c, network, addr)
		if e != nil {
			return nil, e
		}
		return wire{conn, h}, nil
	}
}
func (*wireHook) ProcessHook(next driver.ProcessHook) driver.ProcessHook { return next }
func (*wireHook) ProcessPipelineHook(next driver.ProcessPipelineHook) driver.ProcessPipelineHook {
	return next
}

func owner() storage.Ownership {
	return storage.Ownership{AppID: "demo", StorageIdentity: core.Identity(), OwnerLineage: core.Identity(), OwnerTerm: 1, HostEpoch: core.Identity()}
}
func TestFactsLostReplyAndRestart(t *testing.T) {
	ctx := t.Context()
	s := testdb.StartRedis(t, "facts")
	own := owner()
	m := Maintenance{StorageID: core.Identity(), WritersStopped: true, Reconciled: true}
	f, e := OpenFacts(ctx, s.URL, own, m)
	must(t, e)
	must(t, f.Close())
	f.c, e = client(s.URL, time.Second)
	must(t, e)
	defer f.Close()
	hook := &wireHook{}
	f.c.AddHook(hook)
	value := json.RawMessage(`{"amount":11}`)
	_, e = f.Put(ctx, "op-1", "A", 0, value)
	code(t, e, "COMMIT_UNKNOWN")
	if !hook.lost.Load() {
		t.Fatal("server reply not lost")
	}
	_, e = f.Put(ctx, "op-2", "B", 0, value)
	code(t, e, "COMMIT_UNKNOWN")
	first, e := f.Receipt(ctx, "op-1")
	must(t, e)
	if first.Revision != 1 || !bytes.Equal(first.Value, value) {
		t.Fatal(first)
	}
	again, e := f.Put(ctx, "op-1", "A", 0, value)
	must(t, e)
	if again.Revision != 1 {
		t.Fatal("double write")
	}
	_, e = f.Put(ctx, "op-1", "A", 0, json.RawMessage(`{}`))
	code(t, e, "CONFLICT")
	_, e = f.Put(ctx, "op-2", "A", 0, value)
	code(t, e, "CONFLICT")
	s.Kill()
	s.Start()
	_, e = f.Put(ctx, "op-2", "A", 1, value)
	code(t, e, "OWNERSHIP_LOST")
	_, e = OpenFacts(ctx, s.URL, own, m)
	code(t, e, "NOT_READY")
	m.PreviousWriter = f.Writer()
	own.OwnerTerm++
	own.HostEpoch = core.Identity()
	next, e := OpenFacts(ctx, s.URL, own, m)
	must(t, e)
	defer next.Close()
	record, e := next.Get(ctx, "A")
	must(t, e)
	if record.Revision != 1 || !bytes.Equal(record.Value, value) {
		t.Fatal("fact lost after process crash", record)
	}
	receipt, e := next.Receipt(ctx, "op-1")
	must(t, e)
	if receipt.Revision != record.Revision {
		t.Fatal("receipt drift")
	}
	if got, e := next.Put(ctx, "op-2", "A", 1, value); e != nil || got.Revision != 2 {
		t.Fatal(got, e)
	}
	m.PreviousWriter = next.Writer()
	old := own
	old.OwnerTerm = 1
	_, e = OpenFacts(ctx, s.URL, old, m)
	code(t, e, "NOT_READY")
	_, e = OpenFacts(ctx, s.URL, owner(), m)
	code(t, e, "NOT_READY")
	replacement, e := OpenFacts(ctx, s.URL, own, m)
	must(t, e)
	defer replacement.Close()
	_, e = next.Put(ctx, "op-3", "A", 2, value)
	code(t, e, "OWNERSHIP_LOST")
}
func TestNoEvictionNoTTL(t *testing.T) {
	s := testdb.StartRedis(t, "facts")
	cache := testdb.StartRedis(t, "cache")
	ctx := t.Context()
	m := Maintenance{StorageID: core.Identity(), WritersStopped: true, Reconciled: true}
	own := owner()
	_, e := OpenFacts(ctx, cache.URL, own, m)
	code(t, e, "NOT_READY")
	_, e = OpenCache(ctx, s.URL, "cache", core.Identity())
	code(t, e, "NOT_READY")
	bad := m
	bad.Reconciled = false
	_, e = OpenFacts(ctx, s.URL, own, bad)
	code(t, e, "NOT_READY")
	f, e := OpenFacts(ctx, s.URL, own, m)
	must(t, e)
	defer f.Close()
	v := json.RawMessage(`{"units":3}`)
	_, e = f.Put(ctx, "first", "A", 0, v)
	must(t, e)
	must(t, f.c.ConfigSet(ctx, "maxmemory", "1").Err())
	_, e = f.Put(ctx, "second", "B", 0, v)
	code(t, e, "RESOURCE_EXHAUSTED")
	must(t, f.c.ConfigSet(ctx, "maxmemory", "32mb").Err())
	a, e := f.Get(ctx, "A")
	must(t, e)
	if a.Revision != 1 {
		t.Fatal(a)
	}
	_, e = f.Receipt(ctx, "second")
	code(t, e, "NOT_FOUND")
	must(t, f.c.ConfigSet(ctx, "maxmemory-policy", "allkeys-lru").Err())
	_, e = f.Put(ctx, "bad", "A", 1, v)
	code(t, e, "NOT_READY")
	must(t, f.c.ConfigSet(ctx, "maxmemory-policy", "noeviction").Err())
	must(t, f.c.PExpire(ctx, factKey, time.Hour).Err())
	_, e = f.Get(ctx, "A")
	code(t, e, "NOT_READY")
	must(t, f.c.Persist(ctx, factKey).Err())
	must(t, f.c.Do(ctx, "HPEXPIRE", factKey, 100, "FIELDS", 1, "o:A").Err())
	_, e = f.Get(ctx, "A")
	code(t, e, "NOT_READY")
	time.Sleep(130 * time.Millisecond)
	_, e = f.c.HGet(ctx, factKey, "o:A").Result()
	if e != driver.Nil {
		t.Fatal(e)
	}
	_, e = f.Put(ctx, "third", "B", 0, v)
	if e == nil || fault.Public(e).Reason != "facts.damaged" {
		t.Fatal("field expiration not detected", e)
	}
}
