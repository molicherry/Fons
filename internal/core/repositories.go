package core

import (
	"bytes"
	"context"
	"encoding/json"
	"sort"
	"sync"
	"sync/atomic"

	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/jsonwire"
	"fons.dev/fons/internal/storage"
)

// ReadServices exposes registered owner queries, never a SQL transaction. The
// Host retains each actual constraining read independently of the returned plan.
type ReadServices interface {
	Query(context.Context, string, json.RawMessage) (json.RawMessage, error)
}

// TxRepositories borrows only the repositories granted to this command owner.
// Repository implementations are composed by the application, not supplied by
// a command or request. The returned domain interface must not expose raw SQL.
type TxRepositories interface {
	Repository(owner, id string) (any, error)
}

// QueryBinding is a trusted owner query registration. Read must return bounded,
// deterministic evidence including revisions or equivalent predicate protection.
// Absence must be represented in a successful result rather than as a missing
// dependency. Validate resolves the normalized input and authorization target.
type QueryBinding struct {
	ID, Owner string
	Validate  func(json.RawMessage) (json.RawMessage, json.RawMessage, error)
	Read      func(context.Context, storage.Tx, string, json.RawMessage) (json.RawMessage, error)
}

// RepositoryBinding is a trusted composition factory. target is the validated
// command resource scope; the domain repository must limit writes to that scope.
type RepositoryBinding struct {
	ID, Owner string
	Bind      func(context.Context, storage.Tx, string, json.RawMessage) (any, error)
}

const (
	maxReadCalls       = 64
	maxQueryBytes      = 64 * 1024
	maxDependencyBytes = 1024 * 1024
)

func (e *Engine) registerRepositories() error {
	e.queries = make(map[string]QueryBinding, len(e.opts.Queries))
	for _, binding := range e.opts.Queries {
		if binding.ID == "" || binding.Owner == "" || binding.Validate == nil || binding.Read == nil {
			return fault.New("INVALID_ARGUMENT", "query.registration")
		}
		if _, exists := e.queries[binding.ID]; exists {
			return fault.New("INVALID_ARGUMENT", "query.duplicate")
		}
		e.queries[binding.ID] = binding
	}
	e.repositories = make(map[string]RepositoryBinding, len(e.opts.Repositories))
	for _, binding := range e.opts.Repositories {
		if binding.ID == "" || binding.Owner == "" || binding.Bind == nil {
			return fault.New("INVALID_ARGUMENT", "repository.registration")
		}
		if _, exists := e.repositories[binding.ID]; exists {
			return fault.New("INVALID_ARGUMENT", "repository.duplicate")
		}
		e.repositories[binding.ID] = binding
	}
	return nil
}

type readDependency struct {
	query                   QueryBinding
	input, target, evidence json.RawMessage
}

// A session serializes reads and closes before computation returns to the Host.
// Commands cannot retain a session to add dependencies during or after commit.
type readSession struct {
	engine       *Engine
	ctx          context.Context
	mu           sync.Mutex
	closed       bool
	failure      error
	calls, bytes int
	dependencies map[string]readDependency
}

func (e *Engine) newReadSession(ctx context.Context) *readSession {
	return &readSession{engine: e, ctx: ctx, dependencies: map[string]readDependency{}}
}

func boundedCanonical(raw json.RawMessage) (json.RawMessage, error) {
	if len(raw) > maxQueryBytes {
		return nil, fault.New("RESOURCE_EXHAUSTED", "query.bytes")
	}
	canonical, err := jsonwire.Canonical(raw)
	if err != nil {
		return nil, fault.New("INVALID_ARGUMENT", "query.value")
	}
	return canonical, nil
}

func (s *readSession) Query(caller context.Context, id string, raw json.RawMessage) (result json.RawMessage, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer func() {
		if err != nil && s.failure == nil {
			s.failure = err
		}
	}()
	if s.closed {
		return nil, fault.New("INVALID_ARGUMENT", "query.session-closed")
	}
	ctx, cancel := context.WithCancel(s.ctx)
	// Preserve the trusted session identity. Only propagate our own gate
	// marker so an owner callback cannot upgrade a shared import to control.
	if h, ok := caller.Value(gateContextKey{}).(heldGate); ok && h.engine == s.engine {
		ctx = context.WithValue(ctx, gateContextKey{}, h)
	}
	stop := context.AfterFunc(caller, cancel)
	defer func() { stop(); cancel() }()
	if err := caller.Err(); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s.calls >= maxReadCalls || len(raw) > maxQueryBytes {
		return nil, fault.New("RESOURCE_EXHAUSTED", "query.read-budget")
	}
	s.calls++
	query, ok := s.engine.queries[id]
	if !ok {
		return nil, fault.New("NOT_FOUND", "query.unregistered")
	}
	input, target, err := query.Validate(append(json.RawMessage(nil), raw...))
	if err != nil {
		return nil, err
	}
	input, err = boundedCanonical(input)
	if err != nil {
		return nil, err
	}
	target, err = boundedCanonical(target)
	if err != nil {
		return nil, err
	}
	if err = s.engine.authorize(ctx, "query", target); err != nil {
		return nil, err
	}
	err = s.engine.db.Read(ctx, func(ctx context.Context, tx storage.Tx) error {
		var e error
		result, e = query.Read(ctx, tx, s.engine.db.AppID(), input)
		return e
	})
	if err != nil {
		return nil, s.engine.storageError(err)
	}
	result, err = boundedCanonical(result)
	if err != nil {
		return nil, err
	}
	if err = s.engine.authorize(ctx, "result", target); err != nil {
		return nil, err
	}
	key := id + "\x00" + string(input)
	if previous, exists := s.dependencies[key]; exists {
		if !bytes.Equal(previous.evidence, result) {
			return nil, fault.New("CONFLICT", "plan.inconsistent-read")
		}
	} else {
		size := len(input) + len(target) + len(result)
		if size > maxDependencyBytes-s.bytes {
			return nil, fault.New("RESOURCE_EXHAUSTED", "plan.dependency-bytes")
		}
		s.bytes += size
		s.dependencies[key] = readDependency{query: query, input: input, target: target, evidence: result}
	}
	return append(json.RawMessage(nil), result...), nil
}

func (s *readSession) seal() ([]readDependency, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	keys := make([]string, 0, len(s.dependencies))
	for key := range s.dependencies {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	dependencies := make([]readDependency, 0, len(keys))
	for _, key := range keys {
		dependencies = append(dependencies, s.dependencies[key])
	}
	return dependencies, s.failure
}

func (e *Engine) validateDependencies(ctx context.Context, tx storage.Tx, dependencies []readDependency) error {
	for _, dependency := range dependencies {
		if err := e.authorize(ctx, "query", dependency.target); err != nil {
			return err
		}
		result, err := dependency.query.Read(ctx, tx, e.db.AppID(), dependency.input)
		if err != nil {
			return err
		}
		result, err = boundedCanonical(result)
		if err != nil {
			return err
		}
		if err = e.authorize(ctx, "result", dependency.target); err != nil {
			return err
		}
		if !bytes.Equal(dependency.evidence, result) {
			return fault.New("CONFLICT", "plan.read-dependency")
		}
	}
	return nil
}

type boundRepositories struct {
	engine *Engine
	ctx    context.Context
	tx     storage.Tx
	target json.RawMessage
	closed atomic.Bool
}

func (r *boundRepositories) Repository(owner, id string) (any, error) {
	if r.closed.Load() {
		return nil, fault.New("INVALID_ARGUMENT", "repository.scope-closed")
	}
	if owner != r.engine.decl.ModuleID {
		return nil, fault.New("FORBIDDEN", "repository.owner")
	}
	binding, ok := r.engine.repositories[id]
	if !ok || binding.Owner != owner {
		return nil, fault.New("FORBIDDEN", "repository.owner")
	}
	if err := r.engine.authorize(r.ctx, "command", r.target); err != nil {
		return nil, err
	}
	return binding.Bind(r.ctx, &repositoryTx{raw: r.tx, scope: r}, r.engine.db.AppID(), append(json.RawMessage(nil), r.target...))
}
