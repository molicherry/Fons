// Command p2-processor measures the processor/v1 transport through wazero using a
// real Go guest compiled to wasip1, and compares it with an equivalent in-process
// Go function.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"sync"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
	"github.com/tetratelabs/wazero/sys"
)

const (
	maxRequestBytes  = 64 << 10
	maxResponseBytes = 64 << 10
	rowsVisibleToGuest = 42
)

type guestRequest struct {
	ContractVersion string `json:"contract_version"`
	InvocationID    string `json:"invocation_id"`
	Input           struct {
		Value       int64 `json:"value"`
		SleepMS     int64 `json:"sleep_ms,omitempty"`
		OutputBytes int   `json:"output_bytes,omitempty"`
		Malformed   bool  `json:"malformed,omitempty"`
	} `json:"input"`
}

type guestResponse struct {
	ContractVersion string `json:"contract_version"`
	InvocationID    string `json:"invocation_id"`
	Result          struct {
		Value    int64  `json:"value"`
		RowCount string `json:"row_count"`
	} `json:"result"`
}

type step struct {
	Name    string         `json:"name"`
	OK      bool           `json:"ok"`
	Detail  string         `json:"detail,omitempty"`
	Metrics map[string]any `json:"metrics,omitempty"`
	Error   string         `json:"error,omitempty"`
}

type report struct {
	Experiment  string         `json:"experiment"`
	StartedAt   string         `json:"started_at"`
	FinishedAt  string         `json:"finished_at"`
	Environment map[string]any `json:"environment"`
	Steps       []step         `json:"steps"`
	Verdict     string         `json:"verdict"`
}

type limitedBuffer struct {
	buf   bytes.Buffer
	limit int
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	if l.buf.Len()+len(p) > l.limit {
		return 0, fmt.Errorf("response exceeded %d bytes", l.limit)
	}
	return l.buf.Write(p)
}

type runner struct {
	rt       wazero.Runtime
	compiled wazero.CompiledModule
	timeout  time.Duration
}

func newRunner(ctx context.Context, wasmPath string, memoryPages uint32) (*runner, time.Duration, error) {
	rc := wazero.NewRuntimeConfigCompiler().
		WithCloseOnContextDone(true).
		WithMemoryLimitPages(memoryPages)
	rt := wazero.NewRuntimeWithConfig(ctx, rc)
	if _, err := wasi_snapshot_preview1.Instantiate(ctx, rt); err != nil {
		rt.Close(ctx)
		return nil, 0, fmt.Errorf("instantiate wasi: %w", err)
	}
	_, err := rt.NewHostModuleBuilder("fons").
		NewFunctionBuilder().
		WithFunc(func() int64 { return rowsVisibleToGuest }).
		Export("count_rows").
		Instantiate(ctx)
	if err != nil {
		rt.Close(ctx)
		return nil, 0, fmt.Errorf("instantiate host module: %w", err)
	}

	wasmBytes, err := os.ReadFile(wasmPath)
	if err != nil {
		rt.Close(ctx)
		return nil, 0, err
	}
	start := time.Now()
	compiled, err := rt.CompileModule(ctx, wasmBytes)
	coldCompile := time.Since(start)
	if err != nil {
		rt.Close(ctx)
		return nil, 0, fmt.Errorf("compile module: %w", err)
	}
	return &runner{rt: rt, compiled: compiled, timeout: 3 * time.Second}, coldCompile, nil
}

type callResult struct {
	response guestResponse
	elapsed  time.Duration
}

func (r *runner) invoke(ctx context.Context, req guestRequest, timeout time.Duration) (callResult, error) {
	raw, err := json.Marshal(req)
	if err != nil {
		return callResult{}, err
	}
	if len(raw) > maxRequestBytes {
		return callResult{}, fmt.Errorf("request of %d bytes exceeds %d", len(raw), maxRequestBytes)
	}
	stdout := &limitedBuffer{limit: maxResponseBytes}
	stderr := &bytes.Buffer{}
	cfg := wazero.NewModuleConfig().
		WithStdin(bytes.NewReader(raw)).
		WithStdout(stdout).
		WithStderr(stderr).
		WithSysNanotime().
		WithSysWalltime().
		WithArgs("processor")

	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	start := time.Now()
	_, err = r.rt.InstantiateModule(callCtx, r.compiled, cfg)
	elapsed := time.Since(start)
	if err != nil {
		var exitErr *sys.ExitError
		if !errors.As(err, &exitErr) || exitErr.ExitCode() != 0 {
			return callResult{elapsed: elapsed}, fmt.Errorf("instantiate: %w (stderr: %s)", err, truncate(stderr.String(), 200))
		}
	}
	if stdout.buf.Len() == 0 {
		return callResult{elapsed: elapsed}, fmt.Errorf("empty stdout (stderr: %s)", truncate(stderr.String(), 200))
	}
	var resp guestResponse
	if err := json.Unmarshal(stdout.buf.Bytes(), &resp); err != nil {
		return callResult{elapsed: elapsed}, fmt.Errorf("decode response: %w (stdout: %s)", err, truncate(stdout.buf.String(), 120))
	}
	if resp.ContractVersion != "processor/v1" || resp.InvocationID != req.InvocationID {
		return callResult{elapsed: elapsed}, fmt.Errorf("response envelope mismatch: %q %q", resp.ContractVersion, resp.InvocationID)
	}
	return callResult{response: resp, elapsed: elapsed}, nil
}

// referenceDouble is the in-process equivalent of the guest transformation.
func referenceDouble(v int64) int64 { return v * 2 }

func main() {
	wasmPath := flag.String("wasm", "p2-processor/processor.wasm", "path to the compiled wasip1 guest")
	out := flag.String("out", "evidence/p2-processor.json", "evidence output path")
	flag.Parse()

	ctx := context.Background()
	rep := report{
		Experiment: "P2 processor/v1 over wazero with a real Go wasip1 guest",
		StartedAt:  time.Now().UTC().Format(time.RFC3339Nano),
		Environment: map[string]any{
			"go_version": runtime.Version(),
			"host_os":    runtime.GOOS,
			"host_arch":  runtime.GOARCH,
			"max_request_bytes":  maxRequestBytes,
			"max_response_bytes": maxResponseBytes,
			"memory_limit_pages": 2048,
		},
	}

	r, coldCompile, err := newRunner(ctx, *wasmPath, 2048)
	if err != nil {
		fail(rep, *out, "runtime setup", err)
	}
	defer r.rt.Close(ctx)

	info, err := os.Stat(*wasmPath)
	if err != nil {
		fail(rep, *out, "stat wasm", err)
	}
	rep.Environment["wasm_bytes"] = info.Size()
	rep.Steps = append(rep.Steps, step{
		Name: "guest compiled", OK: true,
		Detail: fmt.Sprintf("%s compiled in %s", *wasmPath, coldCompile.Round(time.Microsecond)),
		Metrics: map[string]any{"cold_compile_ms": float64(coldCompile.Microseconds()) / 1000},
	})

	rep.Steps = append(rep.Steps, roundTrip(ctx, r))
	rep.Steps = append(rep.Steps, readOnlyImport(ctx, r))
	rep.Steps = append(rep.Steps, rejectsMalformedResponse(ctx, r))
	rep.Steps = append(rep.Steps, enforcesResponseLimit(ctx, r))
	rep.Steps = append(rep.Steps, enforcesDeadline(ctx, r))
	rep.Steps = append(rep.Steps, latencyComparison(ctx, r))
	rep.Steps = append(rep.Steps, concurrentInstances(ctx, r))

	rep.Verdict = "passed"
	for _, s := range rep.Steps {
		if !s.OK {
			rep.Verdict = "failed"
		}
	}
	rep.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
	write(*out, rep)
	if rep.Verdict != "passed" {
		os.Exit(1)
	}
}

func roundTrip(ctx context.Context, r *runner) step {
	req := guestRequest{ContractVersion: "processor/v1", InvocationID: "inv-roundtrip-1"}
	req.Input.Value = 21
	res, err := r.invoke(ctx, req, r.timeout)
	if err != nil {
		return step{Name: "Go guest round trip", OK: false, Error: err.Error()}
	}
	ok := res.response.Result.Value == 42
	return step{
		Name:   "Go guest round trip",
		OK:     ok,
		Detail: fmt.Sprintf("input 21 -> result %d in %s", res.response.Result.Value, res.elapsed.Round(time.Microsecond)),
		Metrics: map[string]any{"elapsed_ms": float64(res.elapsed.Microseconds()) / 1000},
	}
}

func readOnlyImport(ctx context.Context, r *runner) step {
	req := guestRequest{ContractVersion: "processor/v1", InvocationID: "inv-import-1"}
	req.Input.Value = 1
	res, err := r.invoke(ctx, req, r.timeout)
	if err != nil {
		return step{Name: "read-only host import", OK: false, Error: err.Error()}
	}
	ok := res.response.Result.RowCount == "42"
	return step{
		Name:    "read-only host import",
		OK:      ok,
		Detail:  fmt.Sprintf("guest saw row_count=%q (64-bit integer encoded as a decimal string)", res.response.Result.RowCount),
		Metrics: map[string]any{"row_count": res.response.Result.RowCount},
	}
}

func rejectsMalformedResponse(ctx context.Context, r *runner) step {
	req := guestRequest{ContractVersion: "processor/v1", InvocationID: "inv-malformed-1"}
	req.Input.Malformed = true
	_, err := r.invoke(ctx, req, r.timeout)
	return step{
		Name:    "malformed guest response rejected",
		OK:      err != nil,
		Detail:  fmt.Sprintf("host rejected truncated JSON with: %v", err),
		Metrics: map[string]any{"rejected": err != nil},
	}
}

func enforcesResponseLimit(ctx context.Context, r *runner) step {
	req := guestRequest{ContractVersion: "processor/v1", InvocationID: "inv-oversize-1"}
	req.Input.OutputBytes = maxResponseBytes * 2
	_, err := r.invoke(ctx, req, r.timeout)
	return step{
		Name:   "oversized response rejected",
		OK:     err != nil,
		Detail: fmt.Sprintf("guest tried to write %d bytes; host limit is %d: %v", maxResponseBytes*2, maxResponseBytes, err),
	}
}

func enforcesDeadline(ctx context.Context, r *runner) step {
	req := guestRequest{ContractVersion: "processor/v1", InvocationID: "inv-deadline-1"}
	req.Input.Value = 1
	req.Input.SleepMS = 2000
	start := time.Now()
	_, err := r.invoke(ctx, req, 200*time.Millisecond)
	elapsed := time.Since(start)
	ok := err != nil && elapsed < 1500*time.Millisecond
	return step{
		Name:    "deadline terminates the guest",
		OK:      ok,
		Detail:  fmt.Sprintf("2s guest call cancelled after %s: %v", elapsed.Round(time.Millisecond), err),
		Metrics: map[string]any{"elapsed_ms": elapsed.Milliseconds()},
	}
}

func latencyComparison(ctx context.Context, r *runner) step {
	const warmup, iterations = 5, 150
	req := guestRequest{ContractVersion: "processor/v1", InvocationID: "inv-bench"}
	for i := 0; i < warmup; i++ {
		req.InvocationID = fmt.Sprintf("inv-bench-warm-%d", i)
		req.Input.Value = int64(i)
		if _, err := r.invoke(ctx, req, r.timeout); err != nil {
			return step{Name: "latency comparison", OK: false, Error: err.Error()}
		}
	}

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)

	wasmDurations := make([]time.Duration, 0, iterations)
	for i := 0; i < iterations; i++ {
		req.InvocationID = fmt.Sprintf("inv-bench-%d", i)
		req.Input.Value = int64(i)
		res, err := r.invoke(ctx, req, r.timeout)
		if err != nil {
			return step{Name: "latency comparison", OK: false, Error: err.Error()}
		}
		if res.response.Result.Value != int64(i)*2 {
			return step{Name: "latency comparison", OK: false, Error: "wrong result during benchmark"}
		}
		wasmDurations = append(wasmDurations, res.elapsed)
	}

	const nativeIterations = 50_000_000
	var sink int64
	nativeStart := time.Now()
	for i := 0; i < nativeIterations; i++ {
		sink += referenceDouble(int64(i))
	}
	nativeElapsed := time.Since(nativeStart)
	perCallNs := float64(nativeElapsed.Nanoseconds()) / float64(nativeIterations)
	_ = sink
	runtime.ReadMemStats(&after)

	return step{
		Name:   "latency comparison against in-process Go",
		OK:     true,
		Detail: fmt.Sprintf("wasm p50=%s p95=%s; equivalent Go call %.3fns; heap growth during %d wasm calls %d KiB",
			percentile(wasmDurations, 0.50), percentile(wasmDurations, 0.95), perCallNs, iterations,
			(after.HeapAlloc-before.HeapAlloc)/1024),
		Metrics: map[string]any{
			"wasm_calls":            iterations,
			"wasm_p50_us":           float64(percentile(wasmDurations, 0.50).Microseconds()),
			"wasm_p95_us":           float64(percentile(wasmDurations, 0.95).Microseconds()),
			"wasm_mean_us":          float64(mean(wasmDurations).Microseconds()),
			"go_call_ns":            perCallNs,
			"heap_growth_kib":       (after.HeapAlloc - before.HeapAlloc) / 1024,
		},
	}
}

func concurrentInstances(ctx context.Context, r *runner) step {
	const workers, perWorker = 8, 25
	var wg sync.WaitGroup
	var mu sync.Mutex
	failures := 0
	start := time.Now()
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < perWorker; i++ {
				req := guestRequest{ContractVersion: "processor/v1", InvocationID: fmt.Sprintf("inv-conc-%d-%d", w, i)}
				req.Input.Value = int64(w*100 + i)
				res, err := r.invoke(ctx, req, r.timeout)
				if err != nil || res.response.Result.Value != int64(w*100+i)*2 {
					mu.Lock()
					failures++
					mu.Unlock()
				}
			}
		}(w)
	}
	wg.Wait()
	elapsed := time.Since(start)
	total := workers * perWorker
	return step{
		Name:    "concurrent bounded instances",
		OK:      failures == 0,
		Detail:  fmt.Sprintf("%d calls across %d workers in %s (%d failures)", total, workers, elapsed.Round(time.Millisecond), failures),
		Metrics: map[string]any{"calls": total, "workers": workers, "failures": failures, "elapsed_ms": elapsed.Milliseconds()},
	}
}

func percentile(d []time.Duration, p float64) time.Duration {
	if len(d) == 0 {
		return 0
	}
	s := append([]time.Duration(nil), d...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	idx := int(float64(len(s)-1) * p)
	return s[idx]
}

func mean(d []time.Duration) time.Duration {
	if len(d) == 0 {
		return 0
	}
	var sum time.Duration
	for _, v := range d {
		sum += v
	}
	return sum / time.Duration(len(d))
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

func fail(rep report, out, name string, err error) {
	rep.Steps = append(rep.Steps, step{Name: name, OK: false, Error: err.Error()})
	rep.Verdict = "failed"
	rep.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
	write(out, rep)
	os.Exit(1)
}

func write(out string, rep report) {
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		fmt.Fprintln(os.Stderr, "mkdir:", err)
	}
	b, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		fmt.Fprintln(os.Stderr, "marshal:", err)
		return
	}
	if err := os.WriteFile(out, append(b, '\n'), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, "write:", err)
		return
	}
	fmt.Printf("verdict=%s steps=%d evidence=%s\n", rep.Verdict, len(rep.Steps), out)
	for _, s := range rep.Steps {
		status := "PASS"
		if !s.OK {
			status = "FAIL"
		}
		fmt.Printf("[%s] %s — %s%s\n", status, s.Name, s.Detail, s.Error)
	}
}
