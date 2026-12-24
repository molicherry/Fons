//go:build fons_data

package workspace

import (
	"sync"
	"testing"

	"fons.dev/fons/internal/controlwire"
	"fons.dev/fons/internal/testdb"
)

func TestConcurrentRecordReplay(t *testing.T) {
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			ctx := t.Context()
			if driver == "postgres" {
				t.Setenv("FONS_PRIMARY", testdb.Postgres(t))
			}
			root := t.TempDir()
			cfg, err := Init(ctx, root, Config{App: "overlap", Driver: driver, Events: true})
			if err != nil {
				t.Fatal(err)
			}
			o, stop := start(t, root, cfg)
			defer stop()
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
				testdb.Count(t, o.h.primary, "SELECT count(*) FROM "+table, 1)
			}
		})
	}
}
