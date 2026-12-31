//go:build fons_data

package events

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"fons.dev/fons/internal/core"
	ex "fons.dev/fons/internal/modules/execution"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/storage/postgres"
	"fons.dev/fons/internal/testdb"
)

type measuredSource struct {
	*postgres.Store
	committed int
}

func (s *measuredSource) Write(c context.Context, epoch string, fn func(context.Context, storage.Tx) error) error {
	err := s.Store.Write(c, epoch, fn)
	if err == nil {
		s.committed++
	}
	return err
}

// Use the same owner, physical engines, event size, ordering and per-turn
// limit. Measure only dispatch and the target effect, excluding seed time.
func BenchmarkEventDrain(b *testing.B) {
	for _, row := range []struct {
		name         string
		combined, pg bool
	}{
		{"separate", false, false},
		{"combined", true, false},
		{"postgres", true, true},
	} {
		b.Run(row.name, func(b *testing.B) {
			combined := row.combined
			must := func(err error) {
				b.Helper()
				if err != nil {
					b.Fatal(err)
				}
			}
			ctx := b.Context()
			_, primary := testdb.Domain(b, row.pg, testdb.Location(b, row.pg), InboxMigration(row.pg), storage.Migration{Owner: "test", ID: "1", SQL: "CREATE TABLE effects(n INTEGER); INSERT INTO effects VALUES(0)"})
			pg, err := postgres.OpenSource(ctx, testdb.Postgres(b), primary.Ownership(), core.Identity(), true)
			must(err)
			b.Cleanup(func() { pg.Close() })
			must(pg.Migrate(ctx, primary.Ownership().HostEpoch, []storage.Migration{OutboxMigration(true)}))
			source := &measuredSource{Store: pg}
			gate := core.NewAdmission(primary)
			extra, err := gate.Attach("extra", source)
			must(err)
			target, err := gate.Attach("primary", primary)
			must(err)
			o := Outbox{Source: extra}
			i := consumer(target, extra.Namespace(), "s", "one")
			must(o.Subscribe(ctx, "s", "one"))
			body := json.RawMessage(`{"v":"` + strings.Repeat("a", 1024-8) + `"}`)
			for first := 0; first < b.N; first += ex.Batch {
				must(extra.Update(ctx, func(c context.Context, tx storage.Tx) error {
					for range min(b.N-first, ex.Batch) {
						if _, e := o.Publish(c, tx, Message{Stream: "s", Owner: "owner", Contract: "count", Version: "1", Payload: body}); e != nil {
							return e
						}
					}
					return nil
				}))
			}
			source.committed = 0
			b.ResetTimer()
			for first := 0; first < b.N; first += ex.Batch {
				var d *Delivery
				n := min(b.N-first, ex.Batch)
				for k := range n {
					if k == 0 || !combined {
						d, err = o.Claim(ctx)
						must(err)
					}
					if d == nil || d.Event.Sequence != int64(first+k+1) {
						b.Fatal("event order")
					}
					must(i.Consume(ctx, *d))
					if !combined || k == n-1 {
						must(o.Finish(ctx, *d, nil))
					} else {
						d, err = o.AcknowledgeAndClaim(ctx, *d)
						must(err)
					}
				}
			}
			b.StopTimer()
			want := 2 * b.N
			if combined {
				want = b.N + (b.N+ex.Batch-1)/ex.Batch
			}
			if source.committed != want {
				b.Fatalf("commits %d, want %d", source.committed, want)
			}
			testdb.Count(b, target, "SELECT n FROM effects", b.N)
			testdb.Count(b, target, "SELECT COUNT(*) FROM inbox_receipts", b.N)
			testdb.Count(b, extra, "SELECT acknowledged_sequence FROM event_subscriptions", b.N)
			b.ReportMetric(float64(source.committed), "commits")
			b.ReportMetric(float64(b.N)/b.Elapsed().Seconds(), "events/s")
		})
	}
}
