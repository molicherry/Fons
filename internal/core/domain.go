//go:build fons_data || fons_web

package core

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sync/atomic"
	"time"

	"fons.dev/fons/internal/control"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/storage"
)

// Admission is shared by all domains of an enabled workspace. A management
// change orders with every short transaction. Planning and remote effects run
// outside this gate. Only the composition root receives the physical pools.
type Admission struct {
	gate    Gate
	host    limit
	primary storage.Database
	blocked atomic.Bool
	pending atomic.Bool
}
type admissionKey struct{}
type transactionScope struct{}

const transactionTimeout = 3 * time.Second

type admitted struct {
	host      *Admission
	exclusive bool
	ended     atomic.Bool
}

type limit struct{ active, queued chan struct{} }

func newLimit(active, queued int) limit {
	return limit{make(chan struct{}, active), make(chan struct{}, queued)}
}

// Share one queue across conflicting groups and ordinary admission. A waiter
// does not reserve a general execution slot until its group can proceed.
func (l limit) take(ctx context.Context, slots chan struct{}) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case slots <- struct{}{}:
		return nil
	default:
	}
	select {
	case l.queued <- struct{}{}:
		defer func() { <-l.queued }()
	default:
		return fault.New("RESOURCE_EXHAUSTED", "source.queue")
	}
	select {
	case slots <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (l limit) enter(ctx context.Context) (func(), error) {
	if err := l.take(ctx, l.active); err != nil {
		return nil, err
	}
	return func() { <-l.active }, nil
}
func NewAdmission(primary storage.Database) *Admission {
	return &Admission{host: newLimit(64, 64), primary: primary}
}
func (a *Admission) Block() { a.blocked.Store(true) }

// WaitStopped closes admission permanently and waits for callbacks which
// already hold the shared or exclusive gate. A deadline may be reported to
// the caller earlier, but the Host must keep its lock until this returns.
func (a *Admission) WaitStopped() {
	a.Block()
	if a.gate.Lock(context.Background()) == nil {
		a.gate.Unlock()
	}
}

func (a *Admission) verify(ctx context.Context) error {
	if a.blocked.Load() {
		return fault.New("OWNERSHIP_LOST", "source.host-blocked")
	}
	if a.pending.Load() {
		return fault.New("COMMIT_UNKNOWN", "source.control-reconcile")
	}
	if p, ok := a.primary.(interface{ Verify(context.Context) error }); ok {
		if err := p.Verify(ctx); err != nil {
			if errors.Is(err, storage.ErrOwnershipLost) {
				a.Block()
				return fault.New("OWNERSHIP_LOST", "source.instance-lock")
			}
			return err
		}
	}
	return ctx.Err()
}
func (a *Admission) Shared(ctx context.Context, fn func(context.Context) error) error {
	return a.hold(ctx, false, fn)
}
func (a *Admission) Exclusive(ctx context.Context, fn func(context.Context) error) error {
	return a.hold(ctx, true, fn)
}
func (a *Admission) hold(ctx context.Context, exclusive bool, fn func(context.Context) error) error {
	if ctx.Value(transactionScope{}) != nil {
		return storage.ErrNestedTransaction
	}
	if prior, ok := ctx.Value(admissionKey{}).(*admitted); ok {
		if exclusive || prior.host != a || prior.ended.Load() {
			return fault.New("INVALID_ARGUMENT", "gate.nested-control")
		}
		if a.blocked.Load() || a.pending.Load() {
			return a.verify(ctx)
		}
		return fn(ctx)
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if exclusive {
		if err := a.gate.Lock(ctx); err != nil {
			return err
		}
		defer a.gate.Unlock()
	} else {
		if err := a.gate.RLock(ctx); err != nil {
			return err
		}
		defer a.gate.RUnlock()
	}
	if err := a.verify(ctx); err != nil {
		return err
	}
	scope := &admitted{host: a, exclusive: exclusive}
	defer scope.ended.Store(true)
	return fn(context.WithValue(ctx, admissionKey{}, scope))
}

// Domain is a fixed physical identity. A derived lease shares budgets and
// unknown-commit state, and adds a binding check evaluated under admission.
type Domain struct {
	*physical
	valid      func() error
	writes     chan struct{}
	coordinate func(context.Context, *Domain, func(context.Context, storage.Tx) error) error
}
type physical struct {
	host             *Admission
	db               storage.Database
	id, generation   string
	budget           limit
	stopped, pending atomic.Bool
}

func Identity() string { var b [16]byte; rand.Read(b[:]); return hex.EncodeToString(b[:]) }
func (a *Admission) Attach(id string, db storage.Database) (*Domain, error) {
	o, p := db.Ownership(), a.primary.Ownership()
	if id == "" || o.AppID != p.AppID || o.OwnerLineage != p.OwnerLineage || o.OwnerTerm != p.OwnerTerm || o.HostEpoch != p.HostEpoch || o.StorageIdentity == "" {
		return nil, fault.New("OWNERSHIP_LOST", "source.tuple")
	}
	return &Domain{physical: &physical{host: a, db: db, id: id, generation: Identity(), budget: newLimit(16, 32)}}, nil
}
func (d *Domain) Lease(valid func() error) *Domain {
	return &Domain{physical: d.physical, writes: d.writes, coordinate: d.coordinate, valid: func() error {
		if d.valid != nil {
			if e := d.valid(); e != nil {
				return e
			}
		}
		return valid()
	}}
}

// WithWriteLimit scopes a shared permit pool to writes on this lease. The
// composition root owns the buffered channel for the lifetime of the Host.
// No transaction, connection or extra admission queue is held outside run.
func (d *Domain) WithWriteLimit(slots chan struct{}) *Domain {
	scoped := *d
	scoped.writes = slots
	scoped.coordinate = nil
	return &scoped
}

func (d *Domain) ID() string                   { return d.id }
func (d *Domain) Generation() string           { return d.generation }
func (d *Domain) AppID() string                { return d.db.AppID() }
func (d *Domain) Ownership() storage.Ownership { return d.db.Ownership() }
func (d *Domain) Namespace() string {
	return d.Ownership().StorageIdentity + "." + d.Ownership().OwnerLineage
}
func (d *Domain) Pending() bool { return d.pending.Load() }
func (d *Domain) Stop()         { d.stopped.Store(true) }
func (d *Domain) Check(ctx context.Context) error {
	return d.host.Shared(ctx, func(context.Context) error { return d.ready() })
}
func (d *Domain) ready() error {
	if d.stopped.Load() {
		return fault.New("NOT_READY", "source.stopped")
	}
	if d.pending.Load() {
		return fault.New("COMMIT_UNKNOWN", "source.pending-reconcile")
	}
	if d.valid != nil {
		return d.valid()
	}
	return nil
}
func (d *Domain) Read(ctx context.Context, fn func(context.Context, storage.Tx) error) error {
	return d.run(ctx, true, fn)
}
func (d *Domain) Update(ctx context.Context, fn func(context.Context, storage.Tx) error) error {
	return d.run(ctx, false, fn)
}
func (d *Domain) run(ctx context.Context, read bool, fn func(context.Context, storage.Tx) error) error {
	if ctx.Value(transactionScope{}) != nil {
		return storage.ErrNestedTransaction
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	// A queued reader must not reserve a transaction slot needed by a
	// writer that already holds the gate (e.g. migration during refresh).
	return d.host.Shared(ctx, func(c context.Context) error {
		if err := d.ready(); err != nil {
			return err
		}
		if !read && d.coordinate != nil {
			return d.coordinate(c, d, fn)
		}
		if !read && d.writes != nil {
			if err := d.budget.take(c, d.writes); err != nil {
				return err
			}
			defer func() { <-d.writes }()
		}
		return d.execute(c, func(c context.Context) error {
			if read {
				return d.db.Read(c, fn)
			}
			return d.db.Write(c, d.Ownership().HostEpoch, fn)
		})
	})
}

// One execution seat per physical transaction. The caller retains the
// shared gate and any write permits until this records the outcome.
func (d *Domain) execute(c context.Context, run func(context.Context) error) error {
	release, err := d.budget.enter(c)
	if err != nil {
		return err
	}
	defer release()
	release, err = d.host.host.enter(c)
	if err != nil {
		return err
	}
	defer release()
	if err = c.Err(); err != nil {
		return err
	}
	if d.host.blocked.Load() || d.host.pending.Load() {
		return d.host.verify(c)
	}
	if err = d.ready(); err != nil {
		return err
	}
	// The original shared admission may precede discovery of primary
	// lock loss. The target checks its own fence independently.
	if d.db != d.host.primary {
		if err = d.host.verify(c); err != nil {
			return err
		}
	}
	c, done := context.WithTimeout(c, transactionTimeout)
	defer done()
	c = context.WithValue(c, transactionScope{}, true)
	err = run(c)
	if errors.Is(err, storage.ErrCommitUnknown) {
		d.pending.Store(true)
		if d.db == d.host.primary {
			d.host.pending.Store(true)
		}
		return fault.New("COMMIT_UNKNOWN", "source.commit")
	}
	if errors.Is(err, storage.ErrOwnershipLost) {
		d.Stop()
		if d.db == d.host.primary {
			d.host.Block()
		}
		return fault.New("OWNERSHIP_LOST", "source.epoch")
	}
	return err
}

// A borrowed database lets the existing command engine use a domain without
// acquiring ownership of the pool or the migration path.
type borrowedDB struct{ *Domain }

func (d borrowedDB) Write(c context.Context, epoch string, fn func(context.Context, storage.Tx) error) error {
	if epoch != d.Ownership().HostEpoch {
		return storage.ErrOwnershipLost
	}
	return d.Update(c, fn)
}
func (borrowedDB) Close() error { return fault.New("FORBIDDEN", "source.borrowed") }
func (borrowedDB) Migrate(context.Context, string, []storage.Migration) error {
	return fault.New("FORBIDDEN", "source.borrowed")
}
func (d *Domain) Borrow() storage.Database { return borrowedDB{d} }
func (d *Domain) Engine(repo control.Repository, cmd Command, opts Options) (*Engine, error) {
	e, err := NewEngine(d.Borrow(), repo, cmd, opts)
	if err != nil {
		return nil, err
	}
	e.sourceGeneration = d.generation
	return e, nil
}

// Constraint provenance is registered by the owner, never by a caller.
// Local constraints still require an owner CAS, unique key or predicate lock.
type Dependency struct {
	OwnerID, ContractID, Kind, Resource, Version, SourceID, Generation string
	DisplayOnly                                                        bool
}

// UpdateConstrained admits an owner plan only when its declared strong
// dependencies can be protected by this target transaction. Display-only
// fields must never select a write or be used as a precondition.
func (d *Domain) UpdateConstrained(ctx context.Context, deps []Dependency, fn func(context.Context, storage.Tx) error) error {
	if len(deps) > 64 {
		return fault.New("RESOURCE_EXHAUSTED", "dependency.count")
	}
	captured := append([]Dependency(nil), deps...)
	if e := d.ValidateDependencies(captured); e != nil {
		return e
	}
	return d.Update(ctx, func(c context.Context, tx storage.Tx) error {
		if e := d.ValidateDependencies(captured); e != nil {
			return e
		}
		return fn(c, tx)
	})
}

func (d *Domain) ValidateDependencies(deps []Dependency) error {
	for _, v := range deps {
		if v.OwnerID == "" || v.ContractID == "" || v.Resource == "" || v.Version == "" || v.SourceID == "" || v.Generation == "" || v.Kind != "record" && v.Kind != "set" && v.Kind != "predicate" {
			return fault.New("INVALID_ARGUMENT", "dependency.fields")
		}
		if v.DisplayOnly {
			continue
		}
		if v.SourceID != d.id {
			return fault.New("INVALID_ARGUMENT", "transaction.source-mismatch")
		}
		if v.Generation != d.generation {
			return fault.New("STALE_PLAN", "dependency.generation")
		}
	}
	return nil
}
