// Package core contains application-independent command admission and commit
// coordination. Concrete drivers and business owners are injected by the app.
package core

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	"fons.dev/fons/internal/control"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/jsonwire"
	"fons.dev/fons/internal/storage"
)

type Declaration struct {
	ID, ContractVersion, ModuleID, ExtensionID, ProviderID, Access string
	RetryWindowMS                                                  int64
}

// Input contains typed/default-normalized input and owner-derived target scope.
// Neither field is used as execution identity or authorization credentials.
type Input struct{ Normalized, Target json.RawMessage }

type Command interface {
	Declaration() Declaration
	Validate(json.RawMessage) (Input, error)
	ValidateTarget(json.RawMessage) (json.RawMessage, error)
	Plan(context.Context, ReadServices, Input) (any, error)
	Commit(context.Context, TxRepositories, any, string) (json.RawMessage, error)
	Query(context.Context, ReadServices, json.RawMessage) (json.RawMessage, error)
}

// Policy is supplied by the trusted composition root. It is checked at entry,
// in the atomic commit, and before a query/receipt result leaves the Host.
type Policy func(context.Context, string, json.RawMessage) error

// Planner is an optional trusted extension coordinator. It returns an
// owner-specific plan and a mandatory check of the original execution view.
// Only the coordinator sees the short commit transaction, never a processor.
type Planner func(context.Context, control.View, ReadServices, Input) (any, PlanCheck, error)
type PlanCheck func(context.Context, storage.Tx) error

type Options struct {
	IdempotencyScope string
	Policy           Policy
	Planner          Planner
	Now              func() time.Time
	MaxInFlight      int
	Deadline         time.Duration
	Queries          []QueryBinding
	Repositories     []RepositoryBinding
	// Checkpoint is a trusted test/diagnostic observer; no request can select it.
	// It runs outside SQL transactions at after-plan and after-commit, and inside
	// the short write at before-commit. Errors before COMMIT cause rollback.
	Checkpoint func(context.Context, string) error
}

type Result struct {
	OperationID    string          `json:"operation_id"`
	Outcome        string          `json:"outcome"`
	ResultContract string          `json:"result_contract"`
	Value          json.RawMessage `json:"value"`
}
type Window struct {
	ContractVersion string `json:"contract_version"`
	WindowEpoch     string `json:"window_epoch"`
	NowMS           int64  `json:"now_ms,string"`
	RetryWindowMS   int64  `json:"retry_window_ms,string"`
	RetiredBeforeMS int64  `json:"retired_before_ms,string"`
}

type Engine struct {
	db               storage.Database
	repo             control.Repository
	command          Command
	decl             Declaration
	opts             Options
	gate             Gate
	slots            chan struct{}
	mu               sync.RWMutex
	ready, blocked   bool
	generation       string
	sourceGeneration string
	queries          map[string]QueryBinding
	repositories     map[string]RepositoryBinding
}

func NewEngine(db storage.Database, repo control.Repository, command Command, opts Options) (*Engine, error) {
	if db == nil || repo == nil || command == nil {
		return nil, fault.New("INVALID_ARGUMENT", "command.registration")
	}
	d := command.Declaration()
	if d.ID == "" || d.ContractVersion == "" || d.ModuleID == "" || d.ExtensionID == "" || d.ProviderID == "" || d.Access != "deployment" || d.RetryWindowMS <= 0 {
		return nil, fault.New("INVALID_ARGUMENT", "command.declaration")
	}
	if opts.IdempotencyScope == "" || opts.Policy == nil {
		return nil, fault.New("INVALID_ARGUMENT", "command.identity-policy")
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.MaxInFlight == 0 {
		opts.MaxInFlight = 32
	}
	if opts.Deadline == 0 {
		opts.Deadline = 3 * time.Second
	}
	if opts.MaxInFlight < 1 || opts.MaxInFlight > 1024 || opts.Deadline < time.Millisecond {
		return nil, fault.New("INVALID_ARGUMENT", "command.budgets")
	}
	var source [16]byte
	if _, err := rand.Read(source[:]); err != nil {
		return nil, err
	}
	engine := &Engine{db: db, repo: repo, command: command, decl: d, opts: opts, slots: make(chan struct{}, opts.MaxInFlight), sourceGeneration: hex.EncodeToString(source[:])}
	if err := engine.registerRepositories(); err != nil {
		return nil, err
	}
	return engine, nil
}

// SetReady opens admission only for an unblocked instance. A blocked ownership
// term is never revived by a network reconnect or ordinary SetReady call.
func (e *Engine) SetReady(ready bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !ready {
		e.ready = false
		return
	}
	if e.blocked {
		return
	}
	if !e.ready {
		var b [16]byte
		if _, err := rand.Read(b[:]); err != nil {
			e.blocked = true
			return
		}
		e.generation = hex.EncodeToString(b[:])
	}
	e.ready = true
}
func (e *Engine) Block() { e.mu.Lock(); e.ready = false; e.blocked = true; e.mu.Unlock() }

// AdmissionState is a snapshot for diagnostics and shutdown. It never grants
// permission to execute a call or replace the checks under the commit gate.
func (e *Engine) AdmissionState() (ready, blocked bool) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.ready, e.blocked
}

func (e *Engine) Generation() string       { e.mu.RLock(); defer e.mu.RUnlock(); return e.generation }
func (e *Engine) Declaration() Declaration { return e.decl }

type gateContextKey struct{}
type heldGate struct {
	engine    *Engine
	exclusive bool
}

func (e *Engine) Exclusive(ctx context.Context, fn func(context.Context) error) error {
	if h, ok := ctx.Value(gateContextKey{}).(heldGate); ok && h.engine == e {
		return fault.New("INVALID_ARGUMENT", "gate.nested-control")
	}
	if err := e.gate.Lock(ctx); err != nil {
		return err
	}
	defer e.gate.Unlock()
	return fn(context.WithValue(ctx, gateContextKey{}, heldGate{e, true}))
}

// WithAdmission orders a short extension lookup or import with revocation.
// The caller must release admission before waiting for or running a processor.
func (e *Engine) WithAdmission(ctx context.Context, fn func(context.Context) error) error {
	if h, ok := ctx.Value(gateContextKey{}).(heldGate); ok && h.engine == e {
		return fault.New("INVALID_ARGUMENT", "gate.nested-admission")
	}
	if err := e.gate.RLock(ctx); err != nil {
		return err
	}
	defer e.gate.RUnlock()
	if _, err := e.admit(); err != nil {
		return err
	}
	return fn(context.WithValue(ctx, gateContextKey{}, heldGate{e, false}))
}

func (e *Engine) admit() (string, error) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if e.blocked {
		return "", fault.New("OWNERSHIP_LOST", "host.blocked")
	}
	if !e.ready {
		return "", fault.New("NOT_READY", "command.not-ready")
	}
	return e.generation, nil
}
func (e *Engine) begin(ctx context.Context) (context.Context, func(), error) {
	ctx, cancel := context.WithTimeout(ctx, e.opts.Deadline)
	if _, err := e.admit(); err != nil {
		cancel()
		return nil, nil, err
	}
	select {
	case e.slots <- struct{}{}:
		return ctx, func() { <-e.slots; cancel() }, nil
	default:
		cancel()
		return nil, nil, fault.New("RESOURCE_EXHAUSTED", "command.in-flight")
	}
}

func (e *Engine) authorize(ctx context.Context, action string, target json.RawMessage) error {
	return e.opts.Policy(ctx, action, target)
}
func (e *Engine) checkpoint(ctx context.Context, p string) error {
	if e.opts.Checkpoint != nil {
		return e.opts.Checkpoint(ctx, p)
	}
	return nil
}

func (e *Engine) Window(ctx context.Context, raw json.RawMessage) (Window, error) {
	ctx, done, err := e.begin(ctx)
	if err != nil {
		return Window{}, err
	}
	defer done()
	in, err := e.command.Validate(raw)
	if err != nil {
		return Window{}, err
	}
	if err = e.authorize(ctx, "command", in.Target); err != nil {
		return Window{}, err
	}
	w, err := e.repo.Window(ctx, nil, e.decl.ID)
	if err != nil {
		return Window{}, err
	}
	if err = e.authorize(ctx, "result", in.Target); err != nil {
		return Window{}, err
	}
	return Window{e.decl.ContractVersion, w.WindowEpoch, e.opts.Now().UnixMilli(), w.RetryWindowMS, w.RetiredBeforeMS}, nil
}

func (e *Engine) Invoke(ctx context.Context, operationID string, raw json.RawMessage) (Result, error) {
	ctx, done, err := e.begin(ctx)
	if err != nil {
		return Result{}, err
	}
	defer done()
	in, err := e.command.Validate(raw)
	if err != nil {
		return Result{}, err
	}
	if err = e.authorize(ctx, "command", in.Target); err != nil {
		return Result{}, err
	}
	issued, opEpoch, err := parseOperation(operationID)
	if err != nil {
		return Result{}, err
	}
	digest, err := jsonwire.Digest(map[string]any{"app_id": e.db.AppID(), "command_id": e.decl.ID, "contract_version": e.decl.ContractVersion, "idempotency_scope": e.opts.IdempotencyScope, "target_scope": in.Target, "input": in.Normalized})
	if err != nil {
		return Result{}, fault.New("INVALID_ARGUMENT", "command.digest")
	}
	key := control.ReceiptKey{CommandID: e.decl.ID, IdempotencyScope: e.opts.IdempotencyScope, OperationID: operationID}
	generation, err := e.admit()
	if err != nil {
		return Result{}, err
	}
	// Read control state from one short snapshot. Release it before replay
	// authorization or planning. The write transaction still rechecks all three.
	var view control.View
	var receipt *control.Receipt
	err = e.db.Read(ctx, func(ctx context.Context, tx storage.Tx) error {
		existing, err := e.repo.Receipt(ctx, tx, key)
		if err == nil {
			receipt = &existing
			return nil
		}
		if !isCode(err, "NOT_FOUND") {
			return err
		}
		w, err := e.repo.Window(ctx, tx, e.decl.ID)
		if err != nil {
			return err
		}
		if err = eligible(w, issued, opEpoch, e.opts.Now().UnixMilli()); err != nil {
			return err
		}
		view, err = e.repo.View(ctx, tx, e.decl.ModuleID, e.decl.ExtensionID)
		return err
	})
	if err != nil {
		return Result{}, e.storageError(err)
	}
	if receipt != nil {
		return e.replay(ctx, *receipt, digest, in.Target)
	}
	if view.Desired != "enabled" || (e.opts.Planner == nil && view.ProviderID != e.decl.ProviderID) {
		return Result{}, fault.New("NOT_READY", "command.provider")
	}
	reads := e.newReadSession(ctx)
	var plan any
	var check PlanCheck
	if e.opts.Planner == nil {
		plan, err = e.command.Plan(ctx, reads, in)
	} else {
		plan, check, err = e.opts.Planner(ctx, view, reads, in)
		if err == nil && check == nil {
			err = fault.New("NOT_READY", "plan.missing-check")
		}
	}
	dependencies, readErr := reads.seal()
	if err == nil {
		err = readErr
	}
	if err != nil {
		// Another attempt may have committed this same operation after the
		// initial receipt lookup but before our short plan read. Its atomic
		// receipt takes precedence over a now-stale business precondition.
		if existing, receiptErr := e.repo.Receipt(ctx, nil, key); receiptErr == nil {
			return e.replay(ctx, existing, digest, in.Target)
		} else if !isCode(receiptErr, "NOT_FOUND") {
			return Result{}, e.storageError(receiptErr)
		}
		return Result{}, err
	}
	if err = e.checkpoint(ctx, "after-plan"); err != nil {
		return Result{}, err
	}
	if err = e.gate.RLock(ctx); err != nil {
		return Result{}, err
	}
	defer e.gate.RUnlock()
	ctx = context.WithValue(ctx, gateContextKey{}, heldGate{e, false})
	currentGen, err := e.admit()
	if err != nil {
		return Result{}, err
	}
	if currentGen != generation {
		return Result{}, fault.New("STALE_PLAN", "plan.generation")
	}
	if err = e.authorize(ctx, "command", in.Target); err != nil {
		return Result{}, err
	}
	var result Result
	err = e.db.Write(ctx, e.db.Ownership().HostEpoch, func(txctx context.Context, tx storage.Tx) error {
		current, err := e.repo.View(txctx, tx, e.decl.ModuleID, e.decl.ExtensionID)
		if err != nil {
			return err
		}
		if current != view {
			return fault.New("STALE_PLAN", "plan.control-versions")
		}
		if check != nil {
			if err := check(txctx, tx); err != nil {
				return err
			}
		}
		if err = e.authorize(txctx, "command", in.Target); err != nil {
			return err
		}
		if existing, err := e.repo.Receipt(txctx, tx, key); err == nil {
			result, err = e.replay(txctx, existing, digest, in.Target)
			return err
		} else if !isCode(err, "NOT_FOUND") {
			return err
		}
		w, err := e.repo.Window(txctx, tx, e.decl.ID)
		if err != nil {
			return err
		}
		now := e.opts.Now().UnixMilli()
		if err = eligible(w, issued, opEpoch, now); err != nil {
			return err
		}
		if err = e.validateDependencies(txctx, tx, dependencies); err != nil {
			return err
		}
		scopeContext, cancelScope := context.WithCancel(txctx)
		repositories := &boundRepositories{engine: e, ctx: scopeContext, tx: tx, target: append(json.RawMessage(nil), in.Target...)}
		value, err := func() (json.RawMessage, error) {
			defer repositories.closed.Store(true)
			defer cancelScope()
			return e.command.Commit(txctx, repositories, plan, operationID)
		}()
		if err != nil {
			return err
		}
		if len(value) > 64*1024 || jsonwire.Validate(value) != nil {
			return fault.New("RESOURCE_EXHAUSTED", "command.result-bytes")
		}
		if err = e.authorize(txctx, "result", in.Target); err != nil {
			return err
		}
		result = Result{OperationID: operationID, Outcome: "succeeded", ResultContract: e.decl.ID + "@" + e.decl.ContractVersion, Value: value}
		receipt := control.Receipt{Key: key, IssuedAt: issued, WindowEpoch: opEpoch, ContractVersion: e.decl.ContractVersion, Digest: digest, Target: in.Target, Outcome: result.Outcome, ResultContract: result.ResultContract, Result: value, HostEpoch: e.db.Ownership().HostEpoch, SourceGeneration: e.sourceGeneration, CommittedAt: now, RetainUntil: issued + w.RetryWindowMS}
		if err = e.repo.PutReceipt(txctx, tx, receipt); err != nil {
			return err
		}
		return e.checkpoint(txctx, "before-commit")
	})
	if err != nil {
		return Result{}, e.storageError(err)
	}
	if err = e.checkpoint(ctx, "after-commit"); err != nil {
		return Result{}, fault.New("COMMIT_UNKNOWN", "command.response-lost")
	}
	if err = e.authorize(ctx, "result", in.Target); err != nil {
		return Result{}, err
	}
	return result, nil
}

func (e *Engine) Result(ctx context.Context, operationID string, target json.RawMessage) (Result, error) {
	ctx, done, err := e.begin(ctx)
	if err != nil {
		return Result{}, err
	}
	defer done()
	target, err = e.command.ValidateTarget(target)
	if err != nil {
		return Result{}, err
	}
	if err = e.authorize(ctx, "result", target); err != nil {
		return Result{}, err
	}
	if _, _, err = parseOperation(operationID); err != nil {
		return Result{}, err
	}
	r, err := e.repo.Receipt(ctx, nil, control.ReceiptKey{CommandID: e.decl.ID, IdempotencyScope: e.opts.IdempotencyScope, OperationID: operationID})
	if err != nil {
		return Result{}, e.storageError(err)
	}
	return e.replay(ctx, r, "", target)
}

func (e *Engine) Query(ctx context.Context, target json.RawMessage) (json.RawMessage, error) {
	ctx, done, err := e.begin(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	target, err = e.command.ValidateTarget(target)
	if err != nil {
		return nil, err
	}
	if err = e.authorize(ctx, "query", target); err != nil {
		return nil, err
	}
	reads := e.newReadSession(ctx)
	result, err := e.command.Query(ctx, reads, target)
	_, readErr := reads.seal()
	if err == nil {
		err = readErr
	}
	if err != nil {
		return nil, err
	}
	if err = e.authorize(ctx, "result", target); err != nil {
		return nil, err
	}
	return result, nil
}

func (e *Engine) replay(ctx context.Context, r control.Receipt, digest string, target json.RawMessage) (Result, error) {
	if err := e.authorize(ctx, "result", r.Target); err != nil {
		return Result{}, err
	}
	a, err := jsonwire.Canonical(target)
	if err != nil {
		return Result{}, err
	}
	b, err := jsonwire.Canonical(r.Target)
	if err != nil {
		return Result{}, err
	}
	if string(a) != string(b) {
		return Result{}, fault.New("NOT_FOUND", "receipt.target")
	}
	if digest != "" && digest != r.Digest {
		return Result{}, fault.New("CONFLICT", "operation.digest")
	}
	if r.Outcome != "succeeded" {
		return Result{}, fault.New(r.ErrorCode, "command.rejected")
	}
	return Result{OperationID: r.Key.OperationID, Outcome: r.Outcome, ResultContract: r.ResultContract, Value: r.Result}, nil
}

func (e *Engine) storageError(err error) error {
	if errors.Is(err, storage.ErrOwnershipLost) {
		e.Block()
		return fault.New("OWNERSHIP_LOST", "storage.epoch")
	}
	if errors.Is(err, storage.ErrCommitUnknown) {
		e.Block()
		return fault.New("COMMIT_UNKNOWN", "storage.commit-ack-lost")
	}
	return err
}

func isCode(err error, code string) bool {
	var f *fault.Error
	return errors.As(err, &f) && f.Code == code
}

func parseOperation(id string) (int64, string, error) {
	if len(id) != 79 || id[32] != '.' || id[46] != '.' {
		return 0, "", fault.New("INVALID_ARGUMENT", "operation.format")
	}
	parts := strings.Split(id, ".")
	if len(parts) != 3 || !lowerHex(parts[0]) || !lowerHex(parts[2]) {
		return 0, "", fault.New("INVALID_ARGUMENT", "operation.format")
	}
	for _, c := range parts[1] {
		if c < '0' || c > '9' {
			return 0, "", fault.New("INVALID_ARGUMENT", "operation.format")
		}
	}
	n, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil {
		return 0, "", fault.New("INVALID_ARGUMENT", "operation.format")
	}
	return n, parts[0], nil
}
func lowerHex(s string) bool {
	if len(s) != 32 {
		return false
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}
func eligible(w control.Window, issued int64, epoch string, now int64) error {
	if epoch != w.WindowEpoch {
		return fault.New("CONFLICT", "operation.epoch-expired")
	}
	cutoff := now - w.RetryWindowMS
	if w.RetiredBeforeMS > cutoff {
		cutoff = w.RetiredBeforeMS
	}
	if issued < cutoff {
		return fault.New("CONFLICT", "operation.expired")
	}
	if issued > now {
		return fault.New("INVALID_ARGUMENT", "operation.future-time")
	}
	if issued > math.MaxInt64-w.RetryWindowMS {
		return fault.New("INVALID_ARGUMENT", "operation.time-overflow")
	}
	return nil
}
