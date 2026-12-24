//go:build fons_wasm

// Package wasm runs one anonymous WASI command per call. A prepared release
// owns its compiled code, never a live guest, grant or database connection.
package wasm

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"sync"
	"time"
	"unicode/utf8"

	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/jsonwire"
	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
	"github.com/tetratelabs/wazero/sys"
)

const (
	ABI            = "processor/v1"
	MaxModuleBytes = 8 << 20
	maxPrograms    = 9 // eight providers and one replacement
	memoryPages    = 512
	maxIO          = 64 << 10
	maxLog         = 8 << 10
	maxRunning     = 4
	maxPerProvider = 2
	maxQueued      = 8
	callTimeout    = 1500 * time.Millisecond
)

type Contract struct {
	ID      string `json:"id"`
	Version string `json:"version"`
}
type Provider struct {
	ID         string `json:"id"`
	Release    string `json:"release"`
	Generation string `json:"generation"`
}
type Request struct {
	ABI             string          `json:"abi"`
	InvocationID    string          `json:"invocation_id"`
	Provider        Provider        `json:"provider"`
	Contract        Contract        `json:"contract"`
	BindingRevision int64           `json:"binding_revision,string"`
	ConfigRevision  int64           `json:"config_revision,string"`
	Input           json.RawMessage `json:"input"`
	Snapshot        json.RawMessage `json:"snapshot"`
	Config          json.RawMessage `json:"config"`
}
type Plan struct {
	Contract string          `json:"contract"`
	Value    json.RawMessage `json:"value"`
}
type Response struct {
	ABI          string          `json:"abi"`
	InvocationID string          `json:"invocation_id"`
	OK           bool            `json:"ok"`
	Result       json.RawMessage `json:"result"`
	Plan         *Plan           `json:"plan,omitempty"`
	Error        *struct {
		Code    string                     `json:"code"`
		Message string                     `json:"message"`
		Details map[string]json.RawMessage `json:"details,omitempty"`
	} `json:"error,omitempty"`
}

func invalid() error   { return fault.New("INVALID_ARGUMENT", "plugin.protocol-invalid") }
func exhausted() error { return fault.New("RESOURCE_EXHAUSTED", "plugin.resource-limit") }

func decodeResponse(data []byte, id string) (Response, error) {
	var v Response
	if jsonwire.StrictDecode(data, &v) != nil || v.ABI != ABI || v.InvocationID != id || !opaque(id) {
		return Response{}, invalid()
	}
	// Presence matters, including a forbidden field explicitly set to null.
	var fields map[string]json.RawMessage
	if json.Unmarshal(data, &fields) != nil || fields["ok"] == nil {
		return Response{}, invalid()
	}
	if !v.OK {
		if len(fields) != 4 || v.Error == nil || v.Error.Code != "rejected" || len(v.Error.Details) != 0 {
			return Response{}, invalid()
		}
		var e map[string]json.RawMessage
		if json.Unmarshal(fields["error"], &e) != nil || e["message"] == nil {
			return Response{}, invalid()
		}
		return Response{}, fault.New("INVALID_ARGUMENT", "plugin.rejected")
	}
	if fields["error"] != nil || v.Result == nil || (fields["plan"] != nil && (v.Plan == nil || v.Plan.Contract == "" || utf8.RuneCountInString(v.Plan.Contract) > 255 || v.Plan.Value == nil)) {
		return Response{}, invalid()
	}
	return v, nil
}

// Queue slots cover the entire wait, including waiting for the global pool.
// A busy provider cannot occupy global execution slots with queued work.
type Host struct {
	programs, running, queued chan struct{}
	buffers                   startupCache
	mu                        sync.Mutex // protects image ownership and program slots
	spare                     *image
}

func NewHost() *Host {
	return &Host{
		programs: make(chan struct{}, maxPrograms),
		running:  make(chan struct{}, maxRunning),
		queued:   make(chan struct{}, maxQueued),
		buffers:  make(startupCache, maxRunning),
	}
}

type Program struct {
	host *Host
	*image
	local   chan struct{}
	mu      sync.Mutex
	retired bool
	active  int
	drained chan struct{}
}

func (h *Host) Compile(ctx context.Context, data []byte) (*Program, error) {
	return h.compile(ctx, "", data)
}

func (h *Host) compile(ctx context.Context, release string, data []byte) (*Program, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(data) == 0 || len(data) > MaxModuleBytes {
		return nil, exhausted()
	}
	key := imageKey{release: release}
	if release != "" {
		key.module = sha256.Sum256(data)
	}
	img, err := h.reserve(key)
	if err != nil {
		return nil, err
	}
	p := &Program{host: h, image: img, local: make(chan struct{}, maxPerProvider), drained: make(chan struct{})}
	if img.code != nil {
		if err = ctx.Err(); err != nil {
			p.Retire()
			return nil, err
		}
		return p, nil
	}
	// Distinct releases always have independent runtimes and lifetimes.
	rt := wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfig().WithMemoryLimitPages(memoryPages).WithCloseOnContextDone(true))
	img.rt = rt
	data = compilationInput(ctx, data)
	code, err := rt.CompileModule(ctx, data)
	if err == nil && compatible(code, data) {
		p.code = code
		if _, err = wasi_snapshot_preview1.Instantiate(ctx, rt); err == nil {
			err = installQueries(ctx, rt)
		}
		if err == nil && ctx.Err() == nil {
			return p, nil
		}
	}
	p.Retire()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return nil, fault.New("UNSUPPORTED_VERSION", "plugin.incompatible")
}

func (p *Program) acquire(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case p.local <- struct{}{}:
		select {
		case p.host.running <- struct{}{}:
			return nil
		default:
			<-p.local
		}
	default:
	}
	select {
	case p.host.queued <- struct{}{}:
		defer func() { <-p.host.queued }()
	default:
		return exhausted()
	}
	select {
	case p.local <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case p.host.running <- struct{}{}:
		return nil
	case <-ctx.Done():
		<-p.local
		return ctx.Err()
	}
}
func (p *Program) release() { <-p.host.running; <-p.local }

func (p *Program) finish() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.active--
	if p.active == 0 && p.retired {
		p.close(false)
	}
}
func (p *Program) close(keep bool) {
	p.host.releaseImage(p.image, keep)
	p.image = nil
	close(p.drained)
}

// Retire closes admission immediately. Only the last caller releases code.
func (p *Program) Retire() <-chan struct{} { return p.retire(false) }

// Disable is for a confirmed disable only. An active program takes the normal
// retirement path. Even on reuse queued callers only see a retired program.
func (p *Program) Disable() <-chan struct{} { return p.retire(true) }

func (p *Program) retire(keep bool) <-chan struct{} {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.retired {
		p.retired = true
		if p.active == 0 {
			p.close(keep)
		}
	}
	return p.drained
}

type output struct {
	bytes.Buffer
	remaining         int
	overflow, discard bool
}

func (w *output) Write(data []byte) (int, error) {
	if len(data) > w.remaining {
		w.overflow = true
		return 0, io.ErrShortWrite
	}
	w.remaining -= len(data)
	if w.discard {
		return len(data), nil
	}
	return w.Buffer.Write(data)
}

// Admit checks the captured execution generation again after queueing. The
// gate is released before instantiation. Query has its own admission checks.
func (p *Program) Invoke(ctx context.Context, req Request, admit func(context.Context) error, query Query) (Response, error) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	if admit == nil {
		return Response{}, invalid()
	}
	data, err := encodeRequest(req)
	if err != nil {
		return Response{}, err
	}
	if err = p.acquire(ctx); err != nil {
		return Response{}, err
	}
	defer p.release()
	if err = ctx.Err(); err != nil {
		return Response{}, err
	}
	if err = admit(ctx); err != nil {
		return Response{}, err
	}
	p.mu.Lock()
	if p.retired {
		p.mu.Unlock()
		return Response{}, fault.New("STALE_PLAN", "plugin.retired")
	}
	p.active++
	p.mu.Unlock()
	defer p.finish()

	stdout := &output{remaining: maxIO}
	stderr := &output{remaining: maxLog, discard: true}
	// No Host map is indexed by guest-supplied identity. All query handles and
	// responses become unreachable when this invocation and its context are released.
	session := &querySession{query: query, handles: make(map[int32][]byte)}
	ctx = context.WithValue(ctx, sessionKey{}, session)
	cfg := wazero.NewModuleConfig().WithName("").WithStartFunctions().WithArgs("processor").
		WithStdin(bytes.NewReader(data)).WithStdout(stdout).WithStderr(stderr).
		WithSysNanotime().WithSysWalltime()
	memory := invocationMemory{cache: p.host.buffers}
	defer memory.release()
	mod, err := p.rt.InstantiateModule(memory.context(ctx), p.code, cfg)
	if err == nil {
		defer mod.Close(context.Background())
		_, err = mod.ExportedFunction("_start").Call(ctx)
	}
	if ctx.Err() != nil {
		return Response{}, ctx.Err()
	}
	if stdout.overflow || stderr.overflow {
		return Response{}, exhausted()
	}
	if session.failed != nil {
		return Response{}, session.failed
	}
	if err != nil {
		var exit *sys.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 0 {
			return Response{}, fault.New("INTERNAL", "plugin.trap")
		}
	}
	return decodeResponse(stdout.Bytes(), req.InvocationID)
}
