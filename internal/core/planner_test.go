package core_test

import (
	"context"
	"encoding/json"
	"testing"

	"fons.dev/fons/examples/headless"
	"fons.dev/fons/internal/control"
	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/fault"
)

func TestCustomPlanningRequiresCommitCheck(t *testing.T) {
	f := setup(t, nil, func(opts *core.Options) {
		opts.Planner = func(ctx context.Context, _ control.View, reads core.ReadServices, in core.Input) (any, core.PlanCheck, error) {
			p, err := headless.NewCommand().Plan(ctx, reads, in)
			return p, nil, err
		}
	})
	_, err := f.engine.Invoke(t.Context(), f.op(t, 1), payload("A", "0", "x"))
	code(t, err, "NOT_READY")
	if records, receipts := f.counts(t); records+receipts != 0 {
		t.Fatal("unchecked plan committed")
	}
}

func TestAdmittedQueryPreservesIdentityAndRejectsControlUpgrade(t *testing.T) {
	type identity struct{}
	var engine *core.Engine
	f := setup(t, nil, func(opts *core.Options) {
		opts.Policy = func(ctx context.Context, action string, _ json.RawMessage) error {
			if ctx.Value(identity{}) != "caller" {
				t.Fatal("read replaced session identity")
			}
			if action == "query" {
				return engine.Exclusive(ctx, func(context.Context) error {
					t.Fatal("read callback entered exclusive control")
					return nil
				})
			}
			return nil
		}
		opts.Planner = func(ctx context.Context, _ control.View, reads core.ReadServices, _ core.Input) (any, core.PlanCheck, error) {
			err := engine.WithAdmission(ctx, func(ctx context.Context) error {
				_, e := reads.Query(context.WithValue(ctx, identity{}, "other"), headless.QueryID, scope("A"))
				return e
			})
			return nil, nil, err
		}
	})
	engine = f.engine
	_, err := engine.Invoke(context.WithValue(t.Context(), identity{}, "caller"), f.op(t, 1), payload("A", "0", "x"))
	if fault.Public(err).Reason != "gate.nested-control" {
		t.Fatalf("expected immediate lock-order error, got %v", err)
	}
	if records, receipts := f.counts(t); records+receipts != 0 {
		t.Fatal("nested control wrote a fact")
	}
}
