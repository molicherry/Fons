//go:build fons_wasm

// Package wasm runs one anonymous WASI command per call. A prepared release
// owns its compiled code, never a live guest, grant or database connection.
package wasm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"sync"
	"time"

	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/jsonwire"
	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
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
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

func invalid() error   { return fault.New("INVALID_ARGUMENT", "plugin.protocol-invalid") }
func exhausted() error { return fault.New("RESOURCE_EXHAUSTED", "plugin.resource-limit") }

func decodeResponse(data []byte, id string) (Response, error) {
	var v Response
	if jsonwire.StrictDecode(data, &v) != nil || v.ABI != ABI || v.InvocationID != id || id == "" {
		return Response{}, invalid()
	}
	// Presence matters, including a forbidden field explicitly set to null.
	var fields map[string]json.RawMessage
	if json.Unmarshal(data, &fields) != nil || fields["ok"] == nil {
		return Response{}, invalid()
	}
	if !v.OK {
		if len(fields) != 4 || v.Error == nil || v.Error.Code != "rejected" {
			return Response{}, invalid()
		}
		var e map[string]json.RawMessage
		if json.Unmarshal(fields["error"], &e) != nil || e["message"] == nil {
			return Response{}, invalid()
		}
		return Response{}, fault.New("INVALID_ARGUMENT", "plugin.rejected")
	}
	if fields["error"] != nil || v.Result == nil || (fields["plan"] != nil && (v.Plan == nil || v.Plan.Contract == "" || v.Plan.Value == nil)) {
		return Response{}, invalid()
	}
	return v, nil
}

// Queue slots cover the entire wait, including waiting for the global pool.
// A busy provider cannot occupy global execution slots with queued work.
type Host struct {
	programs, running, queued chan struct{}
}

func NewHost() *Host {
	return &Host{make(chan struct{}, maxPrograms), make(chan struct{}, maxRunning), make(chan struct{}, maxQueued)}
}

type Program struct {
	host    *Host
	rt      wazero.Runtime
	code    wazero.CompiledModule
	local   chan struct{}
	mu      sync.Mutex
	retired bool
	active  int
	drained chan struct{}
}

func (h *Host) Compile(ctx context.Context, data []byte) (*Program, error) {
	if len(data) == 0 || len(data) > MaxModuleBytes {
		return nil, exhausted()
	}
	select {
	case h.programs <- struct{}{}:
	default:
		return nil, exhausted()
	}
	// The manager keeps one of these per selected immutable release. A separate
	// runtime lets two releases with identical wasm bytes retire independently.
	rt := wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfig().WithMemoryLimitPages(memoryPages).WithCloseOnContextDone(true))
	p := &Program{host: h, rt: rt, local: make(chan struct{}, maxPerProvider), drained: make(chan struct{})}
	code, err := rt.CompileModule(ctx, data)
	if err == nil && compatible(code) {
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

// Exact imports observed with Go 1.26.0. WASI has no preopened directories,
// environment, extra descriptors or network listeners. All parameters and
// results are i32 except the clock precision and proc_exit's empty result.
func compatible(code wazero.CompiledModule) bool {
	start := code.ExportedFunctions()["_start"]
	if start == nil || len(start.ParamTypes()) != 0 || len(start.ResultTypes()) != 0 ||
		len(code.ImportedMemories()) != 0 || code.ExportedMemories()["memory"] == nil {
		return false
	}
	wasi := map[string]int{
		"sched_yield": 0, "proc_exit": 1, "args_get": 2, "args_sizes_get": 2,
		"clock_time_get": 3, "environ_get": 2, "environ_sizes_get": 2, "fd_write": 4,
		"random_get": 2, "poll_oneoff": 4, "fd_close": 1, "fd_read": 4,
		"fd_fdstat_get": 2, "fd_fdstat_set_flags": 2, "fd_prestat_get": 2, "fd_prestat_dir_name": 3,
	}
	queries := map[string]int{"query_open": 2, "query_len": 1, "query_read": 3, "query_close": 1}
	for _, f := range code.ImportedFunctions() {
		mod, name, _ := f.Import()
		var n int
		var ok bool
		switch mod {
		case wasi_snapshot_preview1.ModuleName:
			n, ok = wasi[name]
		case "fons_query_v1":
			n, ok = queries[name]
		}
		if !ok || len(f.ParamTypes()) != n {
			return false
		}
		for i, t := range f.ParamTypes() {
			want := api.ValueTypeI32
			if name == "clock_time_get" && i == 1 {
				want = api.ValueTypeI64
			}
			if t != want {
				return false
			}
		}
		if name == "proc_exit" {
			if len(f.ResultTypes()) != 0 {
				return false
			}
		} else if !bytes.Equal(f.ResultTypes(), []byte{api.ValueTypeI32}) {
			return false
		}
	}
	return true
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
		p.close()
	}
}
func (p *Program) close() {
	_ = p.rt.Close(context.Background())
	<-p.host.programs
	close(p.drained)
}

// Retire closes admission immediately. Only the last caller releases code.
func (p *Program) Retire() <-chan struct{} {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.retired {
		p.retired = true
		if p.active == 0 {
			p.close()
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
	data, err := json.Marshal(req)
	if err != nil || req.ABI != ABI || req.InvocationID == "" || req.BindingRevision < 1 || req.ConfigRevision < 1 || admit == nil {
		return Response{}, invalid()
	}
	if len(data) > maxIO {
		return Response{}, exhausted()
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
	// No Host map is indexed by guest-supplied identity. All handles and bytes
	// become unreachable when this invocation and its context are released.
	session := &querySession{query: query, handles: make(map[int32][]byte)}
	ctx = context.WithValue(ctx, sessionKey{}, session)
	cfg := wazero.NewModuleConfig().WithName("").WithStartFunctions().WithArgs("processor").
		WithStdin(bytes.NewReader(data)).WithStdout(stdout).WithStderr(stderr).
		WithSysNanotime().WithSysWalltime()
	mod, err := p.rt.InstantiateModule(ctx, p.code, cfg)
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
