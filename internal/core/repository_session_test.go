package core_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"fons.dev/fons/examples/headless"
	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/storage"
)

type planHookCommand struct {
	core.Command
	hook func(context.Context, core.ReadServices) error
}

func (c planHookCommand) Plan(ctx context.Context, reads core.ReadServices, in core.Input) (any, error) {
	plan, err := c.Command.Plan(ctx, reads, in)
	if err != nil {
		return nil, err
	}
	if err = c.hook(ctx, reads); err != nil {
		return nil, err
	}
	return plan, nil
}

func TestHostReadBudgetCannotBeBypassedByDiscardingQueryErrors(t *testing.T) {
	for _, test := range []struct {
		name  string
		calls int
		want  string
	}{
		{name: "at limit", calls: 63},
		{name: "over limit", calls: 64, want: "RESOURCE_EXHAUSTED"},
	} {
		t.Run(test.name, func(t *testing.T) {
			command := planHookCommand{Command: headless.NewCommand(), hook: func(ctx context.Context, reads core.ReadServices) error {
				for i := 0; i < test.calls; i++ {
					_, _ = reads.Query(ctx, headless.QueryID, scope("a"))
				}
				return nil // Deliberately ignore the Host's limit error.
			}}
			f := setup(t, command, nil)
			_, err := f.engine.Invoke(context.Background(), f.op(t, 1), payload("a", "0", "x"))
			if test.want != "" {
				code(t, err, test.want)
				if records, receipts := f.counts(t); records != 0 || receipts != 0 {
					t.Fatalf("ignored limit wrote %d/%d", records, receipts)
				}
			} else if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestHostDependencyByteBudgetCannotBeBypassed(t *testing.T) {
	command := planHookCommand{Command: headless.NewCommand(), hook: func(ctx context.Context, reads core.ReadServices) error {
		for i := 0; i < 20; i++ {
			_, _ = reads.Query(ctx, "test.large-query", scope(fmt.Sprint(i)))
		}
		return nil
	}}
	f := setup(t, command, func(o *core.Options) {
		o.Queries = append(o.Queries, core.QueryBinding{ID: "test.large-query", Owner: headless.ModuleID,
			Validate: func(raw json.RawMessage) (json.RawMessage, json.RawMessage, error) { return raw, raw, nil },
			Read: func(context.Context, storage.Tx, string, json.RawMessage) (json.RawMessage, error) {
				return json.Marshal(strings.Repeat("x", 60*1024))
			},
		})
	})
	_, err := f.engine.Invoke(context.Background(), f.op(t, 1), payload("a", "0", "x"))
	code(t, err, "RESOURCE_EXHAUSTED")
	if records, receipts := f.counts(t); records != 0 || receipts != 0 {
		t.Fatalf("ignored bytes wrote %d/%d", records, receipts)
	}
}

func TestNamedReadRetainsTheOriginalInvocationCancellation(t *testing.T) {
	reading := make(chan struct{})
	command := planHookCommand{Command: headless.NewCommand(), hook: func(_ context.Context, reads core.ReadServices) error {
		_, err := reads.Query(context.Background(), "test.wait-query", scope("b"))
		return err
	}}
	f := setup(t, command, func(o *core.Options) {
		o.Queries = append(o.Queries, core.QueryBinding{ID: "test.wait-query", Owner: headless.ModuleID,
			Validate: func(raw json.RawMessage) (json.RawMessage, json.RawMessage, error) { return raw, raw, nil },
			Read: func(ctx context.Context, _ storage.Tx, _ string, _ json.RawMessage) (json.RawMessage, error) {
				close(reading)
				<-ctx.Done()
				return nil, ctx.Err()
			},
		})
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := f.engine.Invoke(ctx, f.op(t, 1), payload("a", "0", "x")); done <- err }()
	<-reading
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("nested query discarded cancellation: %v", err)
	}
	if records, receipts := f.counts(t); records != 0 || receipts != 0 {
		t.Fatalf("canceled read wrote %d/%d", records, receipts)
	}
}

func TestReadAndRepositoryScopesExpireWhenTheirCallbacksReturn(t *testing.T) {
	var reads core.ReadServices
	var repositories core.TxRepositories
	var writer headless.RecordWriter
	command := repositoryProbeCommand{Command: planHookCommand{Command: headless.NewCommand(), hook: func(_ context.Context, r core.ReadServices) error { reads = r; return nil }}, probe: func(r core.TxRepositories) error {
		repositories = r
		capability, err := r.Repository(headless.ModuleID, headless.RepositoryID)
		if err == nil {
			writer = capability.(headless.RecordWriter)
		}
		return err
	}}
	f := setup(t, command, nil)
	if _, err := f.engine.Invoke(context.Background(), f.op(t, 1), payload("a", "0", "x")); err != nil {
		t.Fatal(err)
	}
	_, err := reads.Query(context.Background(), headless.QueryID, scope("a"))
	code(t, err, "INVALID_ARGUMENT")
	_, err = repositories.Repository(headless.ModuleID, headless.RepositoryID)
	code(t, err, "INVALID_ARGUMENT")
	_, err = writer.Put(context.Background(), headless.RecordMutation{RecordID: "a", Text: "late", ExpectedRevision: 1}, "late-operation")
	if !errors.Is(err, storage.ErrTransactionClosed) {
		t.Fatalf("escaped writer remained usable: %v", err)
	}
	if records, receipts := f.counts(t); records != 1 || receipts != 1 {
		t.Fatalf("expired scope changed %d/%d", records, receipts)
	}
}

func TestRegisteredForeignOwnerRepositoryCannotBeBorrowed(t *testing.T) {
	var bound atomic.Bool
	f := setup(t, repositoryProbeCommand{Command: headless.NewCommand(), probe: func(r core.TxRepositories) error {
		_, err := r.Repository("fons.control", "module_selections")
		return err
	}}, func(o *core.Options) {
		o.Repositories = append(o.Repositories, core.RepositoryBinding{ID: "module_selections", Owner: "fons.control",
			Bind: func(context.Context, storage.Tx, string, json.RawMessage) (any, error) {
				bound.Store(true)
				return struct{}{}, nil
			},
		})
	})
	_, err := f.engine.Invoke(context.Background(), f.op(t, 1), payload("a", "0", "x"))
	code(t, err, "FORBIDDEN")
	if bound.Load() {
		t.Fatal("foreign factory was invoked despite owner mismatch")
	}
	if records, receipts := f.counts(t); records != 0 || receipts != 0 {
		t.Fatalf("foreign borrow wrote %d/%d", records, receipts)
	}
}

func TestReadAuthorizationIsRecheckedForEveryDependencyAtCommit(t *testing.T) {
	var revoked atomic.Bool
	f := setup(t, dependentCommand{Command: headless.NewCommand(), queryID: headless.QueryID, input: scope("b")}, func(o *core.Options) {
		o.Policy = func(_ context.Context, action string, target json.RawMessage) error {
			if revoked.Load() && action == "query" && string(target) == `{"record_id":"b"}` {
				return fault.New("FORBIDDEN", "test.query-revoked")
			}
			return nil
		}
		o.Checkpoint = func(_ context.Context, stage string) error {
			if stage == "after-plan" {
				revoked.Store(true)
			}
			return nil
		}
	})
	_, err := f.engine.Invoke(context.Background(), f.op(t, 1), payload("a", "0", "x"))
	code(t, err, "FORBIDDEN")
	if records, receipts := f.counts(t); records != 0 || receipts != 0 {
		t.Fatalf("revoked dependency wrote %d/%d", records, receipts)
	}
}

func TestBorrowedWriterExpiresBeforeHostWritesTheReceipt(t *testing.T) {
	var writer headless.RecordWriter
	checked := false
	f := setup(t, repositoryProbeCommand{Command: headless.NewCommand(), probe: func(r core.TxRepositories) error {
		capability, err := r.Repository(headless.ModuleID, headless.RepositoryID)
		if err == nil {
			writer = capability.(headless.RecordWriter)
		}
		return err
	}}, func(o *core.Options) {
		o.Checkpoint = func(ctx context.Context, stage string) error {
			if stage != "before-commit" {
				return nil
			}
			checked = true
			_, err := writer.Put(context.Background(), headless.RecordMutation{RecordID: "a", Text: "late-write", ExpectedRevision: 1}, "escaped-write")
			if !errors.Is(err, storage.ErrTransactionClosed) {
				return fmt.Errorf("writer outlived Command.Commit callback: %v", err)
			}
			return nil
		}
	})
	result, err := f.engine.Invoke(context.Background(), f.op(t, 1), payload("a", "0", "first"))
	if err != nil {
		t.Fatal(err)
	}
	if !checked {
		t.Fatal("missing in-transaction positive checkpoint")
	}
	checkValue(t, result, "FIRST", "1")
	value, err := f.engine.Query(context.Background(), scope("a"))
	if err != nil {
		t.Fatal(err)
	}
	checkValue(t, core.Result{Value: value}, "FIRST", "1")
	if records, receipts := f.counts(t); records != 1 || receipts != 1 {
		t.Fatalf("borrow expiry changed %d/%d", records, receipts)
	}
}
