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
	if bytes.Contains(p[:n], []byte("value:")) && w.hook.lost.CompareAndSwap(false, true) {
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
func TestInspectionBeforeTakeover(t *testing.T) {
	ctx := t.Context()
	s := testdb.StartRedis(t, "facts")
	own := owner()
	m := Maintenance{StorageID: core.Identity(), WritersStopped: true, Reconciled: true}
	f, e := OpenFacts(ctx, s.URL, own, m)
	must(t, e)
	defer f.Close()
	h := &wireHook{}
	// Replace the pool before injecting the fault so that the new connection
	// must be wrapped. Restart without a successful online receipt query.
	must(t, f.Close())
	f.c, e = client(s.URL, time.Second)
	must(t, e)
	f.c.AddHook(h)
	v := json.RawMessage(`{"tag":"verified"}`)
	_, e = f.Put(ctx, "lost", "doc", 0, v)
	code(t, e, "COMMIT_UNKNOWN")
	if !h.lost.Load() {
		t.Fatal("fault was not injected")
	}
	s.Kill()
	s.Start()
	writer, e := InspectWriter(ctx, s.URL, m.StorageID)
	must(t, e)
	if writer != f.Writer() {
		t.Fatal("writer changed before review")
	}
	own.OwnerTerm++
	own.HostEpoch = core.Identity()
	review := func() (Fact, error) { return InspectReceipt(ctx, s.URL, own, m.StorageID, writer, "lost") }
	recovered, e := review()
	must(t, e)
	if recovered.Revision != 1 || recovered.Key != "doc" || !bytes.Equal(recovered.Value, v) {
		t.Fatal(recovered)
	}
	got, e := InspectWriter(ctx, s.URL, m.StorageID)
	must(t, e)
	if got != writer {
		t.Fatal("read took ownership")
	}
	t.Logf("A09-06 dropped_reply=%t restart=true writer_unchanged=%t recovered_revision=%d", h.lost.Load(), got == writer, recovered.Revision)
	_, e = InspectReceipt(ctx, s.URL, own, m.StorageID, writer, "absent")
	code(t, e, "NOT_FOUND")
	_, e = InspectReceipt(ctx, s.URL, own, core.Identity(), writer, "lost")
	code(t, e, "OWNERSHIP_LOST")
	_, e = InspectReceipt(ctx, s.URL, own, m.StorageID, core.Identity(), "lost")
	code(t, e, "OWNERSHIP_LOST")
	foreign := own
	foreign.OwnerLineage = core.Identity()
	_, e = InspectReceipt(ctx, s.URL, foreign, m.StorageID, writer, "lost")
	code(t, e, "OWNERSHIP_LOST")
	foreign = own
	foreign.AppID = "other"
	_, e = InspectReceipt(ctx, s.URL, foreign, m.StorageID, writer, "lost")
	code(t, e, "OWNERSHIP_LOST")
	c, e := client(s.URL, time.Second)
	must(t, e)
	defer c.Close()
	must(t, c.Do(ctx, "HPEXPIRE", factKey, 60000, "FIELDS", 1, "r:lost").Err())
	_, e = review()
	code(t, e, "NOT_READY")
	must(t, c.Do(ctx, "HPERSIST", factKey, "FIELDS", 1, "r:lost").Err())
	raw, e := c.HGet(ctx, factKey, "r:lost").Bytes()
	must(t, e)
	corrupt := bytes.Replace(raw, []byte("verified"), []byte("altered"), 1)
	must(t, c.HSet(ctx, factKey, "r:lost", corrupt).Err())
	_, e = review()
	code(t, e, "NOT_READY")
	must(t, c.HSet(ctx, factKey, "r:lost", raw).Err())
	m.PreviousWriter = writer
	next, e := OpenFacts(ctx, s.URL, own, m)
	must(t, e)
	defer next.Close()
	_, e = review()
	code(t, e, "OWNERSHIP_LOST")
	must(t, c.HSet(ctx, factKey, "r:lost", corrupt).Err())
	_, e = next.Receipt(ctx, "lost")
	code(t, e, "NOT_READY")
	_, e = next.Put(ctx, "lost", "doc", 0, v)
	code(t, e, "COMMIT_UNKNOWN")
	_, e = next.Put(ctx, "another", "doc", 1, v)
	code(t, e, "COMMIT_UNKNOWN")
	must(t, c.HSet(ctx, factKey, "r:lost", raw).Err())
	again, e := next.Put(ctx, "lost", "doc", 0, v)
	must(t, e)
	if again.Revision != 1 {
		t.Fatal("repeated write")
	}
	_, e = next.Put(ctx, "another", "doc", 1, v)
	must(t, e)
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
