//go:build fons_recovery && fons_data && fons_web && (linux || windows)

package redis

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/testdb"
)

func TestRedisMaintenance(t *testing.T) {
	ctx := t.Context()
	from, to := testdb.StartRedis(t, "facts"), testdb.StartRedis(t, "facts")
	original, next := owner(), owner()
	m := Maintenance{StorageID: core.Identity(), WritersStopped: true, Reconciled: true}
	f, e := OpenFacts(ctx, from.URL, original, m)
	must(t, e)
	before := f.Writer()
	for i, id := range []string{"one", "two"} {
		_, e = f.Put(ctx, id, "item", int64(i), json.RawMessage(`{"n":11}`))
		must(t, e)
	}
	if _, e = CaptureFacts(ctx, from.URL, original, m.StorageID); e == nil {
		t.Fatal("live writer")
	}
	must(t, f.Close())
	image, e := CaptureFacts(ctx, from.URL, original, m.StorageID)
	must(t, e)
	if image.Receipts != 2 || image.Objects != 1 {
		t.Fatal("fact totals")
	}
	if _, e = EmptyFacts(ctx, from.URL, image.Service); e == nil {
		t.Fatal("existing facts")
	}
	if _, err := EmptyFacts(ctx, to.URL, "8.0.99"); err == nil {
		t.Fatal("version mismatch")
	}
	run, e := EmptyFacts(ctx, to.URL, image.Service)
	must(t, e)
	to.Kill()
	to.Start()
	if _, e = RestoreFacts(ctx, to.URL, run, m.StorageID, original, next, image.Data); e == nil {
		t.Fatal("restarted target")
	}
	run, e = EmptyFacts(ctx, to.URL, image.Service)
	must(t, e)
	_, e = RestoreFacts(ctx, to.URL, run, m.StorageID, original, next, image.Data)
	must(t, e)
	if _, e = RestoreFacts(ctx, to.URL, run, m.StorageID, original, next, image.Data); e == nil {
		t.Fatal("non-empty target")
	}
	to.Kill()
	to.Start()
	writer, e := InspectWriter(ctx, to.URL, m.StorageID)
	must(t, e)
	if writer == before {
		t.Fatal("stale Redis writer")
	}
	if _, e = InspectReceipt(ctx, to.URL, original, m.StorageID, writer, "one"); e == nil {
		t.Fatal("old lineage")
	}
	for i, id := range []string{"one", "two"} {
		v, e := InspectReceipt(ctx, to.URL, next, m.StorageID, writer, id)
		must(t, e)
		if v.Revision != int64(i+1) || !bytes.Equal(v.Value, json.RawMessage(`{"n":11}`)) {
			t.Fatal("changed receipt", v)
		}
	}
	c, e := client(from.URL, time.Second)
	must(t, e)
	must(t, c.Do(ctx, "HPEXPIRE", factKey, 60000, "FIELDS", 1, "r:one").Err())
	must(t, c.Close())
	if _, e = CaptureFacts(ctx, from.URL, original, m.StorageID); e == nil {
		t.Fatal("expiring receipt")
	}
	var fields map[string]string
	must(t, json.Unmarshal(image.Data, &fields))
	fields["r:two"] = fields["r:one"]
	if _, e = validateFacts(fields, original, m.StorageID); e == nil {
		t.Fatal("duplicate version")
	}
	t.Log("restored AOF after kill, two receipts and one current fact, old owner rejected")
}

func TestFactSnapshotEscapedBoundary(t *testing.T) {
	ctx := t.Context()
	from := testdb.StartRedis(t, "facts")
	original := owner()
	m := Maintenance{StorageID: core.Identity(), WritersStopped: true, Reconciled: true}
	f, e := OpenFacts(ctx, from.URL, original, m)
	must(t, e)
	body := json.RawMessage(`{"s":"` + strings.Repeat("<", 4088) + `"}`)
	if len(body) != 4096 {
		t.Fatal(len(body))
	}
	_, e = f.Put(ctx, "boundary", "item", 0, body)
	must(t, e)
	must(t, f.Close())
	image, e := CaptureFacts(ctx, from.URL, original, m.StorageID)
	must(t, e)
	if _, e = InspectFacts(image.Data, original, m.StorageID); e != nil {
		t.Fatal(e)
	}
}
