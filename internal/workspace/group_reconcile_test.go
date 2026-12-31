//go:build fons_data

package workspace

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"

	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/storage/postgres"
	"fons.dev/fons/internal/testdb"
)

type publicationCallerKey struct{}

type publicationCaller struct {
	id     string
	cancel context.CancelFunc
}

// TestLostGroupCommit exercises the actual transport in the adapter. Here
// make both durable outcomes deterministic at the Host's store boundary.
type uncertainGroup struct {
	*postgres.Store
	commit    bool
	limit     int
	attempted map[string]bool
}

func (s *uncertainGroup) WriteGroupLimit() int { return s.limit }

func (s *uncertainGroup) WriteGroup(c context.Context, epoch string, members []*storage.GroupMember) error {
	last := members[len(members)-1]
	if !s.commit {
		apply := last.Apply
		last.Apply = func(ctx context.Context, tx storage.Tx) error {
			if err := apply(ctx, tx); err != nil {
				return err
			}
			// Abort the physical transaction after staging the last event.
			return storage.ErrCommitUnknown
		}
	}
	err := s.Store.WriteGroup(c, epoch, members)
	for _, m := range members {
		if m.Err != nil && (s.commit || m != last || !errors.Is(m.Err, storage.ErrCommitUnknown)) {
			return m.Err
		}
	}
	if s.commit && err != nil || !s.commit && !errors.Is(err, storage.ErrCommitUnknown) {
		return errors.New("unexpected group outcome")
	}
	for _, m := range members {
		caller := m.Context.Value(publicationCallerKey{}).(publicationCaller)
		s.attempted[caller.id] = true
	}
	// One peer disconnects while the decision is still being returned.
	// Neither that peer nor another waiter may report a known rollback.
	last.Context.Value(publicationCallerKey{}).(publicationCaller).cancel()
	return storage.ErrCommitUnknown
}

func interruptGroup(t *testing.T, root string, cfg Config, commit bool, limit int) (map[string]args, map[string]bool) {
	t.Helper()
	ctx := t.Context()
	h, err := open(ctx, root, cfg, false, "")
	if err != nil {
		t.Fatal(err)
	}
	defer h.close()
	// No secondary sources or background workers. Keep the real
	// keeper session and route the primary through the test adapter.
	store := &uncertainGroup{Store: h.raw.(*postgres.Store), commit: commit, limit: limit, attempted: map[string]bool{}}
	h.gate = core.NewAdmission(store)
	h.primary, err = h.gate.Attach("primary", store)
	if err != nil {
		t.Fatal(err)
	}
	o := operator{t, h}
	// Withhold both permits until one overflow proves the queue is
	// full. Release exactly one, so no second transaction can commit.
	for range cap(h.data.publishers) {
		h.data.publishers <- struct{}{}
	}
	commands := make(map[string]args)
	const queue = 32
	for i := range queue + 1 {
		id := o.newOp()
		input := args{"record_id": fmt.Sprintf("reconcile%d", i), "expected_revision": "0", "text": "once"}
		commands[id] = args{"operation_id": id, "input": input}
	}
	type reply struct {
		id  string
		err error
	}
	results := make(chan reply, len(commands))
	run, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer func() { cancel(); wg.Wait() }()
	for id, body := range commands {
		wg.Go(func() {
			c, drop := context.WithCancel(run)
			defer drop()
			c = context.WithValue(c, publicationCallerKey{}, publicationCaller{id, drop})
			_, err := h.invoke(c, actor{name: "operator", edit: true}, id, encoded(body["input"]))
			results <- reply{id, err}
		})
	}
	excess := <-results
	if excess.err == nil || fault.Public(excess.err).Reason != "source.queue" {
		t.Fatal("queue", excess.err)
	}
	<-h.data.publishers
	wg.Wait()
	close(results)
	if len(store.attempted) != limit || len(results) != queue || !h.primary.Pending() ||
		len(h.data.publishers) != 1 || len(h.locks.active) != 0 {
		t.Fatal("missing group, barrier or permit", len(store.attempted), len(results))
	}
	for r := range results {
		if r.err == nil {
			t.Fatal("premature success")
		}
		f := fault.Public(r.err)
		if f.Code != "COMMIT_UNKNOWN" || f.Retry != "reconcile" || (f.Reason == "source.commit") != store.attempted[r.id] {
			t.Fatal("lost commit status", f.Code, f.Reason, f.Retry)
		}
	}
	<-h.data.publishers
	o.reject("record.put", commands[excess.id], "COMMIT_UNKNOWN")
	return commands, store.attempted
}

func TestGroupReconciliation(t *testing.T) {
	for _, tc := range []struct {
		name   string
		commit bool
		limit  int
	}{
		{"rollback", false, storage.PressureWriteGroup},
		{"commit", true, storage.PressureWriteGroup},
		{"stalled-rollback", false, storage.MaxWriteGroup},
		{"stalled-commit", true, storage.MaxWriteGroup},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			t.Setenv("FONS_PRIMARY", testdb.Postgres(t))
			root := t.TempDir()
			cfg, err := Init(ctx, root, Config{App: "uncertain", Driver: "postgres", Events: true})
			if err != nil {
				t.Fatal(err)
			}
			commands, attempted := interruptGroup(t, root, cfg, tc.commit, tc.limit)
			next, err := open(ctx, root, cfg, false, "")
			if err != nil {
				t.Fatal(err)
			}
			defer next.close()
			o := operator{t, next}
			// Inventory every ID before submitting any command again.
			confirmed := map[string]args{}
			for id := range commands {
				query := args{"operation_id": id}
				if tc.commit && attempted[id] {
					confirmed[id] = o.call("record.result", query)
				} else {
					o.reject("record.result", query, "NOT_FOUND")
				}
			}
			for _, table := range []string{"example_transform_records", "fons_command_receipts", "outbox_events"} {
				testdb.Count(t, next.primary, "SELECT count(*) FROM "+table, len(confirmed))
			}
			for id, cmd := range commands {
				got := o.call("record.put", cmd)
				value := got["value"].(args)
				if got["operation_id"] != id || got["outcome"] != "succeeded" || value["record_id"] != cmd["input"].(args)["record_id"] ||
					value["text"] != "ONCE" || value["revision"] != "1" {
					t.Fatal("wrong saved record")
				}
				stored := o.call("record.get", args{"record_id": value["record_id"]})
				if !bytes.Equal(encoded(stored), encoded(value)) {
					t.Fatal("receipt and business row differ")
				}
				prior, ok := confirmed[id]
				if !ok {
					prior = o.call("record.put", cmd)
				}
				if !bytes.Equal(encoded(got), encoded(prior)) {
					t.Fatal("changed receipt")
				}
			}
			if more, e := next.pumpEvents(ctx); more || e != nil {
				t.Fatal("drain", more, e)
			}
			for _, table := range []string{"example_transform_records", "fons_command_receipts", "outbox_events", "inbox_receipts"} {
				testdb.Count(t, next.primary, "SELECT count(*) FROM "+table, len(commands))
			}
			testdb.Count(t, next.primary, "SELECT acknowledged_sequence FROM event_subscriptions", len(commands))
			testdb.Count(t, next.primary, "SELECT sum(saved) FROM example_event_counts", len(commands))
			t.Logf("A10 group attempted=%d found=%d reconciled=%d", len(attempted), len(confirmed), len(commands))
		})
	}
}
