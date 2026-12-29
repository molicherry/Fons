//go:build fons_wasm

package plugin

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"fons.dev/fons/internal/control"
	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/jsonwire"
	"fons.dev/fons/internal/plugin/artifact"
	"fons.dev/fons/internal/plugin/wasm"
	"fons.dev/fons/internal/storage"
)

// Management mutations use the Host's single coordinator. Business calls
// retain immutable views without locking the coordinator during computation.
type Manager struct {
	repo     control.ProcessorRepository
	spec     Spec
	root     string
	engine   *core.Engine
	host     *wasm.Host
	live     atomic.Pointer[view]
	recovery bool
}
type prepared struct {
	program                        *wasm.Program
	contribution                   string
	queries, mayPlan, configurable bool
}
type view struct {
	registry  control.Registry
	providers map[string]*prepared
	observed  map[string]control.PluginObservation
	builtin   string
}

func New(repo control.ProcessorRepository, root string, spec Spec) *Manager {
	return &Manager{repo: repo, root: root, spec: spec, host: wasm.NewHost()}
}

func (v *view) ready() error {
	if v == nil {
		return fault.New("NOT_READY", "plugin.view")
	}
	for _, id := range v.registry.Binding.Providers {
		if id == v.builtin {
			continue
		}
		o := v.observed[id]
		if o.ErrorCode == "FORBIDDEN" {
			return denied()
		}
		if v.providers[id] == nil || o.State != "ready" {
			return fault.New("DEPENDENCY_BLOCKED", "plugin.provider")
		}
	}
	return nil
}

// Retire only replaced programs. Reusing a prepared release across a grant or
// binding change never shares guest memory, query handles, or authorization.
func (v *view) retireExcept(ctx context.Context, keep *view, disabled string) error {
	if v == nil {
		return nil
	}
	var pending []<-chan struct{}
	for id, p := range v.providers {
		if id == disabled {
			pending = append(pending, p.program.Disable())
		} else if keep == nil || p != keep.providers[id] {
			pending = append(pending, p.program.Retire())
		}
	}
	for _, done := range pending {
		select {
		case <-done:
		case <-ctx.Done():
			return fault.New("NOT_READY", "plugin.drain-timeout")
		}
	}
	return nil
}

func (m *Manager) load(ctx context.Context, p control.Plugin, releases []control.Release) (*artifact.Bundle, error) {
	for _, r := range releases {
		if r.PluginID == p.ID && r.Release == p.Release {
			return LoadRelease(ctx, m.spec.Profile, m.root, r)
		}
	}
	return nil, fault.New("NOT_FOUND", "plugin.release")
}

func (m *Manager) prepareOne(ctx context.Context, p control.Plugin, prev *view, releases []control.Release) (*prepared, error) {
	if prev != nil {
		old := prev.registry.Plugins[p.ID]
		if current := prev.providers[p.ID]; current != nil && old.Revision == p.Revision && old.Release == p.Release {
			if current.queries && len(p.Grants) == 0 {
				return nil, denied()
			}
			if !current.configurable && !emptyConfig(p.Config) {
				return nil, invalidChange()
			}
			return current, nil
		}
	}
	b, err := m.load(ctx, p, releases)
	if err != nil {
		return nil, err
	}
	if b.Queries && len(p.Grants) == 0 {
		return nil, denied()
	}
	if err = ValidateSelection(p, b); err != nil {
		return nil, err
	}
	code, err := m.host.CompileRelease(ctx, b.Release, b.Module)
	if err != nil {
		return nil, err
	}
	return &prepared{code, b.ContributionID, b.Queries, b.MayPlan, b.Configurable}, nil
}

func (m *Manager) prepare(ctx context.Context, state control.Registry, prev *view, c change) (candidate *view, err error) {
	if err := ValidateRegistry(m.spec, state); err != nil {
		return nil, err
	}
	releases, err := m.repo.Releases(ctx)
	if err != nil {
		return nil, err
	}
	if c.Action == "upgrade" {
		// A cached program cannot prove that the prior release is recoverable.
		if _, err = m.load(ctx, prev.registry.Plugins[c.PluginID], releases); err != nil {
			return nil, err
		}
	}
	v := &view{state, map[string]*prepared{}, map[string]control.PluginObservation{}, m.spec.Profile.Builtin}
	defer func() {
		if err != nil {
			_ = v.retireExcept(context.Background(), prev, "")
		}
	}()
	ids := make([]string, 0, len(state.Plugins))
	for id := range state.Plugins {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		p := state.Plugins[id]
		o := control.PluginObservation{Generation: rand.Text(), State: "stopped"}
		if id == c.PluginID && c.Action == "configure" {
			b, e := m.load(ctx, p, releases)
			if e != nil {
				return nil, e
			}
			if e = ValidateSelection(p, b); e != nil {
				return nil, e
			}
		}
		if p.Desired == "enabled" && !m.recovery {
			instance, e := m.prepareOne(ctx, p, prev, releases)
			if ctx.Err() != nil {
				if instance != nil {
					v.providers[id] = instance
				}
				return nil, ctx.Err()
			}
			if e != nil {
				// Revoking a required grant is valid. Keep the binding, block its
				// execution, and never skip this provider or fall back to another.
				if c.PluginID == id && (c.Action == "activate" || c.Action == "upgrade" || c.Action == "rollback") {
					return nil, e
				}
				o.State, o.ErrorCode = "blocked", fault.Public(e).Code
			} else {
				v.providers[id] = instance
				o.State = "ready"
				o.ContributionID = instance.contribution
				if prev != nil && instance == prev.providers[id] {
					o.Generation = prev.observed[id].Generation
				}
			}
		}
		v.observed[id] = o
	}
	if c.Action == "bind" {
		if err = v.ready(); err != nil {
			return nil, err
		}
	}
	return v, nil
}

func (m *Manager) Start(ctx context.Context, engine *core.Engine, recovery bool) error {
	m.engine, m.recovery = engine, recovery
	state, err := m.repo.Registry(ctx, nil)
	if err != nil {
		return err
	}
	v, err := m.prepare(ctx, state, nil, change{})
	if err != nil {
		return err
	}
	m.live.Store(v)
	if err = m.repo.ObservePlugins(ctx, state, v.observed); err != nil {
		return err
	}
	if recovery {
		return nil
	}
	return m.reconcile(ctx, v)
}

func (m *Manager) Close(ctx context.Context) error {
	v := m.live.Swap(nil)
	if v == nil {
		return nil
	}
	if err := v.retireExcept(ctx, nil, ""); err != nil {
		return err
	}
	if _, blocked := m.engine.AdmissionState(); blocked {
		// The durable selection may already differ from this generation.
		return nil
	}
	stopped := map[string]control.PluginObservation{}
	for id, o := range v.observed {
		o.State, o.ErrorCode = "stopped", ""
		stopped[id] = o
	}
	return m.repo.ObservePlugins(ctx, v.registry, stopped)
}

// Only the current durable choice can complete a control operation interrupted
// between the desired commit and runtime publication.
func (m *Manager) reconcile(ctx context.Context, v *view) error {
	ops, err := m.repo.PendingOperations(ctx)
	if err != nil {
		return err
	}
	for _, op := range ops {
		if !strings.HasPrefix(op.Kind, "plugin.") {
			continue
		}
		p, ok := v.registry.Plugins[op.TargetID]
		var applied bool
		if op.Step == "desired-committed" {
			switch op.Kind {
			case "plugin.install":
				applied = ok
			case "plugin.activate":
				applied = ok && p.Revision == op.ExpectedRevision+1 && v.observed[p.ID].State == "ready"
			case "plugin.upgrade", "plugin.rollback":
				var target control.ReleaseSwitch
				applied = ok && jsonwire.StrictDecode(op.Target, &target) == nil && target.PluginID == p.ID &&
					p.Revision == op.ExpectedRevision+1 && p.Release == target.To && v.observed[p.ID].State == "ready"
			case "plugin.disable":
				applied = ok && p.Revision == op.ExpectedRevision+1 && p.Desired == "disabled"
			case "plugin.configure":
				applied = ok && p.ConfigRevision == op.ExpectedRevision+1
			case "plugin.grant":
				applied = ok && p.GrantRevision == op.ExpectedRevision+1
			case "plugin.bind":
				applied = v.registry.Binding.Revision == op.ExpectedRevision+1 && v.ready() == nil
			}
		}
		if applied {
			_, err = m.repo.FinishOperation(ctx, op.OperationID, "succeeded", "reconciled-current-view", "")
		} else {
			_, err = m.repo.FinishOperation(ctx, op.OperationID, "failed", "recovery-not-effective", "NOT_READY")
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (m *Manager) Ready() bool {
	ready, _ := m.engine.AdmissionState()
	return ready && !m.recovery && m.live.Load().ready() == nil
}

func (m *Manager) Status(ctx context.Context) (any, error) {
	var result any
	// Read-only management remains available during recovery even with business
	// admission closed. Serialize the registry and the release inventory.
	err := m.engine.Exclusive(ctx, func(ctx context.Context) error {
		v := m.live.Load()
		if v == nil {
			return fault.New("NOT_READY", "plugin.view")
		}
		releases, err := m.repo.Releases(ctx)
		if err != nil {
			return err
		}
		registry, observed := v.registry, v.observed
		ready, blocked := m.engine.AdmissionState()
		if blocked {
			registry, err = m.repo.Registry(ctx, nil)
			if err != nil {
				return err
			}
			observed = map[string]control.PluginObservation{}
		}
		result = map[string]any{"binding": registry.Binding, "plugins": registry.Plugins, "observations": observed,
			"releases": releases, "ready": ready && !m.recovery && v.ready() == nil, "needs_restart": blocked}
		return nil
	})
	return result, err
}

func unknown(err error) bool {
	return errors.Is(err, storage.ErrCommitUnknown) || errors.Is(err, storage.ErrOwnershipLost)
}

func (m *Manager) finish(id, state, step, code string) (control.Operation, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var op control.Operation
	err := m.engine.Exclusive(ctx, func(ctx context.Context) error {
		var e error
		op, e = m.repo.FinishOperation(ctx, id, state, step, code)
		return e
	})
	if err != nil {
		m.engine.Block()
		return op, errors.Join(storage.ErrCommitUnknown, err)
	}
	return op, err
}

// Apply is called under the Host coordinator, shared with module operations.
// File I/O and compilation happen outside both the commit gate and SQL.
func (m *Manager) Apply(ctx context.Context, raw json.RawMessage) (control.Operation, error) {
	var zero control.Operation
	c, op, err := m.parse(raw)
	if err != nil {
		return zero, err
	}
	prev := m.live.Load()
	if _, blocked := m.engine.AdmissionState(); prev == nil || blocked {
		return zero, fault.New("NOT_READY", "plugin.view")
	}
	existing, err := m.repo.Operation(ctx, c.OperationID)
	if err == nil {
		if existing.Digest != op.Digest || existing.Kind != "plugin."+c.Action || existing.TargetID != op.Target {
			return zero, fault.New("CONFLICT", "operation.digest")
		}
		return existing, nil
	}
	if fault.Public(err).Code != "NOT_FOUND" {
		return zero, err
	}
	if m.recovery && !(c.Action == "disable" || c.Action == "grant" && len(c.Grants) == 0 || c.Action == "bind" && len(c.Providers) == 1 && c.Providers[0] == prev.builtin) {
		return zero, fault.New("NOT_READY", "plugin.recovery")
	}
	next, err := m.project(prev.registry, c, op)
	if err != nil {
		return zero, err
	}
	if c.Action == "upgrade" && prev.observed[c.PluginID].State != "ready" {
		return zero, fault.New("NOT_READY", "plugin.upgrade-source")
	}
	if c.Action == "install" {
		b, e := artifact.Read(ctx, m.spec.Profile, c.PluginID, c.Release, c.Directory)
		if e != nil {
			return zero, e
		}
		if e = b.Publish(ctx, m.spec.Profile, m.root); e != nil {
			return zero, e
		}
		op.Release = &control.Release{PluginID: b.ID, Release: b.Release, Version: b.Version, Manifest: string(b.Manifest), Integrity: string(b.Integrity)}
	}
	if err = m.engine.Exclusive(ctx, func(ctx context.Context) error { return m.repo.StagePlugin(ctx, op) }); err != nil {
		if unknown(err) {
			m.engine.Block()
		}
		return zero, err
	}
	candidate, err := m.prepare(ctx, next, prev, c)
	published := false
	if err == nil {
		err = m.engine.Exclusive(ctx, func(ctx context.Context) error {
			if _, blocked := m.engine.AdmissionState(); blocked {
				return storage.ErrOwnershipLost
			}
			if m.live.Load() != prev {
				return conflict()
			}
			if e := m.repo.ApplyPlugin(ctx, op, next); e != nil {
				if unknown(e) {
					m.engine.Block()
				}
				return e
			}
			// Never reopen admission on an unconfirmed post-CAS installation.
			m.live.Store(candidate)
			published = true
			if e := m.repo.ObservePlugins(ctx, next, candidate.observed); e != nil {
				m.engine.Block()
				return errors.Join(storage.ErrCommitUnknown, e)
			}
			return nil
		})
	}
	if !published {
		_ = candidate.retireExcept(context.Background(), prev, "")
		if unknown(err) {
			m.engine.Block()
			return zero, err
		}
		failed, e := m.finish(c.OperationID, "failed", "desired-not-applied", fault.Public(err).Code)
		if e != nil {
			return zero, e
		}
		return failed, err
	}
	drain, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	disabled := ""
	if err == nil && c.Action == "disable" {
		disabled = c.PluginID
	}
	if e := prev.retireExcept(drain, candidate, disabled); e != nil {
		m.engine.Block()
		return zero, errors.Join(storage.ErrCommitUnknown, e)
	}
	if err != nil {
		return zero, err
	}
	return m.finish(c.OperationID, "succeeded", "runtime-installed", "")
}

// Compare only participating providers. Installing an unrelated release
// cannot invalidate an in-flight command. A revision ABA still fails.
func sameChain(a, b control.Registry) bool {
	if a.Binding.Revision != b.Binding.Revision || a.Binding.Mode != b.Binding.Mode || a.Binding.ExtensionID != b.Binding.ExtensionID ||
		a.Binding.Version != b.Binding.Version || len(a.Binding.Providers) != len(b.Binding.Providers) {
		return false
	}
	for i, id := range a.Binding.Providers {
		if b.Binding.Providers[i] != id {
			return false
		}
		x, y := a.Plugins[id], b.Plugins[id]
		if x.Revision != y.Revision || x.Release != y.Release || x.Desired != y.Desired || x.GrantRevision != y.GrantRevision || x.ConfigRevision != y.ConfigRevision {
			return false
		}
		if x.ID != "" {
			ax, e1 := jsonwire.Digest(x)
			by, e2 := jsonwire.Digest(y)
			if e1 != nil || e2 != nil || ax != by {
				return false
			}
		}
	}
	return true
}
