//go:build fons_data

package workspace

import (
	"context"
	"testing"

	"fons.dev/fons/examples/headless"
	"fons.dev/fons/internal/control"
	"fons.dev/fons/internal/fault"
	ex "fons.dev/fons/internal/modules/execution"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/storage/sqlite"
	"fons.dev/fons/internal/testdb"
)

func TestRecordPublication(t *testing.T) {
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			ctx := t.Context()
			if driver == "postgres" {
				t.Setenv("FONS_PRIMARY", testdb.Postgres(t))
			}
			root := t.TempDir()
			cfg, err := Init(ctx, root, Config{App: "publish", Driver: driver, Events: true})
			if err != nil {
				t.Fatal(err)
			}
			// Leave the consumers stopped until after the rollback checks.
			h, err := open(ctx, root, cfg, false, "")
			if err != nil {
				t.Fatal(err)
			}
			defer h.close()
			o := operator{t, h}
			d := h.primary
			set := func(from, to int) {
				t.Helper()
				if err := d.Update(ctx, func(c context.Context, tx storage.Tx) error {
					return ex.Changed(tx.Exec(c, "UPDATE event_capacity SET events=? WHERE slot=1 AND events=?", to, from))
				}); err != nil {
					t.Fatal(err)
				}
			}
			verify := func(n, capacity int) {
				t.Helper()
				for _, table := range []string{"fons_command_receipts", "outbox_events", "outbox_deliveries"} {
					testdb.Count(t, d, "SELECT COUNT(*) FROM "+table, n)
				}
				testdb.Count(t, d, "SELECT last_sequence FROM event_streams", n)
				testdb.Count(t, d, "SELECT events FROM event_capacity", capacity)
				testdb.Count(t, d, "SELECT COALESCE(SUM(revision),0) FROM example_transform_records", n)
				key := recordKey("one")
				testdb.Count(t, d, `SELECT count(*) FROM outbox_events WHERE stream_sequence=aggregate_revision `+
					`AND aggregate_key=? AND payload=? AND event_contract=? AND contract_version=?`, n,
					key, `{"resource":"`+key+`"}`, savedContract, headless.ContractVersion)
			}
			id := o.newOp()
			input := args{"operation_id": id, "input": args{"record_id": "one", "expected_revision": "0", "text": "secret"}}
			set(0, 32768)
			o.reject("record.put", input, "RESOURCE_EXHAUSTED")
			o.reject("record.result", args{"operation_id": id}, "NOT_FOUND")
			verify(0, 32768)
			set(32768, 0)
			first := o.call("record.put", input)
			verify(1, 1)
			o.save("one", "1", "second")
			if replay := o.call("record.put", input); string(encoded(replay)) != string(encoded(first)) {
				t.Fatal("old receipt changed")
			}
			input["input"].(args)["text"] = "other"
			o.reject("record.put", input, "CONFLICT")
			verify(2, 2)

			// Exercise an incompatible success response with a fresh identity.
			// This directly reaches the trusted repository boundary.
			base := sqlite.NewControl(d.Borrow())
			repo := h.recordControl(d, businessControl{base, 1, d.Ownership().StorageIdentity})
			k := control.ReceiptKey{CommandID: headless.CommandID, IdempotencyScope: scope, OperationID: id}
			template, err := base.Receipt(ctx, nil, k)
			if err != nil {
				t.Fatal(err)
			}
			for _, change := range []func(*control.Receipt){
				func(r *control.Receipt) { r.ResultContract = "other@1.0.0" },
				func(r *control.Receipt) { r.Target = encoded(args{"record_id": "other"}) },
				func(r *control.Receipt) {
					r.Result = encoded(args{"record_id": "one", "text": "secret", "revision": "0"})
				},
			} {
				r := template
				r.Key.OperationID = o.newOp()
				change(&r)
				err = d.Update(ctx, func(c context.Context, tx storage.Tx) error { return repo.PutReceipt(c, tx, r) })
				if err == nil || fault.Public(err).Reason != "workspace.event.record-receipt" {
					t.Fatal("unexpected receipt result", err)
				}
				verify(2, 2)
			}
			if more, err := h.pumpEvents(ctx); more || err != nil {
				t.Fatal(more, err)
			}
			testdb.Count(t, d, "SELECT acknowledged_sequence FROM event_subscriptions", 2)
			testdb.Count(t, d, "SELECT SUM(saved) FROM example_event_counts", 2)
		})
	}
}
