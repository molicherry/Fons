//go:build fons_data

package workspace

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"fons.dev/fons/internal/controlwire"
	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/modules/events"
	ex "fons.dev/fons/internal/modules/execution"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/testdb"
)

type args = map[string]any

func encoded(v any) json.RawMessage {
	raw, e := json.Marshal(v)
	if e != nil {
		panic(e)
	}
	return raw
}

type operator struct {
	t *testing.T
	h *Host
}

func (o operator) call(method string, v args) args {
	o.t.Helper()
	value, e := o.h.handle(o.t.Context(), controlwire.Request{Method: method, Params: encoded(v)})
	if e != nil {
		o.t.Fatalf("%s failed: %v (%s)", method, e, fault.Public(e).Reason)
	}
	var result args
	if e = json.Unmarshal(encoded(value), &result); e != nil {
		o.t.Fatal(method, e)
	}
	return result
}
func (o operator) reject(method string, v args, code string) {
	o.t.Helper()
	_, e := o.h.handle(o.t.Context(), controlwire.Request{Method: method, Params: encoded(v)})
	if e == nil || fault.Public(e).Code != code {
		o.t.Fatalf("%s expected %s got %v (%s)", method, code, e, fault.Public(e).Reason)
	}
}
func (o operator) newOp() string {
	o.t.Helper()
	w := o.call("record.window", args{})
	return fmt.Sprint(w["window_epoch"], ".", w["now_ms"], ".", core.Identity())
}
func (o operator) save(record, expected, text string) args {
	o.t.Helper()
	body := args{"operation_id": o.newOp(), "input": args{"record_id": record, "expected_revision": expected, "text": text}}
	result := o.call("record.put", body)
	if result["outcome"] != "succeeded" {
		o.t.Fatal(result)
	}
	replay := o.call("record.put", body)
	if string(encoded(replay)) != string(encoded(result)) {
		o.t.Fatal("replay changed")
	}
	return body
}
func (o operator) bind(owner, key, id, revision string) args {
	o.t.Helper()
	body := args{"owner_id": owner, "binding_id": key, "source_id": id, "operation_id": "bind." + key + "." + revision, "expected_revision": revision}
	o.call("source.rebind", body)
	return o.call("source.rebind", body)
}
func (tester operator) wait(method string, v args, key string, want any) args {
	tester.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		got := tester.call(method, v)
		if got[key] == want {
			return got
		}
		if time.Now().After(deadline) {
			tester.t.Fatalf("%s: waiting for %s=%v, got %v", method, key, want, got)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func start(t *testing.T, dir string, cfg Config) (operator, func()) {
	t.Helper()
	h, e := open(t.Context(), dir, cfg, false, "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(t.Context())
	workers := h.workers(ctx)
	stopped := false
	stop := func() {
		if stopped {
			return
		}
		stopped = true
		cancel()
		select {
		case <-workers:
		case <-time.After(5 * time.Second):
			t.Fatal("drain timeout")
		}
		if n := h.data.execution.running.Load(); n != 0 {
			t.Fatal("workers left", n)
		}
		h.close()
	}
	t.Cleanup(stop)
	return operator{t, h}, stop
}

func TestOptionalDataDisabled(t *testing.T) {
	for _, id := range []string{"a..b", "a.-b", "b-", ".bad", "Test"} {
		if _, err := Init(t.Context(), t.TempDir(), Config{App: id, Driver: "sqlite"}); err == nil {
			t.Fatalf("invalid application id %q", id)
		}
	}
	root := t.TempDir()
	cfg, e := Init(t.Context(), root, Config{App: "test", Driver: "sqlite"})
	if e != nil {
		t.Fatal(e)
	}
	o, _ := start(t, root, cfg)
	testdb.Count(t, o.h.primary, `SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND (name LIKE 'event_%' OR name LIKE 'task%' OR name LIKE 'plugin_%' OR name LIKE 'data_source%' OR name LIKE 'example_counter%' OR name='workspace_fact_store')`, 0)
	if o.h.data.execution.running.Load() != 0 || o.h.data.redis.cache != nil || o.h.data.registry != nil || o.h.webAddress() != "" {
		t.Fatal("optional services active")
	}
	for _, m := range []string{"source.status", "execution.status", "event.status", "task.submit", "cache.get", "facts.status", "web.issue"} {
		o.reject(m, args{}, "UNSUPPORTED_VERSION")
	}
	o.save("independent", "0", "  standalone ")
}

func TestWorkerTurn(t *testing.T) {
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			ctx := t.Context()
			if driver == "postgres" {
				t.Setenv("FONS_PRIMARY", testdb.Postgres(t))
			}
			root := t.TempDir()
			cfg, e := Init(ctx, root, Config{App: "backlog", Driver: driver, Events: true})
			if e != nil {
				t.Fatal(e)
			}
			h, e := open(ctx, root, cfg, false, "")
			if e != nil {
				t.Fatal(e)
			}
			defer h.close()
			o := operator{t, h}
			for n := range ex.Batch + 1 {
				o.save(fmt.Sprintf("item.%d", n), "0", "test")
			}
			for _, want := range []int{ex.Batch, ex.Batch + 1} {
				more, err := h.pumpEvents(ctx)
				if err != nil || more != (want == ex.Batch) {
					t.Fatal("wrong turn", want, more, err)
				}
				testdb.Count(t, h.primary, `SELECT COUNT(*) FROM outbox_deliveries WHERE state='dispatching'`, 0)
				testdb.Count(t, h.primary, `SELECT COUNT(*) FROM outbox_deliveries WHERE state='pending' AND attempt=0`, ex.Batch+1-want)
				testdb.Count(t, h.primary, `SELECT acknowledged_sequence FROM event_subscriptions`, want)
				testdb.Count(t, h.primary, `SELECT saved FROM example_event_counts`, want)
			}
			t.Logf("A10 handoff batch=%d next_turn=1 outstanding_claims=0", ex.Batch)
		})
	}
}

func TestRepairDelivery(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	cfg, e := Init(ctx, root, Config{App: "repair", Driver: "sqlite", Events: true})
	if e != nil {
		t.Fatal(e)
	}
	h, e := open(ctx, root, cfg, false, "")
	if e != nil {
		t.Fatal(e)
	}
	defer h.close()
	o := operator{t, h}
	o.save("counter", "0", "change")
	out := events.Outbox{Source: h.primary}
	claim, e := out.Claim(ctx)
	if e != nil || claim == nil {
		t.Fatal(e)
	}
	if e = out.Finish(ctx, *claim, fault.New("FORBIDDEN", "test")); e != nil {
		t.Fatal(e)
	}
	status := o.call("event.status", args{"source_id": "primary"})
	if status["failed_event_id"] != claim.Event.ID || status["failed_attempt"] != "1" || status["last_error_code"] != "FORBIDDEN" {
		t.Fatal(status)
	}
	params := args{"source_id": "primary", "event_id": claim.Event.ID, "expected_attempt": "1"}
	o.call("event.resume", params)
	o.reject("event.resume", params, "CONFLICT")
	if _, e = h.pumpEvents(ctx); e != nil {
		t.Fatal(e)
	}
	status = o.call("event.status", args{"source_id": "primary"})
	if status["failed"] != "0" || status["acknowledged_sequence"] != "1" || status["failed_event_id"] != nil {
		t.Fatal(status)
	}
}

func TestWorkspaceStores(t *testing.T) {
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) {
			if driver == "postgres" {
				t.Setenv("FONS_PRIMARY", testdb.Postgres(t))
			}
			t.Setenv("FONS_SOURCE_LOG", testdb.Postgres(t))
			root := t.TempDir()
			cfg, e := Init(t.Context(), root, Config{App: "test", Driver: driver, Sources: true, Events: true, Tasks: true})
			if e != nil {
				t.Fatal(e)
			}
			o, stop := start(t, root, cfg)
			first := o.save("same", "0", "one")
			registration := args{"source_id": "log", "connection_ref": "FONS_SOURCE_LOG", "operation_id": "register.log"}
			o.call("source.register", registration)
			o.call("source.register", registration)
			o.bind(records.Owner, records.ID, "log", "1")
			o.reject("record.put", first, "CONFLICT")
			if got := o.call("record.get", args{"record_id": "same"}); got["revision"] != "0" {
				t.Fatal(got)
			}
			if got := o.call("source.reference", args{"record_id": "same"}); got["text"] != "ONE" {
				t.Fatal(got)
			}
			o.bind(reference.Owner, reference.ID, "log", "1")
			second := o.save("same", "0", "two")
			if got := o.call("source.reference", args{"record_id": "same"}); got["text"] != "TWO" {
				t.Fatal(got)
			}
			o.bind(reference.Owner, reference.ID, "primary", "2")
			o.save("same", "1", "three")
			old := o.call("record.result", args{"operation_id": first["operation_id"]})
			if old["value"].(args)["text"] != "ONE" {
				t.Fatal(old)
			}
			o.wait("event.status", args{"source_id": "primary"}, "acknowledged_sequence", "1")
			o.wait("event.status", args{"source_id": "log"}, "acknowledged_sequence", "2")
			status := o.call("execution.status", args{})
			if status["event_effects"] != "3" || status["worker_errors"] != "0" {
				t.Fatal(status)
			}
			rollbackEvent(t, o)
			sampleTask(t, o)
			stop()
			o, _ = start(t, root, cfg)
			history := o.call("record.result", args{"operation_id": second["operation_id"]})
			if history["value"].(args)["text"] != "TWO" {
				t.Fatal(history)
			}
			if current := o.call("record.get", args{"record_id": "same"}); current["text"] != "THREE" {
				t.Fatal(current)
			}
			for _, pair := range []struct {
				id string
				n  int
			}{{"primary", 1}, {"log", 2}} {
				d, e := o.h.eventSource(t.Context(), pair.id)
				if e != nil {
					t.Fatal(e)
				}
				testdb.Count(t, d, "SELECT COUNT(*) FROM fons_command_receipts", pair.n)
				testdb.Count(t, d, "SELECT COUNT(*) FROM outbox_events", pair.n)
				testdb.Count(t, d, "SELECT COUNT(*) FROM example_transform_records", 1)
			}
		})
	}
}
func rollbackEvent(t *testing.T, o operator) {
	t.Helper()
	d, e := o.h.eventSource(t.Context(), "log")
	if e != nil {
		t.Fatal(e)
	}
	set := func(n int) {
		e := d.Update(t.Context(), func(c context.Context, tx storage.Tx) error {
			_, e := tx.Exec(c, "UPDATE event_capacity SET events=? WHERE slot=1", n)
			return e
		})
		if e != nil {
			t.Fatal(e)
		}
	}
	set(32768)
	op := o.newOp()
	o.reject("record.put", args{"operation_id": op, "input": args{"record_id": "rollback", "expected_revision": "0", "text": "uncommitted"}}, "RESOURCE_EXHAUSTED")
	o.reject("record.result", args{"operation_id": op}, "NOT_FOUND")
	if v := o.call("record.get", args{"record_id": "rollback"}); v["revision"] != "0" {
		t.Fatal(v)
	}
	set(2)
}
func sampleTask(t *testing.T, o operator) {
	key := args{"idempotency_key": "unique"}
	if entries := o.call("task.list", args{})["tasks"].([]any); len(entries) != 0 {
		t.Fatal(entries)
	}
	o.reject("task.retire", args{"task_ids": []string{}}, "INVALID_ARGUMENT")
	o.reject("task.submit", key, "FORBIDDEN")
	o.call("task.grant", args{"expected_revision": "1", "expires_at_ms": decimal(time.Now().Add(time.Hour).UnixMilli())})
	for _, resource := range []string{`{"counter":"all"}`, `{"counter":"local","extra":"other"}`} {
		spec := counterSpec("tampered")
		spec.Resource = json.RawMessage(resource)
		if _, e := o.h.queue().Submit(t.Context(), spec); e == nil || fault.Public(e).Code != "FORBIDDEN" {
			t.Fatal(e)
		}
	}
	id := o.call("task.submit", key)
	if v := o.call("task.submit", key); v["task_id"] != id["task_id"] {
		t.Fatal(v)
	}
	o.wait("task.get", id, "state", "succeeded")
	o.call("task.grant", args{"expected_revision": "2", "expires_at_ms": "0"})
	o.reject("task.submit", args{"idempotency_key": "other"}, "FORBIDDEN")
	if v := o.call("execution.status", args{}); v["task_effects"] != "1" || v["active_tasks"] != "0" {
		t.Fatal(v)
	}
}
