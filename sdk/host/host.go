// Package host assembles trusted Go modules in a single local SQLite Host.
// It deliberately has no global registry, listener or default application.
package host

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"fons.dev/fons/internal/control"
	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/lifecycle"
	"fons.dev/fons/internal/local"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/storage/sqlite"
	fons "fons.dev/fons/sdk/go"
)

const scopeID = "deployment:go"

type Config struct {
	AppID, Database, SDK string
	// Revision is a positive application release number. Create requires an
	// absent file. UpgradeFrom names the previous executable's sha256:... pin,
	// on an offline copy, for exactly one forward revision.
	Revision    uint32
	Create      bool
	UpgradeFrom string
	Modules     []fons.Module
	// Both callbacks are required. They must be local, bounded and safe for
	// concurrent use, including rechecks during a short transaction.
	Authenticate func(context.Context) (fons.Principal, error)
	Authorize    func(context.Context, fons.Principal, fons.Action) error
}

// Host owns one fixed storage slot and all runtime generations in it.
type Host struct {
	lock              *local.Lock
	store             *orderedDB
	repo              *sqlite.ControlRepository
	manager           *lifecycle.Manager
	health            *moduleHealth
	started           *[]*module
	cancel            context.CancelFunc
	authenticate      func(context.Context) (fons.Principal, error)
	authorize         func(context.Context, fons.Principal, fons.Action) error
	commands          map[string]*core.Engine
	queries           map[string]*core.Engine
	mu                sync.Mutex
	active            sync.WaitGroup
	closing           bool
	slots, management chan struct{}
	done              chan struct{}
	closeErr          error
	committed         func(string, json.RawMessage)
	reset, interrupt  func()
}

func id() string {
	var b [16]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func public(err error, op string) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, storage.ErrCommitUnknown):
		err = fault.New("COMMIT_UNKNOWN", "assembly.storage")
	case errors.Is(err, storage.ErrOwnershipLost):
		err = fault.New("OWNERSHIP_LOST", "assembly.epoch")
	case errors.Is(err, local.ErrLocked):
		err = fault.New("CONFLICT", "assembly.slot")
	case errors.Is(err, storage.ErrMigration):
		err = unsupported("migration")
	}
	f := fault.Public(err)
	f.RequestID = id()
	if operationID.MatchString(op) {
		f.OperationID = op
	}
	return (*fons.Error)(f)
}

// Open validates the complete graph before touching storage. Cancellation of
// the startup context after a successful return does not stop module workers.
func Open(ctx context.Context, c Config) (*Host, error) {
	i, err := register(c)
	if err != nil {
		return nil, public(err, "")
	}
	h, err := open(ctx, c, i)
	return h, public(err, "")
}

func open(ctx context.Context, c Config, i *inventory) (*Host, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	lock, err := local.Acquire(c.Database)
	if err != nil {
		return nil, err
	}
	h := &Host{
		lock: lock, manager: i.manager, started: &i.started, health: &i.health, authenticate: c.Authenticate, authorize: c.Authorize,
		commands: map[string]*core.Engine{}, queries: map[string]*core.Engine{},
		slots: make(chan struct{}, 32), management: make(chan struct{}, 1), done: make(chan struct{}),
	}
	complete := false
	defer func() {
		if !complete {
			if h.cancel != nil && ctx.Err() != nil {
				go h.shutdown()
			} else {
				h.shutdown()
			}
		}
	}()
	if c.Create {
		if _, err := os.Stat(lock.Database()); !errors.Is(err, os.ErrNotExist) {
			return nil, fault.New("CONFLICT", "assembly.exists")
		}
	}
	db, err := sqlite.Open(ctx, lock.Database(), c.AppID, c.Create)
	if err != nil {
		return nil, err
	}
	h.store = &orderedDB{Database: db, write: make(chan struct{}, 1)}
	h.repo = sqlite.NewControl(h.store)
	if err = i.prepare(ctx, db, c); err != nil {
		return nil, err
	}
	if i.attach != nil {
		if err = i.attach(ctx, h); err != nil {
			return nil, err
		}
	}
	for _, v := range i.commands {
		opts := v.options(h.policy(v.ID))
		if h.committed != nil {
			opts.Checkpoint = func(ctx context.Context, point string) error {
				if point == "after-commit" {
					h.committed(v.ID, ctx.Value(invocationKey{}).(*invocation).target)
				}
				return nil
			}
		}
		e, err := core.NewEngine(h.store, h.repo, v, opts)
		if err != nil {
			return nil, err
		}
		h.commands[v.ID], h.queries[v.QueryID] = e, e
	}
	life, stop := context.WithCancel(context.Background())
	h.cancel = stop
	i.health.interrupt = h.interrupt
	detach := context.AfterFunc(ctx, stop)
	err = h.manager.Start(life)
	if !detach() || ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil || h.health.failed.Load() {
		return nil, fault.New("DEPENDENCY_BLOCKED", "assembly.start")
	}
	if err = h.observe(ctx); err != nil {
		return nil, err
	}
	for _, e := range h.commands {
		e.SetReady(true)
		if ready, _ := e.AdmissionState(); !ready {
			return nil, fault.New("NOT_READY", "assembly.engine")
		}
	}
	if err := h.check(ctx); err != nil {
		return nil, err
	}
	complete = true
	return h, nil
}

func (h *Host) observe(ctx context.Context) error {
	rows, err := h.repo.Modules(ctx)
	if err != nil {
		return err
	}
	byID := map[string]control.Module{}
	for _, m := range rows {
		byID[m.ID] = m
	}
	for _, s := range h.manager.Snapshot() {
		m := byID[s.ModuleID]
		o := control.Observation{ModuleID: s.ModuleID, Generation: s.Generation, HostEpoch: h.store.Ownership().HostEpoch, State: s.State, SelectionRevision: m.Revision, ConfigRevision: m.ConfigRevision}
		if o.Generation == "" {
			o.Generation = id()
		}
		if m.Observation != nil && m.Observation.HostEpoch == o.HostEpoch {
			o.ExpectedGeneration = m.Observation.Generation
		}
		if s.Error != "" {
			o.ErrorCode = "DEPENDENCY_BLOCKED"
		}
		if err = h.repo.Observe(ctx, o); err != nil {
			return err
		}
	}
	return nil
}

func (h *Host) shutdown() {
	defer close(h.done)
	if h.interrupt != nil {
		h.interrupt()
	}
	h.active.Wait()
	for _, e := range h.commands {
		e.SetReady(false)
	}
	if h.cancel != nil {
		h.cancel()
		end := context.Background()
		h.closeErr = h.manager.Stop(end)
		if h.closeErr != nil {
			// A failed dependent keeps its providers alive for runtime recovery.
			// This Host is terminating. Finish their actual cleanup, in reverse
			// start order, before returning the slot. Stop and Scope.Close join
			// previous attempts and never repeat a callback.
			for n := len(*h.started) - 1; n >= 0; n-- {
				m := (*h.started)[n]
				_ = m.Stop(end)
				_ = m.scope.Close(end)
			}
		}
		if !h.store.blocked.Load() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			h.closeErr = errors.Join(h.closeErr, h.observe(ctx))
			cancel()
		}
	}
	if h.store != nil {
		h.closeErr = errors.Join(h.closeErr, h.store.Close())
	}
	h.closeErr = errors.Join(h.closeErr, h.lock.Close())
}

// Close stops admission and waits for actual release. A timeout only ends the
// caller's wait. Subsequent calls join the same drain.
func (h *Host) Close(ctx context.Context) error {
	h.mu.Lock()
	if !h.closing {
		h.closing = true
		go h.shutdown()
	}
	h.mu.Unlock()
	select {
	case <-h.done:
		return public(h.closeErr, "")
	case <-ctx.Done():
		return public(ctx.Err(), "")
	}
}

// Share revocation ordering and fail-stop state across every command on the
// same primary. Wait outside the shared gate for the sole writer, then check
// the outcome of its predecessor before allowing another transaction.
type orderedDB struct {
	storage.Database
	gate    core.Gate
	blocked atomic.Bool
	write   chan struct{}
}
type writing struct{}

func (d *orderedDB) check(ctx context.Context) error {
	if d.blocked.Load() {
		return fault.New("OWNERSHIP_LOST", "assembly.blocked")
	}
	return ctx.Err()
}
func (d *orderedDB) Read(ctx context.Context, fn func(context.Context, storage.Tx) error) error {
	if err := d.check(ctx); err != nil {
		return err
	}
	err := d.Database.Read(ctx, fn)
	if errors.Is(err, storage.ErrOwnershipLost) {
		d.blocked.Store(true)
	}
	return err
}
func (d *orderedDB) Write(ctx context.Context, epoch string, fn func(context.Context, storage.Tx) error) error {
	if ctx.Value(writing{}) != nil {
		return storage.ErrNestedTransaction
	}
	select {
	case d.write <- struct{}{}:
		defer func() { <-d.write }()
	case <-ctx.Done():
		return ctx.Err()
	}
	if err := d.gate.RLock(ctx); err != nil {
		return err
	}
	defer d.gate.RUnlock()
	if err := d.check(ctx); err != nil {
		return err
	}
	err := d.Database.Write(context.WithValue(ctx, writing{}, d), epoch, fn)
	if errors.Is(err, storage.ErrCommitUnknown) || errors.Is(err, storage.ErrOwnershipLost) {
		d.blocked.Store(true)
	}
	return err
}
