package lifecycle

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"sync"
)

type Module interface {
	Register(Registrar) error
	Start(context.Context, Runtime) error
	Stop(context.Context) error
}

type ServiceDeclaration struct{ ID, Version string }
type Dependency struct {
	ServiceID, Version string
	Optional           bool
	Degradation        string
}
type Registrar interface {
	Service(ServiceDeclaration) error
	Dependency(Dependency) error
}
type Runtime interface {
	Scope() *Scope
	Generation() string
	MissingOptional() []string
}
type Definition struct {
	ID       string
	Required bool
	Module   Module
}
type Observation struct {
	ModuleID   string `json:"module_id"`
	Generation string `json:"generation,omitempty"`
	State      string `json:"state"`
	Desired    bool   `json:"desired"`
	Required   bool   `json:"required"`
	Error      string `json:"error,omitempty"`
}

var (
	ErrDependencyBlocked = errors.New("DEPENDENCY_BLOCKED")
	ErrNeedsRestart      = errors.New("NEEDS_RESTART")
)

type declaration struct {
	services     []ServiceDeclaration
	dependencies []Dependency
	err          error
}

func (d *declaration) Service(s ServiceDeclaration) error {
	if s.ID == "" || s.Version == "" {
		d.err = errors.New("service requires ID and version")
		return d.err
	}
	d.services = append(d.services, s)
	return nil
}
func (d *declaration) Dependency(dep Dependency) error {
	if dep.ServiceID == "" || dep.Version == "" || dep.Optional && dep.Degradation == "" {
		d.err = errors.New("dependency requires ID/version and optional degradation")
		return d.err
	}
	d.dependencies = append(d.dependencies, dep)
	return nil
}

type instance struct {
	scope           *Scope
	generation      string
	missingOptional []string
	startDone       chan struct{}
	startErr        error
	stopOnce        sync.Once
	stopDone        chan struct{}
	stopErr         error
}

func (i *instance) Scope() *Scope             { return i.scope }
func (i *instance) Generation() string        { return i.generation }
func (i *instance) MissingOptional() []string { return append([]string(nil), i.missingOptional...) }

type entry struct {
	def         Definition
	decl        declaration
	observation Observation
	current     *instance
}

// Manager serializes lifecycle mutations. Snapshot may be read concurrently.
// Persistence and business admission belong to the Host; these observations are
// process facts, never restored runtime instances from durable ready rows.
type Manager struct {
	op           chan struct{}
	mu           sync.RWMutex
	entries      map[string]*entry
	providers    map[string]string
	dependencies map[string][]string
	order        []string
	parent       context.Context
}

func New(definitions []Definition) (*Manager, error) {
	m := &Manager{op: make(chan struct{}, 1), entries: map[string]*entry{}, providers: map[string]string{}, dependencies: map[string][]string{}}
	m.op <- struct{}{}
	for _, def := range definitions {
		if def.ID == "" || def.Module == nil {
			return nil, errors.New("module requires ID and implementation")
		}
		if _, exists := m.entries[def.ID]; exists {
			return nil, fmt.Errorf("duplicate module %s", def.ID)
		}
		e := &entry{def: def, observation: Observation{ModuleID: def.ID, State: "stopped", Desired: true, Required: def.Required}}
		if err := def.Module.Register(&e.decl); err != nil {
			return nil, fmt.Errorf("register %s: %w", def.ID, err)
		}
		if e.decl.err != nil {
			return nil, fmt.Errorf("register %s: %w", def.ID, e.decl.err)
		}
		m.entries[def.ID] = e
		for _, service := range e.decl.services {
			if old, exists := m.providers[service.ID]; exists {
				return nil, fmt.Errorf("duplicate service %s from %s and %s", service.ID, old, def.ID)
			}
			m.providers[service.ID] = def.ID
		}
	}
	for id, e := range m.entries {
		seen := map[string]bool{}
		for _, dep := range e.decl.dependencies {
			owner, exists := m.providers[dep.ServiceID]
			if !exists {
				if dep.Optional {
					continue
				}
				return nil, fmt.Errorf("%w: %s missing service %s", ErrDependencyBlocked, id, dep.ServiceID)
			}
			for _, service := range m.entries[owner].decl.services {
				if service.ID == dep.ServiceID && service.Version != dep.Version {
					return nil, fmt.Errorf("UNSUPPORTED_VERSION: %s requires %s@%s, provider has %s", id, dep.ServiceID, dep.Version, service.Version)
				}
			}
			if !seen[owner] {
				m.dependencies[id] = append(m.dependencies[id], owner)
				seen[owner] = true
			}
		}
		sort.Strings(m.dependencies[id])
	}
	remaining := map[string]bool{}
	for id := range m.entries {
		remaining[id] = true
	}
	for len(remaining) > 0 {
		var layer []string
		for id := range remaining {
			ready := true
			for _, dep := range m.dependencies[id] {
				if remaining[dep] {
					ready = false
					break
				}
			}
			if ready {
				layer = append(layer, id)
			}
		}
		if len(layer) == 0 {
			return nil, errors.New("dependency cycle")
		}
		sort.Strings(layer)
		m.order = append(m.order, layer...)
		for _, id := range layer {
			delete(remaining, id)
		}
	}
	return m, nil
}

func (m *Manager) Snapshot() []Observation {
	m.mu.RLock()
	defer m.mu.RUnlock()
	result := make([]Observation, 0, len(m.order))
	for _, id := range m.order {
		result = append(result, m.entries[id].observation)
	}
	return result
}
func (m *Manager) observe(e *entry, state string, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e.observation.State = state
	e.observation.Error = ""
	if err != nil {
		e.observation.Error = err.Error()
	}
	if e.current != nil {
		e.observation.Generation = e.current.generation
	}
}

func (m *Manager) Start(ctx context.Context) error {
	if err := m.acquire(ctx); err != nil {
		return err
	}
	defer m.release()
	if m.parent == nil {
		m.parent = ctx
	}
	var failures []error
	for _, id := range m.order {
		e := m.entries[id]
		if !e.observation.Desired || e.observation.State == "ready" {
			continue
		}
		if err := m.start(ctx, e); err != nil && e.def.Required {
			failures = append(failures, fmt.Errorf("%s: %w", id, err))
		}
	}
	if err := ctx.Err(); err != nil {
		failures = append(failures, err)
	}
	return errors.Join(failures...)
}

func (m *Manager) start(ctx context.Context, e *entry) error {
	if err := ctx.Err(); err != nil {
		m.observe(e, "blocked", err)
		return err
	}
	if e.current != nil {
		return fmt.Errorf("%w: %s still owns an instance", ErrNeedsRestart, e.def.ID)
	}
	var missing []string
	for _, dep := range e.decl.dependencies {
		owner, exists := m.providers[dep.ServiceID]
		if exists && m.entries[owner].observation.State == "ready" {
			continue
		}
		if dep.Optional {
			missing = append(missing, dep.ServiceID)
			continue
		}
		err := fmt.Errorf("%w: service %s is not ready", ErrDependencyBlocked, dep.ServiceID)
		m.observe(e, "blocked", err)
		return err
	}
	var bytes [16]byte
	if _, err := rand.Read(bytes[:]); err != nil {
		m.observe(e, "failed", err)
		return err
	}
	i := &instance{scope: newScope(m.parent), generation: hex.EncodeToString(bytes[:]), missingOptional: missing, startDone: make(chan struct{}), stopDone: make(chan struct{})}
	e.current = i
	m.observe(e, "preparing", nil)
	go func() { i.startErr = e.def.Module.Start(ctx, i); close(i.startDone) }()
	select {
	case <-i.startDone:
		if i.startErr == nil {
			m.observe(e, "ready", nil)
			return nil
		}
		startErr := i.startErr
		if cleanupErr := m.stop(ctx, e); cleanupErr != nil {
			return errors.Join(startErr, cleanupErr)
		}
		m.observe(e, "failed", startErr)
		return startErr
	case <-ctx.Done():
		i.scope.cancel()
		m.observe(e, "needs-restart", ctx.Err())
		return ctx.Err()
	}
}

func (m *Manager) Stop(ctx context.Context) error {
	if err := m.acquire(ctx); err != nil {
		return err
	}
	defer m.release()
	return m.stopSet(ctx, nil)
}
func (m *Manager) stopSet(ctx context.Context, selected map[string]bool) error {
	retained := map[string]bool{}
	var failures []error
	var retain func(string)
	retain = func(id string) {
		for _, dep := range m.dependencies[id] {
			if !retained[dep] {
				retained[dep] = true
				retain(dep)
			}
		}
	}
	for n := len(m.order) - 1; n >= 0; n-- {
		id := m.order[n]
		e := m.entries[id]
		if selected != nil && !selected[id] {
			continue
		}
		if e.current == nil {
			continue
		}
		if retained[id] {
			err := fmt.Errorf("%w: %s retained by a live dependent", ErrNeedsRestart, id)
			m.observe(e, "needs-restart", err)
			failures = append(failures, err)
			continue
		}
		if err := m.stop(ctx, e); err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", id, err))
			retain(id)
		}
	}
	return errors.Join(failures...)
}
func (m *Manager) stop(ctx context.Context, e *entry) error {
	i := e.current
	if i == nil {
		m.observe(e, "stopped", nil)
		return nil
	}
	m.observe(e, "draining", nil)
	i.scope.cancelWork()
	select {
	case <-i.startDone:
	case <-ctx.Done():
		m.observe(e, "needs-restart", ctx.Err())
		return ctx.Err()
	}
	i.stopOnce.Do(func() { go func() { i.stopErr = e.def.Module.Stop(ctx); close(i.stopDone) }() })
	select {
	case <-i.stopDone:
	case <-ctx.Done():
		m.observe(e, "needs-restart", ctx.Err())
		return ctx.Err()
	}
	cleanupErr := i.scope.Close(ctx)
	err := errors.Join(i.stopErr, cleanupErr)
	if err != nil {
		m.observe(e, "needs-restart", err)
		return err
	}
	e.current = nil
	m.observe(e, "stopped", nil)
	return nil
}

// Disable validates the complete dependent impact set before changing desired
// state. The Host must close admission and persist its CAS before calling it.
func (m *Manager) Disable(ctx context.Context, id string, cascade bool) error {
	if err := m.acquire(ctx); err != nil {
		return err
	}
	defer m.release()
	if _, ok := m.entries[id]; !ok {
		return fmt.Errorf("unknown module %s", id)
	}
	selected := map[string]bool{id: true}
	for changed := true; changed; {
		changed = false
		for candidate, e := range m.entries {
			if selected[candidate] || !e.observation.Desired {
				continue
			}
			for _, dep := range e.decl.dependencies {
				owner := m.providers[dep.ServiceID]
				if selected[owner] {
					if !cascade {
						return fmt.Errorf("%w: %s references %s", ErrDependencyBlocked, candidate, owner)
					}
					selected[candidate] = true
					changed = true
					break
				}
			}
		}
	}
	m.mu.Lock()
	for member := range selected {
		m.entries[member].observation.Desired = false
	}
	m.mu.Unlock()
	return m.stopSet(ctx, selected)
}

func (m *Manager) Enable(ctx context.Context, id string) error {
	if err := m.acquire(ctx); err != nil {
		return err
	}
	defer m.release()
	e, ok := m.entries[id]
	if !ok {
		return fmt.Errorf("unknown module %s", id)
	}
	m.mu.Lock()
	e.observation.Desired = true
	m.mu.Unlock()
	if e.observation.State == "ready" {
		return nil
	}
	if m.parent == nil {
		m.parent = ctx
	}
	return m.start(ctx, e)
}

func (m *Manager) acquire(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case <-m.op:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (m *Manager) release() { m.op <- struct{}{} }
