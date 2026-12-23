//go:build fons_data

package tasks

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"fons.dev/fons/internal/fault"
	ex "fons.dev/fons/internal/modules/execution"
	"fons.dev/fons/internal/testdb"
)

func TestStoredTaskBoundary(t *testing.T) {
	object := func(limit int) json.RawMessage {
		// A schedule encoded by encoding/json may also expand < to a six-byte escape.
		return json.RawMessage(`{"x":"` + strings.Repeat("<", limit-len(`{"x":""}`)) + `"}`)
	}
	for _, pg := range []bool{false, true} {
		for _, kind := range []string{"input", "resource", "schedule"} {
			t.Run(map[bool]string{false: "sqlite", true: "postgres"}[pg]+"/"+kind, func(t *testing.T) {
				ctx := t.Context()
				q, _ := queue(t, pg, testdb.Location(t, pg))
				now := time.Now().UTC().Truncate(time.Minute)
				q.Clock = func() time.Time { return now }
				s := spec("edge")
				if kind != "resource" {
					s.Input = object(ex.MaxPayload)
				}
				if kind != "input" {
					s.Resource = object(4096)
				}
				big := s
				if kind == "resource" {
					big.Resource = append([]byte(" "), s.Resource...)
				} else {
					big.Input = append([]byte(" "), s.Input...)
				}
				var id string
				if kind == "schedule" {
					v := schedule("skip")
					v.Template = big
					if err := q.SaveSchedule(ctx, v, 0); err == nil || fault.Public(err).Code != "INVALID_ARGUMENT" {
						t.Fatal("oversized schedule", err)
					}
					v.Template = s
					must(t, q.SaveSchedule(ctx, v, 0))
					now = now.Add(time.Minute)
					result, err := q.Scan(ctx, v.ID)
					must(t, err)
					if len(result.Firings) != 1 {
						t.Fatalf("firings: %d", len(result.Firings))
					}
					id = result.Firings[0]
				} else {
					if _, err := q.Submit(ctx, big); err == nil || fault.Public(err).Code != "INVALID_ARGUMENT" {
						t.Fatal("oversized task", err)
					}
					id = submit(t, q, s)
				}
				row := state(t, q, id, "queued")
				if len(row.Input) > ex.MaxPayload || len(row.Resource) > 4096 {
					t.Fatal("expanded task fields")
				}
				must(t, q.RunLocal(ctx, one(t, q), count))
				state(t, q, id, "succeeded")
				testdb.Count(t, q.Source, "SELECT n FROM counter", 1)
			})
		}
	}
}
