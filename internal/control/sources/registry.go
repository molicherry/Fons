//go:build fons_data

// Package sources owns durable named-source bindings. No driver, DSN or
// connection string is part of a source lease or a management response.
package sources

import (
	"context"
	_ "embed"
	"errors"
	"regexp"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/storage/postgres"
)

//go:embed sources.sqlite.sql
var sqliteDDL string

//go:embed sources.postgres.sql
var postgresDDL string

func Migration(pg bool) storage.Migration {
	sql := sqliteDDL
	if pg {
		sql = postgresDDL
	}
	return storage.Migration{Owner: "fons.sources", ID: "0001", SQL: sql}
}

const MaxSources = 8
const capabilities = `["sql-tx/v1","conditional-write/v1","receipt/v1","fence/v1"]`
const budget = `{"max_connections":8,"max_in_flight":16,"max_queued":32,"connect_timeout_ms":3000,"operation_timeout_ms":5000,"transaction_timeout_ms":3000,"drain_timeout_ms":5000,"max_batch_items":64}`

var namePattern = regexp.MustCompile(`^[a-z][a-z0-9_.-]{0,95}$`)
var refPattern = regexp.MustCompile(`^FONS_SOURCE_[A-Z][A-Z0-9_]{0,63}$`)

type Key struct {
	Owner string `json:"owner_id"`
	ID    string `json:"binding_id"`
}
type Binding struct {
	Key
	Source   string `json:"source_id"`
	Revision int64  `json:"revision,string"`
}
type Info struct {
	ID         string `json:"source_id"`
	Driver     string `json:"driver_id"`
	StorageID  string `json:"storage_identity"`
	Generation string `json:"source_generation"`
	Revision   int64  `json:"config_revision,string"`
	State      string `json:"state"`
}
type Status struct {
	Sources  []Info    `json:"sources"`
	Bindings []Binding `json:"bindings"`
}
type physical struct {
	Info
	ref     string
	db      *postgres.Store
	domain  *core.Domain
	enabled bool
}
type Options struct {
	Keys []Key
	// Startup calls these hooks concurrently for independent sources.
	// Resolve only handles locally approved environment references.
	Resolve func(string) string
	// Prepare applies the application's complete, fixed target inventory.
	Prepare func(context.Context, storage.Database) error
	// OnAttach prepares owner subscriptions before making a generation visible.
	OnAttach func(context.Context, *core.Domain) error
}
type Registry struct {
	gate     *core.Admission
	primary  *core.Domain
	opts     Options
	byID     map[string]*physical
	bindings map[Key]Binding
	closed   bool
}

func Open(ctx context.Context, gate *core.Admission, p *core.Domain, driver string, opts Options) (*Registry, error) {
	if p.ID() != "primary" || opts.Resolve == nil || opts.Prepare == nil || len(opts.Keys) == 0 || driver != "postgres" && driver != "sqlite" {
		return nil, fault.New("INVALID_ARGUMENT", "source.configuration")
	}
	r := &Registry{gate: gate, primary: p, opts: opts, byID: map[string]*physical{}, bindings: map[Key]Binding{}}
	err := gate.Exclusive(ctx, func(c context.Context) error {
		if e := p.Update(c, func(txctx context.Context, tx storage.Tx) error { return r.load(txctx, tx, driver) }); e != nil {
			return e
		}
		return r.observe(c, r.byID["primary"], "ready", "")
	})
	if err != nil {
		return nil, err
	}
	// No external handle can observe this registry until Open returns.
	// Each goroutine owns exactly one entry. A stalled additional store
	// cannot spend another store's deadline or prevent primary startup.
	var group sync.WaitGroup
	errs := make(chan error, MaxSources)
	for _, s := range r.byID {
		if !s.enabled || s.ID == "primary" {
			continue
		}
		group.Go(func() {
			if e := gate.Shared(ctx, func(c context.Context) error {
				if err := r.connect(c, s); err != nil {
					return r.observe(c, s, "blocked", "DEPENDENCY_BLOCKED")
				}
				return nil
			}); e != nil {
				errs <- e
			}
		})
	}
	group.Wait()
	close(errs)
	for e := range errs {
		err = errors.Join(err, e)
	}
	if err == nil {
		err = p.Check(ctx)
	}
	if err != nil {
		r.closePools()
		return nil, err
	}
	return r, nil
}

func (r *Registry) load(c context.Context, tx storage.Tx, driver string) error {
	app := r.primary.AppID()
	_, err := tx.Exec(c, `INSERT INTO data_sources(app_id,source_id,expected_storage_identity,driver_id,owner_id,connection_ref,namespace,usage,config_json,budget_json,config_revision,enabled) VALUES(?,'primary',?,?,'fons.sources','bootstrap','main','control-business','{}',?,1,TRUE) ON CONFLICT(app_id,source_id) DO NOTHING`, app, r.primary.Ownership().StorageIdentity, driver, budget)
	if err != nil {
		return err
	}
	for _, k := range r.opts.Keys {
		if !namePattern.MatchString(k.Owner) || !namePattern.MatchString(k.ID) {
			return fault.New("INVALID_ARGUMENT", "source.key")
		}
		_, err = tx.Exec(c, `INSERT INTO data_source_bindings(app_id,owner_id,binding_id,source_id,required,required_capabilities_json,revision) VALUES(?,?,?,'primary',TRUE,?,1) ON CONFLICT(app_id,owner_id,binding_id) DO NOTHING`, app, k.Owner, k.ID, capabilities)
		if err != nil {
			return err
		}
	}
	rows, err := tx.Query(c, `SELECT source_id,driver_id,connection_ref,expected_storage_identity,config_revision,enabled FROM data_sources WHERE app_id=? ORDER BY source_id LIMIT 9`, app)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		s := &physical{}
		if err = rows.Scan(&s.ID, &s.Driver, &s.ref, &s.StorageID, &s.Revision, &s.enabled); err != nil {
			return err
		}
		if !namePattern.MatchString(s.ID) || s.Revision != 1 || len(r.byID) >= MaxSources {
			return storage.ErrMigration
		}
		if s.ID == "primary" {
			if !s.enabled || s.Driver != driver || s.StorageID != r.primary.Ownership().StorageIdentity || s.ref != "bootstrap" {
				return storage.ErrOwnershipLost
			}
			s.domain = r.primary
			s.Generation = r.primary.Generation()
			s.State = "ready"
		} else {
			if s.Driver != "postgres" || !refPattern.MatchString(s.ref) {
				return storage.ErrMigration
			}
			s.State = "blocked"
			s.Generation = core.Identity()
		}
		r.byID[s.ID] = s
	}
	if err = rows.Err(); err != nil {
		return err
	}
	if r.byID["primary"] == nil {
		return storage.ErrMigration
	}
	for _, k := range r.opts.Keys {
		b := Binding{Key: k}
		if err = tx.QueryRow(c, `SELECT source_id,revision FROM data_source_bindings WHERE app_id=? AND owner_id=? AND binding_id=? AND required=TRUE`, app, k.Owner, k.ID).Scan(&b.Source, &b.Revision); err != nil {
			return err
		}
		if s := r.byID[b.Source]; s == nil || !s.enabled || b.Revision <= 0 {
			return storage.ErrMigration
		}
		r.bindings[k] = b
	}
	return nil
}
func (r *Registry) observe(c context.Context, s *physical, state, code string) error {
	s.State = state
	var last any
	if code != "" {
		last = code
	}
	return r.primary.Update(c, func(ctx context.Context, tx storage.Tx) error {
		_, e := tx.Exec(ctx, `INSERT INTO data_source_observations(app_id,source_id,generation,host_epoch,applied_config_revision,state,capabilities_json,last_error_code) VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(app_id,source_id) DO UPDATE SET generation=excluded.generation,host_epoch=excluded.host_epoch,applied_config_revision=excluded.applied_config_revision,state=excluded.state,capabilities_json=excluded.capabilities_json,last_error_code=excluded.last_error_code`, r.primary.AppID(), s.ID, s.Generation, r.primary.Ownership().HostEpoch, s.Revision, state, capabilities, last)
		return e
	})
}
func (r *Registry) connect(c context.Context, s *physical) error {
	dsn := r.opts.Resolve(s.ref)
	if dsn == "" {
		return fault.New("DEPENDENCY_BLOCKED", "source.reference")
	}
	t, cancel := context.WithTimeout(c, 3*time.Second)
	defer cancel()
	db, err := postgres.OpenSource(t, dsn, r.primary.Ownership(), s.StorageID, !s.enabled)
	if err != nil {
		return err
	}
	accepted := false
	defer func() {
		if !accepted {
			db.Close()
		}
	}()
	if err = r.opts.Prepare(t, db); err != nil {
		return err
	}
	domain, err := r.gate.Attach(s.ID, db)
	if err != nil {
		return err
	}
	if err = db.Barrier(t); err != nil {
		return err
	}
	if r.opts.OnAttach != nil {
		if err = r.opts.OnAttach(t, domain); err != nil {
			domain.Stop()
			return err
		}
	}
	// Only now is the candidate eligible. Old handles never point at it.
	if s.db != nil {
		s.domain.Stop()
		s.db.Close()
	}
	s.db = db
	s.domain = domain
	s.Generation = domain.Generation()
	accepted = true
	return r.observe(c, s, "ready", "")
}

func (r *Registry) Status(ctx context.Context) (out Status, err error) {
	err = r.gate.Shared(ctx, func(c context.Context) error {
		for _, s := range r.byID {
			i := s.Info
			if s.domain != nil && s.State == "ready" {
				if s.domain.Pending() {
					i.State = "pending-reconcile"
				} else if s.domain.Check(c) != nil {
					i.State = "blocked"
				}
			}
			out.Sources = append(out.Sources, i)
		}
		for _, b := range r.bindings {
			out.Bindings = append(out.Bindings, b)
		}
		return nil
	})
	sort.Slice(out.Sources, func(i, j int) bool { return out.Sources[i].ID < out.Sources[j].ID })
	sort.Slice(out.Bindings, func(i, j int) bool {
		a, b := out.Bindings[i], out.Bindings[j]
		return a.Owner < b.Owner || a.Owner == b.Owner && a.ID < b.ID
	})
	return
}

type Lease struct {
	Binding  Binding
	Domain   *core.Domain
	released atomic.Bool
}

func (l *Lease) Release() { l.released.Store(true) }
func (r *Registry) Acquire(ctx context.Context, k Key) (*Lease, error) {
	var lease *Lease
	err := r.gate.Shared(ctx, func(c context.Context) error {
		b, ok := r.bindings[k]
		if !ok {
			return fault.New("FORBIDDEN", "source.binding")
		}
		s := r.byID[b.Source]
		if !s.enabled || s.domain == nil || s.State != "ready" {
			return fault.New("DEPENDENCY_BLOCKED", "source.offline")
		}
		lease = &Lease{Binding: b}
		lease.Domain = s.domain.Lease(func() error {
			if r.closed || lease.released.Load() {
				return fault.New("NOT_READY", "source.released")
			}
			if r.bindings[k] != b || s.Generation != lease.Domain.Generation() {
				return fault.New("STALE_PLAN", "source.binding")
			}
			if s.State != "ready" {
				return fault.New("DEPENDENCY_BLOCKED", "source.offline")
			}
			return nil
		})
		return lease.Domain.Check(c)
	})
	if err != nil {
		return nil, err
	}
	return lease, nil
}

// Domain is for the Host's fixed workers, old-source receipts and recovery.
// Command routing always acquires a consumer-specific lease instead.
func (r *Registry) Domain(ctx context.Context, id string) (*core.Domain, error) {
	var d *core.Domain
	err := r.gate.Shared(ctx, func(c context.Context) error {
		s := r.byID[id]
		if r.closed || s == nil || !s.enabled || s.domain == nil || s.State != "ready" {
			return fault.New("DEPENDENCY_BLOCKED", "source.offline")
		}
		d = s.domain
		return d.Check(c)
	})
	return d, err
}
func (r *Registry) Refresh(ctx context.Context, id string) error {
	return r.gate.Exclusive(ctx, func(c context.Context) error {
		s := r.byID[id]
		if r.closed || id == "primary" || s == nil || !s.enabled {
			return fault.New("INVALID_ARGUMENT", "source.refresh")
		}
		if err := r.connect(c, s); err != nil {
			if s.domain != nil {
				s.domain.Stop()
			}
			if e := r.observe(c, s, "blocked", "DEPENDENCY_BLOCKED"); e != nil {
				return e
			}
			return unavailable(err)
		}
		return nil
	})
}
func unavailable(err error) error {
	if errors.Is(err, storage.ErrOwnershipLost) {
		return fault.New("OWNERSHIP_LOST", "source.term")
	}
	if errors.Is(err, storage.ErrCommitUnknown) {
		return fault.New("COMMIT_UNKNOWN", "source.ownership")
	}
	if errors.Is(err, storage.ErrMigration) {
		return fault.New("UNSUPPORTED_VERSION", "source.migrations")
	}
	if errors.Is(err, postgres.ErrIdentity) {
		return fault.New("CONFLICT", "source.identity")
	}
	return fault.New("DEPENDENCY_BLOCKED", "source.connection")
}
func (r *Registry) closePools() {
	for _, s := range r.byID {
		if s.db != nil {
			s.domain.Stop()
			s.db.Close()
		}
	}
	r.closed = true
}

// Close runs after call and worker drain. The primary belongs to the Host.
func (r *Registry) Close() { r.closePools() }
