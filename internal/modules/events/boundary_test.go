//go:build fons_data

package events

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"fons.dev/fons/internal/fault"
	ex "fons.dev/fons/internal/modules/execution"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/testdb"
)

// PostgreSQL inserts a space after the colon when reading JSONB. A legal
// maximum-sized event must remain claimable, without relaxing ingress.
func TestStoredPayloadBoundary(t *testing.T) {
	for _, pg := range []bool{false, true} {
		t.Run(map[bool]string{false: "sqlite", true: "postgres"}[pg], func(t *testing.T) {
			ctx := t.Context()
			db, _ := testdb.Domain(t, pg, testdb.Location(t, pg), OutboxMigration(pg))
			sink, _ := receiver(t, false, testdb.Location(t, false))
			out := Outbox{Source: db}
			in := consumer(sink, db.Namespace(), "s", "one")
			must(t, out.Subscribe(ctx, "s", "one"))
			payload := `{"value":"` + strings.Repeat("x", ex.MaxPayload-len(`{"value":""}`)) + `"}`
			var original Event
			send := func(raw string) error {
				return db.Update(ctx, func(c context.Context, tx storage.Tx) error {
					var err error
					original, err = out.Publish(c, tx, Message{Stream: "s", Owner: "owner", Contract: "count", Version: "1", Payload: json.RawMessage(raw)})
					return err
				})
			}
			if err := send(" " + payload); err == nil || fault.Public(err).Code != "INVALID_ARGUMENT" {
				t.Fatal("oversized event", err)
			}
			must(t, send(payload))
			d := claim(t, out)
			if d.Event.Sequence != 1 || d.Event.Digest != original.Digest || string(d.Event.Payload) != payload {
				t.Fatal("event changed on read")
			}
			must(t, in.Consume(ctx, d))
			must(t, out.Finish(ctx, d, nil))
			testdb.Count(t, sink, "SELECT n FROM effects", 1)
			testdb.Count(t, db, "SELECT COUNT(*) FROM outbox_deliveries WHERE state='acknowledged'", 1)
		})
	}
}
