//go:build fons_data

package workspace

import (
	"context"
	"sync"
	"testing"

	"fons.dev/fons/examples/headless"
	"fons.dev/fons/internal/control"
	"fons.dev/fons/internal/controlwire"
	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/storage/sqlite"
	"fons.dev/fons/internal/testdb"
)

func TestConcurrentRecordReplay(t *testing.T) {
	for _, profile := range []string{"sqlite", "postgres", "sqlite-attached"} {
		t.Run(profile, func(t *testing.T) {
			ctx := t.Context()
			driver, attached := profile, profile == "sqlite-attached"
			if attached {
				driver = "sqlite"
				t.Setenv("FONS_SOURCE_RECORDS", testdb.Postgres(t))
			} else if driver == "postgres" {
				t.Setenv("FONS_PRIMARY", testdb.Postgres(t))
			}
			root := t.TempDir()
			cfg, err := Init(ctx, root, Config{App: "overlap", Driver: driver, Sources: attached, Events: true})
			if err != nil {
				t.Fatal(err)
			}
			o, stop := start(t, root, cfg)
			defer stop()
			d := o.h.primary
			if attached {
				o.call("source.register", args{"source_id": "records", "connection_ref": "FONS_SOURCE_RECORDS", "operation_id": "register"})
				o.bind(records.Owner, records.ID, "records", "1")
				d, err = o.h.eventSource(ctx, "records")
				if err != nil {
					t.Fatal(err)
				}
			}
			input := args{"record_id": "one", "expected_revision": "0", "text": "value"}
			shared := args{"operation_id": o.newOp(), "input": input}
			req := controlwire.Request{Method: "record.put", Params: encoded(shared)}
			const count = 24
			out := make([]any, count)
			errs := make([]error, count)
			launch := make(chan struct{})
			var wg sync.WaitGroup
			for i := range count {
				wg.Go(func() {
					<-launch
					out[i], errs[i] = o.h.handle(ctx, req)
				})
			}
			close(launch)
			wg.Wait()
			for i, err := range errs {
				if err != nil || string(encoded(out[0])) != string(encoded(out[i])) {
					t.Fatal("changed reply", i, err)
				}
			}
			input["text"] = "changed"
			o.reject("record.put", shared, "CONFLICT")
			current := o.call("record.get", args{"record_id": "one"})
			if current["revision"] != "1" || current["text"] != "VALUE" {
				t.Fatal("effect changed", current)
			}
			for _, table := range []string{"example_transform_records", "fons_command_receipts", "outbox_events", "outbox_deliveries"} {
				testdb.Count(t, d, "SELECT count(*) FROM "+table, 1)
			}
			verifyWindowProbe(t, o, d, shared["operation_id"].(string), attached || driver == "postgres")
			competeReplacements(t, o.h)
			if attached {
				testdb.Count(t, o.h.primary, "SELECT count(*) FROM example_transform_records", 0)
				testdb.Count(t, o.h.primary, "SELECT count(*) FROM outbox_events", 0)
			}
		})
	}
}

// Use the actual domain and its row and receipt from the replay fixture.
// A successful miss may satisfy exactly one lookup in the same callback.
func verifyWindowProbe(t *testing.T, o operator, d *core.Domain, saved string, postgres bool) {
	t.Helper()
	repo := businessControl{Repository: sqlite.NewControl(d.Borrow()), identity: d.Ownership().StorageIdentity}
	controlRepo := o.h.recordControl(d, repo).(publishingControl)
	r, ok := controlRepo.Repository.(*windowProbe)
	if ok != postgres {
		t.Fatalf("combined receipt check enabled = %v, want %v", ok, postgres)
	}
	if !ok {
		return
	}
	key := control.ReceiptKey{CommandID: headless.CommandID, IdempotencyScope: scope, OperationID: o.newOp()}
	if e := d.Read(t.Context(), func(c context.Context, tx storage.Tx) error {
		miss := func() {
			t.Helper()
			if _, e := r.Receipt(c, tx, key); e == nil || fault.Public(e).Code != "NOT_FOUND" || r.pending == nil || r.window.RetryWindowMS != headless.RetryWindowMS {
				t.Fatal("missing combined probe", e)
			}
		}
		miss()
		original := r.window
		if w, e := r.Window(c, tx, key.CommandID); e != nil || w != original || r.pending != nil {
			t.Fatal("window", e)
		}
		miss()
		if _, e := r.Window(c, tx, "missing"); e == nil || fault.Public(e).Code != "NOT_FOUND" || r.pending != nil {
			t.Fatal("crossed command boundary", e)
		}
		miss()
		replay := key
		replay.OperationID = saved
		if x, e := r.Receipt(c, tx, replay); e != nil || x.Key != replay || x.Outcome != "succeeded" || r.pending != nil {
			t.Fatal("miss hid replay", e)
		}
		miss()
		r.window.RetryWindowMS = -1
		return nil
	}); e != nil {
		t.Fatal(e)
	}
	if e := d.Update(t.Context(), func(c context.Context, tx storage.Tx) error {
		if w, e := r.Window(c, tx, key.CommandID); e != nil || w.RetryWindowMS != headless.RetryWindowMS || r.pending != nil {
			t.Fatal("crossed transaction boundary", e)
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
}
