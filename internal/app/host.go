package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"fons.dev/fons/examples/headless"
	"fons.dev/fons/internal/control"
	"fons.dev/fons/internal/controlwire"
	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/jsonwire"
	"fons.dev/fons/internal/lifecycle"
	"fons.dev/fons/internal/local"
	"fons.dev/fons/internal/storage"
	"fons.dev/fons/internal/storage/sqlite"
)

type builtinModule struct{}

func (builtinModule) Register(r lifecycle.Registrar) error {
	return r.Service(lifecycle.ServiceDeclaration{ID: "example.transform.normalize", Version: "1.0.0"})
}
func (builtinModule) Start(context.Context, lifecycle.Runtime) error { return nil }
func (builtinModule) Stop(context.Context) error                     { return nil }

type host struct {
	db          storage.Database
	repo        control.Repository
	engine      *core.Engine
	processors  processorHost
	manager     *lifecycle.Manager
	server      *controlwire.Server
	recovery    bool
	mu          sync.RWMutex
	state       string
	coordinator chan struct{}
	stop        chan time.Duration
}

type processorHost interface {
	Start(context.Context, *core.Engine, bool) error
	Ready() bool
	Status(context.Context) (any, error)
	Apply(context.Context, json.RawMessage) (control.Operation, error)
	Close(context.Context) error
}

func Run(ctx context.Context, configPath string, recovery bool) error {
	return runHost(ctx, configPath, recovery, false)
}

func RunProcessors(ctx context.Context, configPath string, recovery bool) error {
	if !ProcessorSupport {
		return fault.New("UNSUPPORTED_VERSION", "plugin.unavailable")
	}
	return runHost(ctx, configPath, recovery, true)
}

func runHost(ctx context.Context, configPath string, recovery, processors bool) (exitErr error) {
	c, err := LoadConfig(configPath)
	if err != nil {
		return err
	}
	lock, err := local.Acquire(c.Location)
	if err != nil {
		return ownershipError(err)
	}
	defer lock.Close()
	startBudget := 10 * time.Second
	if processors {
		startBudget = 45 * time.Second
	}
	startCtx, cancelStart := context.WithTimeout(ctx, startBudget)
	db, err := sqlite.Open(startCtx, lock.Database(), c.AppID, false)
	if err != nil {
		cancelStart()
		return err
	}
	defer db.Close()
	var repo control.Repository = sqlite.NewControl(db)
	var extensions processorHost
	var planner core.Planner
	if processors {
		repo, extensions, planner, err = openProcessors(startCtx, db, lock.Database(), recovery)
		if err != nil {
			cancelStart()
			return err
		}
		defer func() {
			cleanup, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			exitErr = errors.Join(exitErr, extensions.Close(cleanup))
		}()
	} else if recovery {
		if err = sqlite.ControlCompatible(startCtx, db); err != nil {
			cancelStart()
			return err
		}
	} else {
		if err = db.Migrate(startCtx, db.Ownership().HostEpoch, migrations()); err != nil {
			cancelStart()
			return err
		}
		if err = seed(startCtx, repo); err != nil {
			cancelStart()
			return err
		}
	}
	manager, err := lifecycle.New([]lifecycle.Definition{{ID: "example.transform", Required: true, Module: builtinModule{}}})
	if err != nil {
		cancelStart()
		return err
	}
	engine, err := core.NewEngine(db, repo, headless.NewCommand(), core.Options{Queries: headless.Queries(), Repositories: headless.Repositories(), IdempotencyScope: "deployment:local", Policy: headless.DeploymentPolicy, Planner: planner})
	if err != nil {
		cancelStart()
		return err
	}
	h := &host{db: db, repo: repo, engine: engine, processors: extensions, manager: manager, recovery: recovery, state: "recovering", coordinator: make(chan struct{}, 1), stop: make(chan time.Duration, 1)}
	lifetime, cancelLifetime := context.WithCancel(context.Background())
	defer cancelLifetime()
	modules, err := repo.Modules(startCtx)
	if err != nil {
		cancelStart()
		return err
	}
	for _, m := range modules {
		if m.Desired == "disabled" {
			if err = manager.Disable(startCtx, m.ID, false); err != nil {
				cancelStart()
				return err
			}
		}
	}
	if !recovery {
		err = manager.Start(lifetime)
	}
	if err == nil {
		err = h.persistObservations(startCtx)
	}
	if err == nil && extensions != nil {
		err = extensions.Start(startCtx, engine, recovery)
	}
	if err == nil && !recovery {
		err = h.reconcile(startCtx)
	}
	cancelStart()
	if err != nil {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = manager.Stop(cleanup)
		return err
	}
	h.refreshReady()
	listener, err := lock.Listen()
	if err != nil {
		return err
	}
	h.server = controlwire.NewServer(listener, h.handle)
	serveCtx, cancelServe := context.WithCancel(context.Background())
	defer cancelServe()
	serveDone := make(chan error, 1)
	go func() { serveDone <- h.server.Serve(serveCtx) }()
	budget := 5 * time.Second
	select {
	case <-ctx.Done():
	case budget = <-h.stop:
	case err = <-serveDone:
	}
	h.setState("stopping")
	h.engine.SetReady(false)
	// Connection/handler drain precedes scopes, database close and lock release.
	shutdown, cancel := context.WithTimeout(context.Background(), budget)
	defer cancel()
	if closeErr := h.server.Close(shutdown); closeErr != nil {
		cancelServe()
		cancelLifetime()
		// Do not release exclusion while a handler might still hold a commit.
		// Driver transactions are bounded by their canceled context; wait for
		// actual handler exit before returning from this foreground process.
		_ = h.server.Close(context.Background())
		err = errors.Join(err, closeErr)
	}
	cancelServe()
	cancelLifetime()
	if stopErr := manager.Stop(shutdown); stopErr != nil {
		h.setState("needs-restart")
		return errors.Join(err, stopErr)
	}
	if observeErr := h.persistObservations(shutdown); observeErr != nil {
		return errors.Join(err, observeErr)
	}
	h.setState("stopped")
	return err
}
func (h *host) setState(s string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if (h.state == "stopping" || h.state == "stopped" || h.state == "needs-restart") && (s == "blocked" || s == "ready" || s == "recovering") {
		return
	}
	h.state = s
}
func (h *host) getState() string { h.mu.RLock(); defer h.mu.RUnlock(); return h.state }
func (h *host) refreshReady() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.state == "stopping" || h.state == "stopped" || h.state == "needs-restart" || h.state == "blocked" {
		return
	}
	ready := !h.recovery
	for _, s := range h.manager.Snapshot() {
		if s.State != "ready" {
			ready = false
		}
	}
	h.engine.SetReady(ready)
	if h.recovery {
		h.state = "recovering"
	} else {
		h.state = "ready"
	}
}
func (h *host) persistObservations(ctx context.Context) error {
	modules, err := h.repo.Modules(ctx)
	if err != nil {
		return err
	}
	byID := map[string]control.Module{}
	for _, m := range modules {
		byID[m.ID] = m
	}
	for _, s := range h.manager.Snapshot() {
		m := byID[s.ModuleID]
		generation := s.Generation
		if generation == "" {
			generation = controlwire.ID()
		}
		o := control.Observation{ModuleID: s.ModuleID, HostEpoch: h.db.Ownership().HostEpoch, Generation: generation, State: s.State, SelectionRevision: m.Revision, ConfigRevision: m.ConfigRevision}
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
func (h *host) reconcile(ctx context.Context) error {
	ops, err := h.repo.PendingOperations(ctx)
	if err != nil {
		return err
	}
	for _, op := range ops {
		if h.processors != nil && strings.HasPrefix(op.Kind, "plugin.") {
			continue
		}
		if op.Kind != "module.set" {
			if _, err = h.repo.FinishOperation(ctx, op.OperationID, "failed", "recovery-retry-maintenance", "INTERNAL"); err != nil {
				return err
			}
			continue
		}
		if op.State == "staged" {
			if _, err = h.repo.FinishOperation(ctx, op.OperationID, "failed", "recovery-not-applied", "INTERNAL"); err != nil {
				return err
			}
			continue
		}
		var change control.ModuleChange
		if jsonwire.StrictDecode(op.Target, &change) != nil {
			return fault.New("NOT_READY", "operation.recovery-target")
		}
		mods, err := h.repo.Modules(ctx)
		if err != nil {
			return err
		}
		found, superseded := false, false
		for _, m := range mods {
			if m.ID == change.ModuleID {
				found = m.Desired == change.Desired && m.Revision == change.ExpectedRevision+1
				superseded = m.Revision > change.ExpectedRevision+1
			}
		}
		if !found && !superseded {
			return fault.New("NOT_READY", "operation.recovery-conflict")
		}
		if superseded {
			if _, err = h.repo.FinishOperation(ctx, op.OperationID, "failed", "recovery-superseded", "CONFLICT"); err != nil {
				return err
			}
			continue
		}
		if h.recovery && change.Desired == "enabled" {
			continue
		}
		if _, err = h.repo.FinishOperation(ctx, op.OperationID, "succeeded", "reconciled-current-view", ""); err != nil {
			return err
		}
	}
	return nil
}

func (h *host) status(ctx context.Context, moduleID string) (any, error) {
	mods, err := h.repo.Modules(ctx)
	if err != nil {
		h.engine.Block()
		h.setState("blocked")
		return nil, err
	}
	if moduleID != "" {
		filtered := []control.Module{}
		for _, m := range mods {
			if m.ID == moduleID {
				filtered = append(filtered, m)
			}
		}
		if len(filtered) == 0 {
			return nil, fault.New("NOT_FOUND", "module.missing")
		}
		mods = filtered
	}
	own := h.db.Ownership()
	status := map[string]any{"state": h.getState(), "recovery": h.recovery, "app_id": own.AppID, "host_epoch": own.HostEpoch, "owner_term": strconv.FormatInt(own.OwnerTerm, 10), "storage_identity": own.StorageIdentity, "generation": h.engine.Generation(), "modules": mods, "runtime": h.manager.Snapshot()}
	if h.processors != nil {
		status["processors_ready"] = h.processors.Ready()
	}
	return status, nil
}

func params(raw json.RawMessage, target any) error {
	if err := jsonwire.StrictDecode(raw, target); err != nil {
		return fault.New("INVALID_ARGUMENT", "control.params")
	}
	parsed, err := jsonwire.Parse(raw)
	if err != nil {
		return fault.New("INVALID_ARGUMENT", "control.params")
	}
	if err = decimalFields(parsed); err != nil {
		return fault.New("INVALID_ARGUMENT", "control.integer")
	}
	return nil
}
func decimalFields(value any) error {
	switch v := value.(type) {
	case map[string]any:
		for key, item := range v {
			if key == "expected_revision" || key == "revision" || key == "timeout_ms" {
				s, ok := item.(string)
				if !ok {
					return fmt.Errorf("integer string required")
				}
				n, err := strconv.ParseInt(s, 10, 64)
				if err != nil || n < 0 || strconv.FormatInt(n, 10) != s {
					return fmt.Errorf("canonical integer required")
				}
			} else if key != "input" && key != "target" {
				if err := decimalFields(item); err != nil {
					return err
				}
			}
		}
	case []any:
		for _, item := range v {
			if err := decimalFields(item); err != nil {
				return err
			}
		}
	}
	return nil
}
func (h *host) handle(ctx context.Context, r controlwire.Request) (any, error) {
	result, err := h.handleRequest(ctx, r)
	if err != nil {
		public := fault.Public(err)
		var fields struct {
			OperationID string `json:"operation_id"`
		}
		_ = json.Unmarshal(r.Params, &fields)
		if len(fields.OperationID) > 0 && len(fields.OperationID) <= 128 {
			public.OperationID = fields.OperationID
		}
		err = public
		if public.Code == "OWNERSHIP_LOST" || public.Code == "COMMIT_UNKNOWN" {
			h.engine.Block()
			h.setState("blocked")
		}
	}
	return result, err
}
func (h *host) handleRequest(ctx context.Context, r controlwire.Request) (any, error) {
	if h.getState() == "stopping" {
		return nil, fault.New("NOT_READY", "host.stopping")
	}
	switch r.Method {
	case "host.status":
		var p struct {
			ModuleID string `json:"module_id,omitempty"`
		}
		if err := params(r.Params, &p); err != nil {
			return nil, err
		}
		return h.status(ctx, p.ModuleID)
	case "host.doctor":
		var p struct{}
		if err := params(r.Params, &p); err != nil {
			return nil, err
		}
		if _, err := h.repo.Modules(ctx); err != nil {
			return nil, err
		}
		return map[string]any{"state": h.getState(), "go": runtime.Version(), "os": runtime.GOOS, "arch": runtime.GOARCH, "database": "sqlite", "journal_mode": "wal", "synchronous": "FULL", "foreign_keys": true, "now": time.Now().UTC().Format(time.RFC3339Nano)}, nil
	case "host.stop":
		var p struct {
			TimeoutMS string `json:"timeout_ms"`
		}
		if err := params(r.Params, &p); err != nil {
			return nil, err
		}
		n, err := positive(p.TimeoutMS, 60000)
		if err != nil {
			return nil, err
		}
		select {
		case h.stop <- time.Duration(n) * time.Millisecond:
		default:
		}
		return map[string]any{"state": "stopping", "accepted": true, "effective": false}, nil
	case "module.preview":
		var p struct {
			ModuleID string `json:"module_id"`
			Desired  string `json:"desired"`
		}
		if err := params(r.Params, &p); err != nil {
			return nil, err
		}
		if p.Desired != "disabled" {
			return nil, fault.New("INVALID_ARGUMENT", "module.desired")
		}
		mods, err := h.repo.Modules(ctx)
		if err != nil {
			return nil, err
		}
		for _, m := range mods {
			if m.ID == p.ModuleID {
				return map[string]any{"cascade": []control.SelectionVersion{{ModuleID: m.ID, Revision: m.Revision}}}, nil
			}
		}
		return nil, fault.New("NOT_FOUND", "module.missing")
	case "module.set":
		var p control.ModuleChange
		if err := params(r.Params, &p); err != nil {
			return nil, err
		}
		return h.changeModule(ctx, p)
	case "plugin.status", "plugin.apply":
		if h.processors == nil {
			return nil, fault.New("UNSUPPORTED_VERSION", "plugin.unavailable")
		}
		if r.Method == "plugin.status" {
			if err := params(r.Params, &struct{}{}); err != nil {
				return nil, err
			}
			return h.processors.Status(ctx)
		}
		select {
		case h.coordinator <- struct{}{}:
			defer func() { <-h.coordinator }()
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		if state := h.getState(); state != "ready" && state != "recovering" {
			return nil, fault.New("NOT_READY", "host.unavailable")
		}
		op, err := h.processors.Apply(ctx, r.Params)
		return op, ownershipError(err)
	case "operation.get":
		var p struct {
			OperationID string `json:"operation_id"`
		}
		if err := params(r.Params, &p); err != nil {
			return nil, err
		}
		return h.repo.Operation(ctx, p.OperationID)
	case "command.window", "command.invoke":
		var p struct {
			CommandID       string          `json:"command_id"`
			ContractVersion string          `json:"contract_version"`
			OperationID     string          `json:"operation_id,omitempty"`
			Input           json.RawMessage `json:"input"`
		}
		if err := params(r.Params, &p); err != nil {
			return nil, err
		}
		d := h.engine.Declaration()
		if p.CommandID != d.ID {
			return nil, fault.New("NOT_FOUND", "command.missing")
		}
		if p.ContractVersion != d.ContractVersion {
			return nil, fault.New("UNSUPPORTED_VERSION", "command.contract")
		}
		if r.Method == "command.window" {
			if p.OperationID != "" {
				return nil, fault.New("INVALID_ARGUMENT", "window.operation")
			}
			return h.engine.Window(ctx, p.Input)
		}
		return h.engine.Invoke(ctx, p.OperationID, p.Input)
	case "command.result":
		var p struct {
			CommandID   string          `json:"command_id"`
			OperationID string          `json:"operation_id"`
			Target      json.RawMessage `json:"target"`
		}
		if err := params(r.Params, &p); err != nil {
			return nil, err
		}
		if p.CommandID != h.engine.Declaration().ID {
			return nil, fault.New("NOT_FOUND", "command.missing")
		}
		return h.engine.Result(ctx, p.OperationID, p.Target)
	case "query.invoke":
		var p struct {
			QueryID         string          `json:"query_id"`
			ContractVersion string          `json:"contract_version"`
			Input           json.RawMessage `json:"input"`
		}
		if err := params(r.Params, &p); err != nil {
			return nil, err
		}
		if p.QueryID != "example.transform.get" {
			return nil, fault.New("NOT_FOUND", "query.missing")
		}
		if p.ContractVersion != "1.0.0" {
			return nil, fault.New("UNSUPPORTED_VERSION", "query.contract")
		}
		return h.engine.Query(ctx, p.Input)
	case "database.migrate":
		if h.processors != nil {
			return nil, fault.New("UNSUPPORTED_VERSION", "plugin.maintenance")
		}
		var p struct {
			SourceID    string `json:"source_id"`
			Owner       string `json:"owner"`
			OperationID string `json:"operation_id"`
		}
		if err := params(r.Params, &p); err != nil {
			return nil, err
		}
		return h.migrate(ctx, p.SourceID, p.Owner, p.OperationID)
	default:
		return nil, fault.New("INVALID_ARGUMENT", "control.method")
	}
}
func positive(s string, max int64) (int64, error) {
	n, e := strconv.ParseInt(s, 10, 64)
	if e != nil || n < 1 || n > max || strconv.FormatInt(n, 10) != s {
		return 0, fault.New("INVALID_ARGUMENT", "control.integer")
	}
	return n, nil
}

func (h *host) changeModule(ctx context.Context, c control.ModuleChange) (control.Operation, error) {
	select {
	case h.coordinator <- struct{}{}:
		defer func() { <-h.coordinator }()
	case <-ctx.Done():
		return control.Operation{}, ctx.Err()
	}
	if state := h.getState(); state == "stopping" || state == "stopped" || state == "needs-restart" {
		return control.Operation{}, fault.New("NOT_READY", "host.stopping")
	}
	if c.ModuleID != "example.transform" {
		return control.Operation{}, fault.New("NOT_FOUND", "module.missing")
	}
	if c.Desired != "enabled" && c.Desired != "disabled" {
		return control.Operation{}, fault.New("INVALID_ARGUMENT", "module.desired")
	}
	if len(c.Cascade) > 1 || (len(c.Cascade) == 1 && (c.Cascade[0].ModuleID != c.ModuleID || c.Cascade[0].Revision != c.ExpectedRevision)) {
		return control.Operation{}, fault.New("INVALID_ARGUMENT", "module.cascade")
	}
	if c.Desired == "enabled" && len(c.Cascade) > 0 {
		return control.Operation{}, fault.New("INVALID_ARGUMENT", "module.cascade")
	}
	var err error
	c.Digest, err = jsonwire.Digest(c)
	if err != nil {
		return control.Operation{}, err
	}
	var op control.Operation
	var created bool
	if err = h.engine.Exclusive(ctx, func(ctx context.Context) error { op, created, err = h.repo.StageModuleChange(ctx, c); return err }); err != nil {
		if errors.Is(err, storage.ErrCommitUnknown) || errors.Is(err, storage.ErrOwnershipLost) {
			h.engine.Block()
			h.setState("blocked")
		}
		return op, ownershipError(err)
	}
	if !created {
		return op, nil
	}
	h.engine.SetReady(false)
	err = h.engine.Exclusive(ctx, func(ctx context.Context) error { var e error; op, e = h.repo.ApplyModuleChange(ctx, c); return e })
	if err != nil {
		if errors.Is(err, storage.ErrCommitUnknown) || errors.Is(err, storage.ErrOwnershipLost) {
			h.engine.Block()
			h.setState("blocked")
			return op, ownershipError(err)
		}
		// Apply definitely did not commit. Canceling the request must not also
		// cancel the durable terminal record and strand this ID in staged.
		cleanup, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		finishErr := h.engine.Exclusive(cleanup, func(ctx context.Context) error {
			var e error
			op, e = h.repo.FinishOperation(ctx, c.OperationID, "failed", "desired-not-applied", fault.Public(err).Code)
			return e
		})
		if finishErr != nil {
			h.engine.Block()
			h.setState("blocked")
			return op, ownershipError(finishErr)
		}
		h.refreshReady()
		return op, ownershipError(err)
	}
	// Physical cleanup is outside transactions and the exclusive commit gate.
	if c.Desired == "disabled" {
		err = h.manager.Disable(ctx, c.ModuleID, len(c.Cascade) > 0)
	} else if !h.recovery {
		err = h.manager.Enable(ctx, c.ModuleID)
	}
	if err == nil {
		err = h.engine.Exclusive(ctx, func(ctx context.Context) error { return h.persistObservations(ctx) })
	}
	if err != nil {
		h.setState("blocked")
		h.engine.Block()
		_, _ = h.repo.FinishOperation(ctx, c.OperationID, "pending-reconcile", "desired-committed/runtime-unconfirmed", fault.Public(err).Code)
		return op, err
	}
	if h.recovery && c.Desired == "enabled" {
		return op, nil
	}
	err = h.engine.Exclusive(ctx, func(ctx context.Context) error {
		var e error
		op, e = h.repo.FinishOperation(ctx, c.OperationID, "succeeded", "runtime-installed", "")
		return e
	})
	if err != nil {
		h.engine.Block()
		h.setState("blocked")
		return op, ownershipError(err)
	}
	h.refreshReady()
	return op, nil
}
