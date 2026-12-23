//go:build fons_wasm

package plugin

import (
	"context"
	"crypto/rand"
	"encoding/json"

	"fons.dev/fons/internal/control"
	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/plugin/wasm"
	"fons.dev/fons/internal/storage"
)

func stale() error { return fault.New("STALE_PLAN", "plugin.chain") }

// Called under short shared admission or the command's commit gate.
func (m *Manager) current(pinned *view) error {
	live := m.live.Load()
	if live == nil {
		return stale()
	}
	if live == pinned {
		return nil
	}
	if !sameChain(live.registry, pinned.registry) {
		return stale()
	}
	for _, id := range pinned.registry.Binding.Providers {
		if pinned.observed[id].Generation != live.observed[id].Generation {
			return stale()
		}
	}
	return live.ready()
}

// Process never hands a guest the Host's trusted identity, read session,
// target transaction, or authorization token. Each step sees only validated
// output of the preceding step and the owner's projection of the snapshot.
func (m *Manager) Process(ctx context.Context, controlView control.View, reads core.ReadServices, target, input, snapshot json.RawMessage) (json.RawMessage, core.PlanCheck, error) {
	var pinned *view
	err := m.engine.WithAdmission(ctx, func(context.Context) error {
		pinned = m.live.Load()
		if err := pinned.ready(); err != nil {
			return err
		}
		if controlView.BindingRevision != pinned.registry.Binding.Revision {
			return stale()
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	b := pinned.registry.Binding
	admit := func(ctx context.Context) error {
		return m.engine.WithAdmission(ctx, func(context.Context) error { return m.current(pinned) })
	}
	for i, id := range b.Providers {
		if err = ctx.Err(); err != nil {
			return nil, nil, err
		}
		var result json.RawMessage
		var plan *wasm.Plan
		if id == pinned.builtin {
			result, err = m.spec.Builtin(input)
		} else {
			p := pinned.registry.Plugins[id]
			provider := pinned.providers[id]
			req := wasm.Request{ABI: wasm.ABI, InvocationID: rand.Text(), Provider: wasm.Provider{ID: id, Release: p.Release, Generation: pinned.observed[id].Generation},
				Contract: m.spec.Profile.Extension, BindingRevision: b.Revision, ConfigRevision: p.ConfigRevision, Input: input, Snapshot: snapshot, Config: p.Config}
			query := func(ctx context.Context, name, version string, raw json.RawMessage) (json.RawMessage, error) {
				var value json.RawMessage
				e := m.engine.WithAdmission(ctx, func(ctx context.Context) error {
					if e := m.current(pinned); e != nil {
						return e
					}
					if !provider.queries || len(p.Grants) != 1 {
						return denied()
					}
					g := p.Grants[0]
					if g.QueryID != name || g.Version != version || !m.spec.Allows(g, target, raw) {
						return denied()
					}
					// ReadServices retains the caller's context, checks the owner
					// policy and captures the actual read independently of the plan.
					var e error
					value, e = reads.Query(ctx, name, raw)
					return e
				})
				return value, e
			}
			out, e := provider.program.Invoke(ctx, req, admit, query)
			if e != nil {
				return nil, nil, e
			}
			result, plan = out.Result, out.Plan
			if plan != nil && (!provider.mayPlan || plan.Contract != m.spec.Profile.Plan || i != len(b.Providers)-1) {
				return nil, nil, fault.New("INVALID_ARGUMENT", "plugin.unexpected-plan")
			}
		}
		if err != nil {
			return nil, nil, err
		}
		if err = m.spec.Validate(snapshot, result, plan); err != nil {
			return nil, nil, err
		}
		input = result
	}
	check := func(ctx context.Context, tx storage.Tx) error {
		if err := m.current(pinned); err != nil {
			return err
		}
		actual, err := m.repo.Registry(ctx, tx)
		if err != nil {
			return err
		}
		if !sameChain(pinned.registry, actual) {
			return stale()
		}
		return nil
	}
	return input, check, nil
}
