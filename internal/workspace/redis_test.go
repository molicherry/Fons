//go:build fons_data

package workspace

import (
	"bytes"
	"testing"
	"time"

	"fons.dev/fons/internal/testdb"
)

func (o operator) expectRebuild(id string) args {
	o.t.Helper()
	read := args{"record_id": id}
	current := o.call("record.get", read)
	for _, hit := range []bool{false, true} {
		v := o.call("cache.get", read)
		if v["cached"] != hit || !bytes.Equal(encoded(v["data"]), encoded(current)) {
			o.t.Fatal("display differs from SQL or did not refill", hit, v)
		}
	}
	return current
}

// A speculative fill must consume the opportunity. Its second script can
// be interrupted. In that case confirm the actual command interval and
// require a real display miss, SQL refill and subsequent hit.
func (o operator) expectWarmup(began time.Time, op args) {
	o.t.Helper()
	elapsed := time.Since(began)
	if !o.h.data.redis.prefetched.Load() {
		o.t.Fatal("uncontended write did not consume a warm-up")
	}
	id := op["input"].(args)["record_id"].(string)
	_, found, err := o.h.data.redis.cache.Get(o.t.Context(), recordKey(id))
	if err != nil {
		o.t.Fatal(err)
	}
	if !found {
		if elapsed < cacheWriteBudget {
			o.t.Fatal("missing projection before the deadline", id, elapsed)
		}
		o.t.Log("speculative projection missing after", elapsed)
		o.expectRebuild(id)
		// Display grants a new opportunity. Consume it through ordinary
		// replay so the next cold command still tests the same state.
		receipt := o.call("record.result", args{"operation_id": op["operation_id"]})
		if replay := o.call("record.put", op); !bytes.Equal(encoded(replay), encoded(receipt)) || !o.h.data.redis.prefetched.Load() {
			o.t.Fatal("replay after display changed the receipt or missed its warm-up")
		}
	}
}

func TestIndependentRedisProfiles(t *testing.T) {
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			if driver == "postgres" {
				t.Setenv("FONS_PRIMARY", testdb.Postgres(t))
			}
			t.Setenv("FONS_SOURCE_RECORDS", testdb.Postgres(t))
			cache := testdb.StartRedis(t, "cache")
			facts := testdb.StartRedis(t, "facts")
			t.Setenv("FONS_CACHE", cache.URL)
			t.Setenv("FONS_FACTS", facts.URL)
			root := t.TempDir()
			cfg, e := Init(t.Context(), root, Config{App: "studio", Driver: driver, Sources: true, Events: true, Tasks: true, Cache: true, Facts: true})
			if e != nil {
				t.Fatal(e)
			}
			o, stop := start(t, root, cfg)
			o.call("source.register", args{"source_id": "records", "connection_ref": "FONS_SOURCE_RECORDS", "operation_id": "register"})
			o.bind(records.Owner, records.ID, "records", "1")
			sampleTask(t, o)
			read := args{"record_id": "doc"}
			if v := o.call("cache.get", read); v["cached"] != false || v["data"].(args)["revision"] != "0" {
				t.Fatal(v)
			}
			o.expectWarmup(time.Now(), o.save("doc", "0", "from pg"))
			if v := o.call("cache.get", read); v["cached"] != true || v["data"].(args)["text"] != "FROM PG" {
				t.Fatal(v)
			}
			cache.Kill()
			o.save("doc", "1", "cache offline")
			if v := o.call("cache.get", read); v["cached"] != false || v["data"].(args)["text"] != "CACHE OFFLINE" {
				t.Fatal(v)
			}
			cache.Start()
			o.wait("cache.get", read, "cached", true)
			o.wait("event.status", args{"source_id": "records"}, "acknowledged_sequence", "2")
			o.bind(records.Owner, records.ID, "primary", "2")
			if v := o.call("cache.get", read); v["cached"] != false || v["data"].(args)["revision"] != "0" {
				t.Fatal("leaked old generation", v)
			}
			o.save("doc", "0", "primary")
			o.wait("event.status", args{"source_id": "primary"}, "acknowledged_sequence", "1")
			status := o.call("facts.status", args{})
			if status["attached"] != false || status["initialized"] != false {
				t.Fatal(status)
			}
			put := args{"operation_id": "op.a", "key": "fact", "expected_revision": "0", "value": args{"name": "oak"}}
			o.reject("facts.put", put, "NOT_READY")
			handover := args{"storage_identity": status["storage_identity"], "previous_writer": "", "writers_stopped": true, "reconciled": false}
			o.reject("facts.open", handover, "NOT_READY")
			handover["reconciled"] = true
			o.call("facts.open", handover)
			for range 2 {
				if v := o.call("facts.put", put); v["revision"] != "1" {
					t.Fatal(v)
				}
			}
			observed := o.call("facts.inspect", args{})
			if observed["previous_writer"] == "" {
				t.Fatal("no writer observed")
			}
			review := args{"previous_writer": observed["previous_writer"], "operation_id": "op.a"}
			o.reject("facts.review", review, "CONFLICT")
			facts.Kill()
			facts.Start()
			o.reject("facts.put", put, "OWNERSHIP_LOST")
			stop()
			o, _ = start(t, root, cfg)
			if v := o.call("facts.status", args{}); v["attached"] != false || v["initialized"] != true {
				t.Fatal(v)
			}
			o.reject("facts.open", handover, "CONFLICT")
			o.reject("facts.get", args{"key": "fact"}, "NOT_READY")
			if v := o.call("facts.review", review); v["revision"] != "1" || v["value"].(args)["name"] != "oak" {
				t.Fatal(v)
			}
			if v := o.call("facts.inspect", args{}); v["attached"] != false || v["previous_writer"] != observed["previous_writer"] {
				t.Fatal(v)
			}
			o.reject("facts.put", put, "NOT_READY")
			handover["previous_writer"] = observed["previous_writer"]
			o.call("facts.open", handover)
			if v := o.call("facts.receipt", args{"operation_id": "op.a"}); v["revision"] != "1" || v["value"].(args)["name"] != "oak" {
				t.Fatal(v)
			}
			if v := o.call("facts.inspect", args{}); v["previous_writer"] == observed["previous_writer"] {
				t.Fatal("writer reused")
			}
			o.call("facts.close", args{})
			o.reject("facts.review", review, "OWNERSHIP_LOST")
			replacement := testdb.StartRedis(t, "facts")
			t.Setenv("FONS_FACTS", replacement.URL)
			o.reject("facts.inspect", args{}, "NOT_READY")
			o.reject("facts.open", handover, "NOT_READY")
			if v := o.call("execution.status", args{}); v["event_effects"] != "3" || v["task_effects"] != "1" {
				t.Fatal(v)
			}
		})
	}
}
