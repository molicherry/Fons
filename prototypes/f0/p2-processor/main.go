// Command p2-processor validates the documented processor/v1 envelope through
// wazero with a real Go wasip1 guest and the four fons_query_v1 imports.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
	"github.com/tetratelabs/wazero/sys"
)

const (
	maxRequestBytes  = 64 << 10
	maxResponseBytes = 64 << 10
	maxStderrBytes   = 8 << 10
	memoryPages      = 2048
	// p95Budget is registered before measurement; the run fails if the real
	// p95 exceeds it instead of adapting the threshold to the result.
	p95Budget = 50 * time.Millisecond
)

type providerRef struct {
	ID         string `json:"id"`
	Release    string `json:"release"`
	Generation string `json:"generation"`
}

type contractRef struct {
	ID      string `json:"id"`
	Version string `json:"version"`
}

type request struct {
	ABI             string         `json:"abi"`
	InvocationID    string         `json:"invocation_id"`
	Provider        providerRef    `json:"provider"`
	Contract        contractRef    `json:"contract"`
	BindingRevision string         `json:"binding_revision"`
	ConfigRevision  string         `json:"config_revision"`
	Input           map[string]any `json:"input"`
	Snapshot        map[string]any `json:"snapshot"`
	Config          map[string]any `json:"config"`
}

type errorBody struct {
	Code    string          `json:"code"`
	Message string          `json:"message"`
	Details json.RawMessage `json:"details,omitempty"`
}

type responseEnvelope struct {
	ABI          string          `json:"abi"`
	InvocationID string          `json:"invocation_id"`
	OK           *bool           `json:"ok"`
	Result       json.RawMessage `json:"result"`
	Plan         json.RawMessage `json:"plan"`
	Error        *errorBody      `json:"error"`
}

type outcome struct {
	raw         []byte
	response    responseEnvelope
	elapsed     time.Duration
	stdoutBytes int
	stderrBytes int
	stderr      string
	deps        []string
	instance    string
	instantiate time.Duration
	reclaimed   bool
}

type step struct {
	CaseID   string         `json:"case_id,omitempty"`
	Status   string         `json:"status,omitempty"`
	Expected string         `json:"expected,omitempty"`
	Name     string         `json:"name"`
	OK       bool           `json:"ok"`
	Detail   string         `json:"detail,omitempty"`
	Error    string         `json:"error,omitempty"`
	Metrics  map[string]any `json:"metrics,omitempty"`
	Envelope string         `json:"envelope,omitempty"`
}

type report struct {
	Experiment  string         `json:"experiment"`
	StartedAt   string         `json:"started_at"`
	FinishedAt  string         `json:"finished_at"`
	Environment map[string]any `json:"environment"`
	Steps       []step         `json:"steps"`
	Verdict     string         `json:"verdict"`
	Cases       []caseEvidence `json:"cases"`
}

type caseEvidence struct {
	ID       string         `json:"id"`
	CaseID   string         `json:"case_id"`
	Status   string         `json:"status"`
	Expected string         `json:"expected"`
	Actual   string         `json:"actual"`
	Metrics  map[string]any `json:"metrics,omitempty"`
}

type limitedBuffer struct {
	buf      bytes.Buffer
	limit    int
	exceeded bool
}

var errLimit = errors.New("buffer limit exceeded")

func (l *limitedBuffer) Write(p []byte) (int, error) {
	if l.exceeded {
		return 0, errLimit
	}
	if l.buf.Len()+len(p) > l.limit {
		l.exceeded = true
		return 0, errLimit
	}
	return l.buf.Write(p)
}

func (l *limitedBuffer) Bytes() []byte  { return l.buf.Bytes() }
func (l *limitedBuffer) Len() int       { return l.buf.Len() }
func (l *limitedBuffer) String() string { return l.buf.String() }

type runner struct {
	rt                 wazero.Runtime
	compiled           wazero.CompiledModule
	queries            *queryServer
	envelopeDir        string
	compiledDigest     string
	sequence           atomic.Uint64
	active             atomic.Int32
	saveMu             sync.Mutex
	saveErrors         []error
	databaseConfigured bool
}

func newRunner(ctx context.Context, wasmPath, envelopeDir string) (*runner, time.Duration, error) {
	rt := wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfigCompiler().
		WithCloseOnContextDone(true).
		WithMemoryLimitPages(memoryPages))
	if _, err := wasi_snapshot_preview1.Instantiate(ctx, rt); err != nil {
		rt.Close(ctx)
		return nil, 0, fmt.Errorf("instantiate wasi: %w", err)
	}
	queries := newQueryServer()
	if err := queries.register(ctx, rt); err != nil {
		rt.Close(ctx)
		return nil, 0, fmt.Errorf("register query imports: %w", err)
	}
	wasmBytes, err := os.ReadFile(wasmPath)
	if err != nil {
		rt.Close(ctx)
		return nil, 0, err
	}
	start := time.Now()
	compiled, err := rt.CompileModule(ctx, wasmBytes)
	cold := time.Since(start)
	if err != nil {
		rt.Close(ctx)
		return nil, 0, fmt.Errorf("compile module: %w", err)
	}
	if err := os.MkdirAll(envelopeDir, 0o755); err != nil {
		rt.Close(ctx)
		return nil, 0, err
	}
	return &runner{rt: rt, compiled: compiled, queries: queries, envelopeDir: envelopeDir,
		compiledDigest: fmt.Sprintf("sha256:%x", sha256.Sum256(wasmBytes))}, cold, nil
}

func (r *runner) invoke(ctx context.Context, req request, timeout time.Duration) (outcome, error) {
	raw, err := json.Marshal(req)
	if err != nil {
		return outcome{}, err
	}
	return r.invokeRaw(ctx, raw, timeout, req.InvocationID)
}

func (r *runner) invokeRaw(ctx context.Context, raw []byte, timeout time.Duration, name string) (res outcome, retErr error) {
	if len(raw) > maxRequestBytes {
		return outcome{}, fmt.Errorf("request of %d bytes exceeds %d", len(raw), maxRequestBytes)
	}
	stdout := &limitedBuffer{limit: maxResponseBytes}
	stderr := &limitedBuffer{limit: maxStderrBytes}
	instance := fmt.Sprintf("%s-instance-%d", name, r.sequence.Add(1))
	cfg := wazero.NewModuleConfig().
		WithStdin(bytes.NewReader(raw)).
		WithStdout(stdout).
		WithStderr(stderr).
		WithSysNanotime().
		WithSysWalltime().
		WithName(instance).
		WithStartFunctions().
		WithArgs("processor")

	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	r.queries.begin(instance, callCtx)
	r.active.Add(1)
	var mod api.Module
	defer func() {
		if mod != nil {
			_ = mod.Close(context.Background())
		}
		r.queries.end(instance)
		res.deps = r.queries.depsOf(instance)
		r.active.Add(-1)
		res.instance = instance
		res.reclaimed = r.rt.Module(instance) == nil && r.queries.session(instance) == nil
	}()

	start := time.Now()
	mod, err := r.rt.InstantiateModule(callCtx, r.compiled, cfg)
	instantiated := time.Since(start)
	if err == nil {
		entry := mod.ExportedFunction("_start")
		if entry == nil {
			err = fmt.Errorf("real WASI command has no _start export")
		} else {
			_, err = entry.Call(callCtx)
		}
	}
	elapsed := time.Since(start)
	res = outcome{
		raw:         append([]byte(nil), stdout.Bytes()...),
		elapsed:     elapsed,
		stdoutBytes: stdout.Len(),
		stderrBytes: stderr.Len(),
		stderr:      stderr.String(),
		instantiate: instantiated,
	}
	if stdout.exceeded {
		return res, fmt.Errorf("stdout exceeded %d bytes", maxResponseBytes)
	}
	if stderr.exceeded {
		return res, fmt.Errorf("stderr exceeded %d bytes", maxStderrBytes)
	}
	if err != nil {
		var exitErr *sys.ExitError
		if !errors.As(err, &exitErr) || exitErr.ExitCode() != 0 {
			return res, fmt.Errorf("guest failed: %w", err)
		}
	}
	if callCtx.Err() != nil {
		return res, fmt.Errorf("invocation cancelled: %w", callCtx.Err())
	}
	if len(res.raw) == 0 {
		return res, fmt.Errorf("empty stdout")
	}
	return res, nil
}

func validateResponse(raw []byte, expectedInvocation string) (responseEnvelope, error) {
	var fields map[string]json.RawMessage
	if err := decodeStrict(raw, &fields); err != nil {
		return responseEnvelope{}, fmt.Errorf("decode response: %w", err)
	}
	if fields == nil {
		return responseEnvelope{}, fmt.Errorf("response must be an object")
	}
	for key := range fields {
		if key != "abi" && key != "invocation_id" && key != "ok" && key != "result" && key != "plan" && key != "error" {
			return responseEnvelope{}, fmt.Errorf("unknown response field %q", key)
		}
	}
	var envelope responseEnvelope
	if err := decodeStrict(raw, &envelope); err != nil {
		return envelope, fmt.Errorf("decode response: %w", err)
	}
	if envelope.ABI != "processor/v1" {
		return envelope, fmt.Errorf("abi is %q", envelope.ABI)
	}
	if envelope.InvocationID != expectedInvocation {
		return envelope, fmt.Errorf("invocation_id %q does not match %q", envelope.InvocationID, expectedInvocation)
	}
	if envelope.OK == nil {
		return envelope, fmt.Errorf("ok is missing")
	}
	if *envelope.OK {
		if len(envelope.Result) == 0 {
			return envelope, fmt.Errorf("success response has no result")
		}
		if _, present := fields["error"]; present {
			return envelope, fmt.Errorf("success response carries an error")
		}
		if len(envelope.Plan) > 0 {
			if _, err := exactObjectFields(envelope.Plan, []string{"contract", "value"}, nil); err != nil {
				return envelope, fmt.Errorf("decode plan: %w", err)
			}
			var plan struct {
				Contract string          `json:"contract"`
				Value    json.RawMessage `json:"value"`
			}
			if err := decodeStrict(envelope.Plan, &plan); err != nil {
				return envelope, fmt.Errorf("decode plan: %w", err)
			}
			if plan.Contract == "" || len(plan.Value) == 0 {
				return envelope, fmt.Errorf("plan lacks contract or value")
			}
		}
		return envelope, nil
	}
	if envelope.Error == nil {
		return envelope, fmt.Errorf("failure response has no error")
	}
	errorFields, err := exactObjectFields(fields["error"], []string{"code", "message"}, []string{"details"})
	if err != nil {
		return envelope, fmt.Errorf("decode error: %w", err)
	}
	for _, key := range []string{"code", "message"} {
		var value *string
		if err := json.Unmarshal(errorFields[key], &value); err != nil || value == nil {
			return envelope, fmt.Errorf("error %s must be a string", key)
		}
	}
	if len(envelope.Error.Code) > 128 || !regexp.MustCompile(`^[A-Za-z][A-Za-z0-9._-]*$`).MatchString(envelope.Error.Code) {
		return envelope, fmt.Errorf("invalid owner error code")
	}
	if details, present := errorFields["details"]; present {
		var object map[string]json.RawMessage
		if err := decodeStrict(details, &object); err != nil || object == nil {
			return envelope, fmt.Errorf("error details must be an object")
		}
	}
	if len(envelope.Result) > 0 {
		return envelope, fmt.Errorf("failure response carries a result")
	}
	if len(envelope.Plan) > 0 {
		return envelope, fmt.Errorf("failure response carries a plan")
	}
	return envelope, nil
}

func exactObjectFields(raw []byte, required, optional []string) (map[string]json.RawMessage, error) {
	var fields map[string]json.RawMessage
	if err := decodeStrict(raw, &fields); err != nil {
		return nil, err
	}
	if fields == nil {
		return nil, fmt.Errorf("expected an object")
	}
	allowed := map[string]bool{}
	for _, key := range required {
		allowed[key] = true
		if _, exists := fields[key]; !exists {
			return nil, fmt.Errorf("missing %s", key)
		}
	}
	for _, key := range optional {
		allowed[key] = true
	}
	for key := range fields {
		if !allowed[key] {
			return nil, fmt.Errorf("unknown field %s", key)
		}
	}
	return fields, nil
}

func decodeStrict(raw []byte, dst any) error {
	if !utf8.Valid(raw) {
		return fmt.Errorf("invalid UTF-8")
	}
	if err := rejectDuplicateKeys(raw); err != nil {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		return err
	}
	if decoder.More() {
		return fmt.Errorf("trailing JSON document")
	}
	var extra json.RawMessage
	if err := decoder.Decode(&extra); err != io.EOF {
		return fmt.Errorf("trailing bytes after the document")
	}
	return nil
}

// rejectDuplicateKeys rejects an object that names the same key twice; the
// standard decoder would silently keep the last value.
func rejectDuplicateKeys(data []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	return scanJSONValue(decoder)
}

func scanJSONValue(decoder *json.Decoder) error {
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	delim, ok := token.(json.Delim)
	if !ok {
		return nil
	}
	switch delim {
	case '{':
		seen := map[string]bool{}
		for decoder.More() {
			keyToken, err := decoder.Token()
			if err != nil {
				return err
			}
			key, ok := keyToken.(string)
			if !ok {
				return fmt.Errorf("object key is not a string")
			}
			if seen[key] {
				return fmt.Errorf("duplicate key %q", key)
			}
			seen[key] = true
			if err := scanJSONValue(decoder); err != nil {
				return err
			}
		}
		_, err = decoder.Token()
		return err
	case '[':
		for decoder.More() {
			if err := scanJSONValue(decoder); err != nil {
				return err
			}
		}
		_, err = decoder.Token()
		return err
	}
	return nil
}

func newRequest(invocation string, input map[string]any) request {
	return request{
		ABI:          "processor/v1",
		InvocationID: invocation,
		Provider: providerRef{
			ID:         "example.normalizer",
			Release:    "sha256:" + strings.Repeat("a", 64),
			Generation: "gen-1",
		},
		Contract:        contractRef{ID: "example.normalize", Version: "1.0.0"},
		BindingRevision: "7",
		ConfigRevision:  "3",
		Input:           input,
		Snapshot:        map[string]any{"document_revision": "12"},
		Config:          map[string]any{},
	}
}

func (r *runner) saveEnvelope(name string, requestRaw, responseRaw []byte) string {
	base := filepath.Join(r.envelopeDir, name)
	if len(requestRaw) > 0 {
		if err := os.WriteFile(base+"-request.json", requestRaw, 0o644); err != nil {
			r.saveMu.Lock()
			r.saveErrors = append(r.saveErrors, err)
			r.saveMu.Unlock()
		}
	}
	if len(responseRaw) > 0 {
		if err := os.WriteFile(base+"-response.json", responseRaw, 0o644); err != nil {
			r.saveMu.Lock()
			r.saveErrors = append(r.saveErrors, err)
			r.saveMu.Unlock()
		}
	}
	return base + "-request.json"
}

func main() {
	wasmPath := flag.String("wasm", "p2-processor/processor.wasm", "compiled wasip1 guest")
	out := flag.String("out", "evidence/p2-processor.json", "evidence output path")
	databaseEnv := flag.String("database-dsn-env", "F0_PG_DSN", "environment variable selecting the disposable PostgreSQL cancellation fixture")
	flag.Parse()

	ctx := context.Background()
	rep := report{
		Experiment: "P2 processor/v1 envelope and fons_query_v1 imports over wazero",
		StartedAt:  time.Now().UTC().Format(time.RFC3339Nano),
		Environment: map[string]any{
			"go_version":         runtime.Version(),
			"host_os":            runtime.GOOS,
			"host_arch":          runtime.GOARCH,
			"max_request_bytes":  maxRequestBytes,
			"max_response_bytes": maxResponseBytes,
			"max_stderr_bytes":   maxStderrBytes,
			"memory_limit_pages": memoryPages,
			"query_budget":       maxQueriesPerCall,
			"handle_budget":      maxOpenQueryHandles,
		},
	}
	envelopeDir := filepath.Join(filepath.Dir(*out), "p2-envelopes")
	os.RemoveAll(envelopeDir)

	r, cold, err := newRunner(ctx, *wasmPath, envelopeDir)
	if err != nil {
		fail(rep, *out, "runtime setup", err)
	}
	defer r.rt.Close(ctx)
	if dsn := os.Getenv(*databaseEnv); dsn != "" {
		if err := r.queries.configureDatabase(dsn); err != nil {
			fail(rep, *out, "database cancellation fixture", err)
		}
		r.databaseConfigured = true
	}

	info, err := os.Stat(*wasmPath)
	if err != nil {
		fail(rep, *out, "stat wasm", err)
	}
	rep.Environment["wasm_bytes"] = info.Size()
	rep.Environment["compiled_cache_identity"] = r.compiledDigest
	rep.Environment["budgets"] = acceptanceBudgets()
	rep.Environment["blocking_import_fixture"] = r.queries.databaseMode()
	rep.Environment["query_fixture"] = queryMetadata()
	rep.Steps = append(rep.Steps, step{
		Name: "guest compiled", OK: true,
		Detail:  fmt.Sprintf("%s compiled in %s", *wasmPath, cold.Round(time.Microsecond)),
		Metrics: map[string]any{"cold_compile_ms": float64(cold.Microseconds()) / 1000},
	})

	rep.Steps = append(rep.Steps,
		caseRoundTrip(ctx, r),
		caseBigInteger(ctx, r),
		caseMalformed(ctx, r),
		caseDoubleDocument(ctx, r),
		caseWrongInvocation(ctx, r),
		caseTrapAfterWrite(ctx, r),
		caseOversize(ctx, r),
		caseDeadlineGuest(ctx, r),
		caseBlockingImport(ctx, r),
		caseQuerySmallBuffer(ctx, r),
		caseQueryBudget(ctx, r),
		caseQueryAfterClose(ctx, r),
		caseStderrFlood(ctx, r),
		caseDuplicateKey(ctx, r),
		caseDuplicateResponseKey(ctx, r),
		caseFailureWithPlan(ctx, r),
		caseCrossInstanceHandle(ctx, r),
		caseBadPointer(ctx, r),
		caseDependencies(ctx, r),
		casePipeline(ctx, r),
		caseLatency(ctx, r),
		caseConcurrency(ctx, r),
	)
	rep.Steps = append(rep.Steps, acceptanceCases(ctx, r)...)
	if len(r.saveErrors) > 0 {
		rep.Steps = append(rep.Steps, step{CaseID: "F0-E02/evidence", Name: "all current envelopes saved", Error: errors.Join(r.saveErrors...).Error()})
	}

	rep.Verdict = "passed"
	for _, s := range rep.Steps {
		status := s.Status
		if status == "" {
			status = "passed"
			if !s.OK {
				status = "failed"
			}
		}
		id := s.CaseID
		if id == "" {
			switch s.Name {
			case "processor/v1 round trip":
				id = "F0-E02/imports"
			case "64-bit integer stays a decimal string":
				id = "A06-01/int64"
			case "query budget returns -4":
				id = "F0-E02/query-budget"
			default:
				id = "F0-E02/regression/" + strings.ReplaceAll(strings.ToLower(s.Name), " ", "-")
			}
		}
		expected := s.Expected
		if expected == "" {
			expected = "The named protocol assertion must hold without an exceeded budget or retained instance."
		}
		rep.Cases = append(rep.Cases, caseEvidence{ID: id, CaseID: id, Status: status, Expected: expected, Actual: s.Detail + s.Error, Metrics: s.Metrics})
		if !s.OK {
			if status == "blocked" && rep.Verdict != "failed" {
				rep.Verdict = "blocked"
			} else if status != "blocked" {
				rep.Verdict = "failed"
			}
		}
	}
	rep.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
	if err := write(*out, rep); err != nil {
		fmt.Fprintln(os.Stderr, "write evidence:", err)
		os.Exit(1)
	}
	if rep.Verdict != "passed" {
		if rep.Verdict == "blocked" {
			os.Exit(2)
		}
		os.Exit(1)
	}
}

func caseRoundTrip(ctx context.Context, r *runner) step {
	req := newRequest("case-round-trip", map[string]any{"value": 21})
	out, err := r.invoke(ctx, req, 3*time.Second)
	env := r.saveEnvelope("round-trip", mustJSON(req), out.raw)
	if err != nil {
		return step{Name: "processor/v1 round trip", Error: err.Error(), Envelope: env}
	}
	resp, err := validateResponse(out.raw, req.InvocationID)
	if err != nil {
		return step{Name: "processor/v1 round trip", Error: err.Error(), Envelope: env}
	}
	var result struct {
		ValueText string `json:"value_text"`
		QueryRows string `json:"query_rows"`
	}
	if err := json.Unmarshal(resp.Result, &result); err != nil {
		return step{Name: "processor/v1 round trip", Error: err.Error(), Envelope: env}
	}
	ok := resp.OK != nil && *resp.OK && result.ValueText == "42" && result.QueryRows == "42"
	return step{
		Name:     "processor/v1 round trip",
		OK:       ok,
		Detail:   fmt.Sprintf("value_text=%q query_rows=%q in %s", result.ValueText, result.QueryRows, out.elapsed.Round(time.Microsecond)),
		Envelope: env,
		Metrics:  map[string]any{"elapsed_ms": float64(out.elapsed.Microseconds()) / 1000},
	}
}

func caseBigInteger(ctx context.Context, r *runner) step {
	// The request carries the value as a decimal string so a JavaScript host
	// can parse it without losing precision.
	req := newRequest("case-big-integer", map[string]any{"value_text": "9007199254740993"})
	out, err := r.invoke(ctx, req, 3*time.Second)
	env := r.saveEnvelope("big-integer", mustJSON(req), out.raw)
	if err != nil {
		return step{Name: "64-bit integer stays a decimal string", Error: err.Error(), Envelope: env}
	}
	resp, err := validateResponse(out.raw, req.InvocationID)
	if err != nil {
		return step{Name: "64-bit integer stays a decimal string", Error: err.Error(), Envelope: env}
	}
	var result struct {
		ValueText string `json:"value_text"`
	}
	if err := json.Unmarshal(resp.Result, &result); err != nil {
		return step{Name: "64-bit integer stays a decimal string", Error: err.Error(), Envelope: env}
	}
	return step{
		Name:     "64-bit integer stays a decimal string",
		OK:       result.ValueText == "18014398509481986",
		Detail:   fmt.Sprintf("value_text=%q", result.ValueText),
		Envelope: env,
	}
}

func caseMalformed(ctx context.Context, r *runner) step {
	req := newRequest("case-malformed", map[string]any{"value": 1, "fault": "malformed"})
	out, err := r.invoke(ctx, req, 3*time.Second)
	env := r.saveEnvelope("malformed", mustJSON(req), out.raw)
	if err == nil {
		_, err = validateResponse(out.raw, req.InvocationID)
	}
	ok := err != nil && strings.Contains(err.Error(), "decode response")
	return step{Name: "truncated response rejected", OK: ok, Detail: describe(err), Envelope: env}
}

func caseDoubleDocument(ctx context.Context, r *runner) step {
	req := newRequest("case-double", map[string]any{"value": 1, "fault": "double"})
	out, err := r.invoke(ctx, req, 3*time.Second)
	env := r.saveEnvelope("double", mustJSON(req), out.raw)
	if err == nil {
		_, err = validateResponse(out.raw, req.InvocationID)
	}
	ok := err != nil && (strings.Contains(err.Error(), "trailing") || strings.Contains(err.Error(), "decode response"))
	return step{Name: "second JSON document rejected", OK: ok, Detail: describe(err), Envelope: env}
}

func caseWrongInvocation(ctx context.Context, r *runner) step {
	req := newRequest("case-wrong-invocation", map[string]any{"value": 1, "fault": "wrong_invocation"})
	out, err := r.invoke(ctx, req, 3*time.Second)
	env := r.saveEnvelope("wrong-invocation", mustJSON(req), out.raw)
	if err == nil {
		_, err = validateResponse(out.raw, req.InvocationID)
	}
	ok := err != nil && strings.Contains(err.Error(), "invocation_id")
	return step{Name: "mismatched invocation_id rejected", OK: ok, Detail: describe(err), Envelope: env}
}

func caseTrapAfterWrite(ctx context.Context, r *runner) step {
	req := newRequest("case-trap", map[string]any{"value": 1, "fault": "trap_after_write"})
	out, err := r.invoke(ctx, req, 3*time.Second)
	env := r.saveEnvelope("trap-after-write", mustJSON(req), out.raw)
	ok := err != nil && strings.Contains(err.Error(), "guest failed")
	return step{Name: "valid response followed by a trap is rejected", OK: ok, Detail: describe(err), Envelope: env}
}

func caseOversize(ctx context.Context, r *runner) step {
	req := newRequest("case-oversize", map[string]any{"value": 1, "fault": "oversize"})
	out, err := r.invoke(ctx, req, 3*time.Second)
	env := r.saveEnvelope("oversize", mustJSON(req), nil)
	ok := err != nil && strings.Contains(err.Error(), "exceeded") && !strings.Contains(err.Error(), "decode response")
	return step{
		Name: "oversized but valid JSON rejected by the byte limit", OK: ok,
		Detail:   describe(err),
		Envelope: env,
		Metrics:  map[string]any{"stdout_bytes": out.stdoutBytes},
	}
}

func caseDeadlineGuest(ctx context.Context, r *runner) step {
	req := newRequest("case-deadline", map[string]any{"value": 1, "fault": "sleep", "sleep_ms": 2000})
	start := time.Now()
	out, err := r.invoke(ctx, req, 200*time.Millisecond)
	elapsed := time.Since(start)
	env := r.saveEnvelope("deadline", mustJSON(req), out.raw)
	ok := isDeadline(err) && elapsed >= 150*time.Millisecond && elapsed < 1500*time.Millisecond
	return step{
		Name: "guest sleep is cancelled by the deadline", OK: ok,
		Detail:   fmt.Sprintf("elapsed=%s err=%v", elapsed.Round(time.Millisecond), err),
		Envelope: env,
		Metrics:  map[string]any{"elapsed_ms": elapsed.Milliseconds()},
	}
}

func caseBlockingImport(ctx context.Context, r *runner) step {
	req := newRequest("case-blocking-import", map[string]any{"value": 1, "fault": "blocking_query"})
	start := time.Now()
	out, err := r.invoke(ctx, req, 300*time.Millisecond)
	elapsed := time.Since(start)
	env := r.saveEnvelope("blocking-import", mustJSON(req), out.raw)
	ok := isDeadline(err) && elapsed >= 250*time.Millisecond && elapsed < 1500*time.Millisecond
	return step{
		Name: "blocking query import is cancelled by the deadline", OK: ok,
		Detail:   fmt.Sprintf("elapsed=%s err=%v", elapsed.Round(time.Millisecond), err),
		Envelope: env,
		Metrics:  map[string]any{"elapsed_ms": elapsed.Milliseconds()},
	}
}

func caseQuerySmallBuffer(ctx context.Context, r *runner) step {
	req := newRequest("case-small-buffer", map[string]any{"value": 1, "fault": "query_small_buffer"})
	out, err := r.invoke(ctx, req, 3*time.Second)
	env := r.saveEnvelope("query-small-buffer", mustJSON(req), out.raw)
	if err != nil {
		return step{Name: "query_read returns -2 for a short buffer", Error: err.Error(), Envelope: env}
	}
	resp, err := validateResponse(out.raw, req.InvocationID)
	if err != nil {
		return step{Name: "query_read returns -2 for a short buffer", Error: err.Error(), Envelope: env}
	}
	if resp.Error == nil {
		return step{Name: "query_read returns -2 for a short buffer", Detail: "response had no error body", Envelope: env}
	}
	ok := resp.OK != nil && !*resp.OK && strings.Contains(resp.Error.Message, "-2")
	return step{
		Name: "query_read returns -2 for a short buffer", OK: ok,
		Detail:   "guest reported " + describeError(resp),
		Envelope: env,
	}
}

func caseQueryBudget(ctx context.Context, r *runner) step {
	req := newRequest("case-query-budget", map[string]any{"value": 1, "fault": "query_budget"})
	out, err := r.invoke(ctx, req, 3*time.Second)
	env := r.saveEnvelope("query-budget", mustJSON(req), out.raw)
	if err != nil {
		return step{Name: "query budget returns -4", Error: err.Error(), Envelope: env}
	}
	resp, err := validateResponse(out.raw, req.InvocationID)
	if err != nil {
		return step{Name: "query budget returns -4", Error: err.Error(), Envelope: env}
	}
	if resp.Error == nil {
		return step{Name: "query budget returns -4", Detail: "response had no error body", Envelope: env}
	}
	ok := resp.OK != nil && !*resp.OK && strings.Contains(resp.Error.Message, "-4")
	return step{Name: "query budget returns -4", OK: ok, Detail: "guest reported " + describeError(resp), Envelope: env}
}

func caseQueryAfterClose(ctx context.Context, r *runner) step {
	req := newRequest("case-after-close", map[string]any{"value": 1, "fault": "query_after_close"})
	out, err := r.invoke(ctx, req, 3*time.Second)
	env := r.saveEnvelope("query-after-close", mustJSON(req), out.raw)
	if err != nil {
		return step{Name: "closed handle returns -3", Error: err.Error(), Envelope: env}
	}
	resp, err := validateResponse(out.raw, req.InvocationID)
	if err != nil {
		return step{Name: "closed handle returns -3", Error: err.Error(), Envelope: env}
	}
	var result struct {
		QueryRows string `json:"query_rows"`
	}
	if err := json.Unmarshal(resp.Result, &result); err != nil {
		return step{Name: "closed handle returns -3", Error: err.Error(), Envelope: env}
	}
	return step{Name: "closed handle returns -3", OK: result.QueryRows == "-3", Detail: "guest observed " + result.QueryRows, Envelope: env}
}

func caseStderrFlood(ctx context.Context, r *runner) step {
	req := newRequest("case-stderr", map[string]any{"value": 1, "fault": "stderr_flood"})
	out, err := r.invoke(ctx, req, 3*time.Second)
	env := r.saveEnvelope("stderr-flood", mustJSON(req), nil)
	ok := err != nil && strings.Contains(err.Error(), "stderr exceeded")
	return step{Name: "unbounded stderr rejected", OK: ok, Detail: describe(err), Envelope: env, Metrics: map[string]any{"stderr_bytes": out.stderrBytes}}
}

func caseDuplicateKey(ctx context.Context, r *runner) step {
	raw := mergeDuplicateKey(mustJSON(newRequest("case-duplicate", map[string]any{"value": 1})))
	out, err := r.invokeRaw(ctx, raw, 3*time.Second, "case-duplicate")
	env := r.saveEnvelope("duplicate-key", raw, out.raw)
	if err != nil {
		return step{Name: "duplicate request key rejected", Error: err.Error(), Envelope: env}
	}
	resp, err := validateResponse(out.raw, "case-duplicate")
	if err != nil {
		return step{Name: "duplicate request key rejected", Error: err.Error(), Envelope: env}
	}
	ok := resp.OK != nil && !*resp.OK && resp.Error != nil && resp.Error.Code == "INVALID_REQUEST"
	return step{Name: "duplicate request key rejected", OK: ok, Detail: describeError(resp), Envelope: env}
}

func caseDuplicateResponseKey(ctx context.Context, r *runner) step {
	const name = "duplicate response key rejected"
	req := newRequest("case-dup-response", map[string]any{"value": 1, "fault": "duplicate_response_key"})
	out, err := r.invoke(ctx, req, 3*time.Second)
	env := r.saveEnvelope("duplicate-response-key", mustJSON(req), out.raw)
	if err == nil {
		_, err = validateResponse(out.raw, req.InvocationID)
	}
	ok := err != nil && strings.Contains(err.Error(), "duplicate key")
	return step{Name: name, OK: ok, Detail: describe(err), Envelope: env}
}

func caseFailureWithPlan(ctx context.Context, r *runner) step {
	const name = "failure response carrying a plan rejected"
	req := newRequest("case-failure-plan", map[string]any{"value": 1, "fault": "failure_with_plan"})
	out, err := r.invoke(ctx, req, 3*time.Second)
	env := r.saveEnvelope("failure-with-plan", mustJSON(req), out.raw)
	if err == nil {
		_, err = validateResponse(out.raw, req.InvocationID)
	}
	ok := err != nil && strings.Contains(err.Error(), "carries a plan")
	return step{Name: name, OK: ok, Detail: describe(err), Envelope: env}
}

func caseCrossInstanceHandle(ctx context.Context, r *runner) step {
	const name = "handle from one instance is invalid in another"
	leak := newRequest("case-handle-leak", map[string]any{"value": 1, "fault": "open_leak"})
	out, err := r.invoke(ctx, leak, 3*time.Second)
	env := r.saveEnvelope("cross-instance-leak", mustJSON(leak), out.raw)
	if err != nil {
		return step{Name: name, Error: err.Error(), Envelope: env}
	}
	resp, err := validateResponse(out.raw, leak.InvocationID)
	if err != nil {
		return step{Name: name, Error: err.Error(), Envelope: env}
	}
	var leaked struct {
		QueryRows string `json:"query_rows"`
	}
	if err := json.Unmarshal(resp.Result, &leaked); err != nil {
		return step{Name: name, Error: err.Error(), Envelope: env}
	}

	reuse := newRequest("case-handle-reuse", map[string]any{"value": 1, "fault": "use_handle", "handle": 1})
	second, err := r.invoke(ctx, reuse, 3*time.Second)
	env2 := r.saveEnvelope("cross-instance-reuse", mustJSON(reuse), second.raw)
	if err != nil {
		return step{Name: name, Error: err.Error(), Envelope: env2}
	}
	resp2, err := validateResponse(second.raw, reuse.InvocationID)
	if err != nil {
		return step{Name: name, Error: err.Error(), Envelope: env2}
	}
	var reused struct {
		QueryRows string `json:"query_rows"`
	}
	if err := json.Unmarshal(resp2.Result, &reused); err != nil {
		return step{Name: name, Error: err.Error(), Envelope: env2}
	}
	ok := leaked.QueryRows == "1" && reused.QueryRows == "-3"
	return step{Name: name, OK: ok, Detail: "first instance handle=" + leaked.QueryRows + ", second instance saw " + reused.QueryRows, Envelope: env2}
}

func caseBadPointer(ctx context.Context, r *runner) step {
	const name = "out-of-bounds pointer is rejected with -1"
	req := newRequest("case-bad-pointer", map[string]any{"value": 1, "fault": "bad_pointer"})
	out, err := r.invoke(ctx, req, 3*time.Second)
	env := r.saveEnvelope("bad-pointer", mustJSON(req), out.raw)
	if err != nil {
		return step{Name: name, Error: err.Error(), Envelope: env}
	}
	resp, err := validateResponse(out.raw, req.InvocationID)
	if err != nil {
		return step{Name: name, Error: err.Error(), Envelope: env}
	}
	var result struct {
		QueryRows string `json:"query_rows"`
	}
	if err := json.Unmarshal(resp.Result, &result); err != nil {
		return step{Name: name, Error: err.Error(), Envelope: env}
	}
	return step{Name: name, OK: result.QueryRows == "-1", Detail: "query_open returned " + result.QueryRows, Envelope: env}
}

func caseDependencies(ctx context.Context, r *runner) step {
	const name = "read-only query dependency is registered"
	req := newRequest("case-dependencies", map[string]any{"value": 5})
	out, err := r.invoke(ctx, req, 3*time.Second)
	env := r.saveEnvelope("dependencies", mustJSON(req), out.raw)
	if err != nil {
		return step{Name: name, Error: err.Error(), Envelope: env}
	}
	if _, err := validateResponse(out.raw, req.InvocationID); err != nil {
		return step{Name: name, Error: err.Error(), Envelope: env}
	}
	ok := len(out.deps) == 1 && out.deps[0] == "example.row_count@1.0.0"
	return step{Name: name, OK: ok, Detail: fmt.Sprintf("host registered %v", out.deps), Envelope: env}
}

func casePipeline(ctx context.Context, r *runner) step {
	const name = "two stage pipeline carries values between instances"
	first := newRequest("case-pipeline-1", map[string]any{"value": 21})
	out1, err := r.invoke(ctx, first, 3*time.Second)
	env1 := r.saveEnvelope("pipeline-1", mustJSON(first), out1.raw)
	if err != nil {
		return step{Name: name, Error: err.Error(), Envelope: env1}
	}
	resp1, err := validateResponse(out1.raw, first.InvocationID)
	if err != nil {
		return step{Name: name, Error: err.Error(), Envelope: env1}
	}
	var result1 struct {
		ValueText string `json:"value_text"`
	}
	if err := json.Unmarshal(resp1.Result, &result1); err != nil {
		return step{Name: name, Error: err.Error(), Envelope: env1}
	}

	second := newRequest("case-pipeline-2", map[string]any{"value_text": result1.ValueText})
	out2, err := r.invoke(ctx, second, 3*time.Second)
	env2 := r.saveEnvelope("pipeline-2", mustJSON(second), out2.raw)
	if err != nil {
		return step{Name: name, Error: err.Error(), Envelope: env2}
	}
	resp2, err := validateResponse(out2.raw, second.InvocationID)
	if err != nil {
		return step{Name: name, Error: err.Error(), Envelope: env2}
	}
	var result2 struct {
		ValueText string `json:"value_text"`
	}
	if err := json.Unmarshal(resp2.Result, &result2); err != nil {
		return step{Name: name, Error: err.Error(), Envelope: env2}
	}
	ok := result1.ValueText == "42" && result2.ValueText == "84" &&
		len(out1.deps) == 1 && len(out2.deps) == 1
	return step{Name: name, OK: ok, Detail: "stage1=" + result1.ValueText + " stage2=" + result2.ValueText, Envelope: env2}
}

func caseLatency(ctx context.Context, r *runner) step {
	const iterations = 30
	durations := make([]time.Duration, 0, iterations)
	for i := 0; i < 3; i++ {
		req := newRequest(fmt.Sprintf("case-latency-warm-%d", i), map[string]any{"value": 1})
		if _, err := r.invoke(ctx, req, 3*time.Second); err != nil {
			return step{Name: "round-trip latency", Error: err.Error()}
		}
	}
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	for i := 0; i < iterations; i++ {
		req := newRequest(fmt.Sprintf("case-latency-%d", i), map[string]any{"value": int64(i)})
		out, err := r.invoke(ctx, req, 3*time.Second)
		if err != nil {
			return step{Name: "round-trip latency", Error: err.Error()}
		}
		if _, err := validateResponse(out.raw, req.InvocationID); err != nil {
			return step{Name: "round-trip latency", Error: err.Error()}
		}
		durations = append(durations, out.elapsed)
	}
	runtime.ReadMemStats(&after)
	p50 := percentile(durations, 0.5)
	p95 := percentile(durations, 0.95)
	return step{
		Name: "round-trip latency within the registered budget", OK: p95 <= p95Budget,
		Detail: fmt.Sprintf("p50=%s p95=%s budget=%s over %d calls; heap growth %d KiB",
			p50, p95, p95Budget, iterations, (int64(after.HeapAlloc)-int64(before.HeapAlloc))/1024),
		Metrics: map[string]any{
			"p50_us":          float64(p50.Microseconds()),
			"p95_us":          float64(p95.Microseconds()),
			"budget_us":       p95Budget.Microseconds(),
			"calls":           iterations,
			"heap_growth_kib": (int64(after.HeapAlloc) - int64(before.HeapAlloc)) / 1024,
		},
	}
}

func caseConcurrency(ctx context.Context, r *runner) step {
	const workers, perWorker = 8, 15
	var wg sync.WaitGroup
	var mu sync.Mutex
	failures := 0
	start := time.Now()
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < perWorker; i++ {
				req := newRequest(fmt.Sprintf("case-concurrent-%d-%d", w, i), map[string]any{"value": int64(w*100 + i)})
				out, err := r.invoke(ctx, req, 3*time.Second)
				if err != nil {
					mu.Lock()
					failures++
					mu.Unlock()
					continue
				}
				if _, err := validateResponse(out.raw, req.InvocationID); err != nil {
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
		Name: "concurrent instances", OK: failures == 0,
		Detail:  fmt.Sprintf("%d calls across %d workers in %s, failures=%d", total, workers, elapsed.Round(time.Millisecond), failures),
		Metrics: map[string]any{"calls": total, "workers": workers, "failures": failures, "elapsed_ms": elapsed.Milliseconds()},
	}
}

func mergeDuplicateKey(raw []byte) []byte {
	var buffer bytes.Buffer
	buffer.Write(raw[:len(raw)-1])
	buffer.WriteString(`,"abi":"processor/v1"}`)
	return buffer.Bytes()
}

func mustJSON(v any) []byte {
	raw, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return raw
}

func isDeadline(err error) bool {
	if err == nil {
		return false
	}
	return errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "context deadline exceeded")
}

func describe(err error) string {
	if err == nil {
		return "no error"
	}
	return err.Error()
}

func describeError(resp responseEnvelope) string {
	if resp.Error == nil {
		return "no error body"
	}
	return resp.Error.Code + ": " + resp.Error.Message
}

func percentile(values []time.Duration, p float64) time.Duration {
	if len(values) == 0 {
		return 0
	}
	sorted := append([]time.Duration(nil), values...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	index := int(math.Ceil(float64(len(sorted))*p)) - 1
	if index < 0 {
		index = 0
	}
	if index >= len(sorted) {
		index = len(sorted) - 1
	}
	return sorted[index]
}

func fail(rep report, out, name string, err error) {
	rep.Steps = append(rep.Steps, step{Name: name, OK: false, Error: err.Error()})
	rep.Verdict = "failed"
	rep.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
	if writeErr := write(out, rep); writeErr != nil {
		fmt.Fprintln(os.Stderr, "write evidence:", writeErr)
	}
	os.Exit(1)
}

func write(out string, rep report) error {
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(rep, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(out, append(data, '\n'), 0o644); err != nil {
		return err
	}
	fmt.Printf("verdict=%s steps=%d evidence=%s\n", rep.Verdict, len(rep.Steps), out)
	for _, s := range rep.Steps {
		status := "PASS"
		if !s.OK {
			status = "FAIL"
		}
		fmt.Printf("[%s] %s — %s%s\n", status, s.Name, s.Detail, s.Error)
	}
	return nil
}
