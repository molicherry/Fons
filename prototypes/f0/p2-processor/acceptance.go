package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// These prototype budgets are declared before measuring. They are not release
// capacity promises. A failed measurement is retained instead of relaxing them.
const (
	chainP95Budget     = 150 * time.Millisecond
	cancellationBudget = 1500 * time.Millisecond
	rssBudgetBytes     = uint64(1 << 30)
	benchmarkCalls     = 30
)

func acceptanceBudgets() map[string]any {
	return map[string]any{
		"wasm_single_p95_us":          p95Budget.Microseconds(),
		"wasm_three_stage_p95_us":     chainP95Budget.Microseconds(),
		"cancellation_reclamation_ms": cancellationBudget.Milliseconds(),
		"host_rss_max_bytes":          rssBudgetBytes,
		"wasm_memory_max_bytes":       uint64(memoryPages) * 65536,
		"binary_input_max_bytes":      4096,
		"benchmark_calls":             benchmarkCalls,
	}
}

type fixtureResult struct {
	ValueText   string `json:"value_text"`
	QueryRows   string `json:"query_rows"`
	Text        string `json:"text"`
	Binary      string `json:"binary"`
	StateBefore int    `json:"state_before"`
	StateAfter  int    `json:"state_after"`
}

func resultOf(out outcome, invocation string) (fixtureResult, error) {
	response, err := validateResponse(out.raw, invocation)
	if err != nil {
		return fixtureResult{}, err
	}
	if response.OK == nil || !*response.OK {
		return fixtureResult{}, fmt.Errorf("guest refused: %s", describeError(response))
	}
	var value fixtureResult
	if err := decodeStrict(response.Result, &value); err != nil {
		return value, err
	}
	return value, nil
}

func acceptanceCases(ctx context.Context, r *runner) []step {
	steps := []step{}
	binary := make([]byte, 256)
	for i := range binary {
		binary[i] = byte(i)
	}
	for _, fixture := range []struct {
		id           string
		input        map[string]any
		text, binary string
	}{
		{"empty", map[string]any{}, "", ""},
		{"utf8", map[string]any{"text": "空数据 / café / 🙂\u0000"}, "空数据 / café / 🙂\u0000", ""},
		{"binary", map[string]any{"binary": base64.StdEncoding.EncodeToString(binary)}, "", base64.StdEncoding.EncodeToString(binary)},
	} {
		req := newRequest("case-data-"+fixture.id, fixture.input)
		out, err := r.invoke(ctx, req, 3*time.Second)
		envelope := r.saveEnvelope("data-"+fixture.id, mustJSON(req), out.raw)
		value := fixtureResult{}
		if err == nil {
			value, err = resultOf(out, req.InvocationID)
		}
		steps = append(steps, step{CaseID: "A06-01/" + fixture.id, Name: "lossless " + fixture.id + " data", Expected: "Echo the exact bounded value, return the read-only query, and destroy the instance", OK: err == nil && value.Text == fixture.text && value.Binary == fixture.binary && value.QueryRows == "42" && out.reclaimed, Detail: fmt.Sprintf("text=%q binary=%q instance=%s reclaimed=%v", value.Text, value.Binary, out.instance, out.reclaimed), Error: errorText(err), Envelope: envelope})
	}
	steps = append(steps, caseInstanceState(ctx, r), caseAuthorization(ctx, r), caseMalformedQueryBudget(ctx, r), caseMemoryLimit(ctx, r))
	for _, variant := range []struct {
		id, fault string
		timeout   time.Duration
		upstream  bool
	}{
		{"pure-compute", "compute_loop", 200 * time.Millisecond, false},
		{"blocking-import", "blocking_query", 300 * time.Millisecond, false},
		{"deadline", "sleep", 200 * time.Millisecond, false},
		{"upstream-cancel", "compute_loop", 3 * time.Second, true},
	} {
		steps = append(steps, caseCancellation(ctx, r, variant.id, variant.fault, variant.timeout, variant.upstream))
	}
	stats := r.queries.stats()
	steps = append(steps, step{CaseID: "A06-04/reclamation", Name: "all invocation resources reclaimed", Expected: "No module, active invocation, query session, handle, database connection or completed dependency entry remains", OK: r.active.Load() == 0 && stats.Sessions == 0 && stats.Handles == 0 && stats.Completed == 0 && stats.DatabaseConnections == 0, Detail: fmt.Sprintf("active=%d sessions=%d handles=%d completed=%d database_connections=%d", r.active.Load(), stats.Sessions, stats.Handles, stats.Completed, stats.DatabaseConnections)})
	steps = append(steps, caseCostComparison(ctx, r))
	return steps
}

func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func caseInstanceState(ctx context.Context, r *runner) step {
	const name = "fresh instances do not retain mutable guest memory"
	first := newRequest("case-state-one", map[string]any{"state_set": 99})
	one, err := r.invoke(ctx, first, 3*time.Second)
	if err != nil {
		return step{CaseID: "A06-01/instance-memory", Name: name, Error: err.Error()}
	}
	a, err := resultOf(one, first.InvocationID)
	if err != nil {
		return step{CaseID: "A06-01/instance-memory", Name: name, Error: err.Error()}
	}
	second := newRequest("case-state-two", map[string]any{"state_set": 7})
	two, err := r.invoke(ctx, second, 3*time.Second)
	if err != nil {
		return step{CaseID: "A06-01/instance-memory", Name: name, Error: err.Error()}
	}
	b, err := resultOf(two, second.InvocationID)
	return step{CaseID: "A06-01/instance-memory", Name: name, Expected: "Two different instance identities start with state 0 while reusing one compiled module", OK: err == nil && a.StateBefore == 0 && a.StateAfter == 99 && b.StateBefore == 0 && b.StateAfter == 7 && one.instance != two.instance && one.reclaimed && two.reclaimed, Detail: fmt.Sprintf("compiled=%s first=%s state=%d->%d second=%s state=%d->%d", r.compiledDigest, one.instance, a.StateBefore, a.StateAfter, two.instance, b.StateBefore, b.StateAfter), Error: errorText(err)}
}

func caseAuthorization(ctx context.Context, r *runner) step {
	const name = "Host-retained grant refuses an ungranted read"
	req := newRequest("case-auth-deny", map[string]any{"value": 21})
	denied := withQueryGrant(ctx, queryGrant{Principal: "fixture-denied", AllowedQueries: map[string]bool{}})
	out, err := r.invoke(denied, req, 3*time.Second)
	env := r.saveEnvelope("authorization-denied", mustJSON(req), out.raw)
	if err != nil {
		return step{CaseID: "F0-E02/authorization", Name: name, Error: err.Error(), Envelope: env}
	}
	resp, err := validateResponse(out.raw, req.InvocationID)
	return step{CaseID: "F0-E02/authorization", Name: name, Expected: "The same named query succeeds with the reader fixture but returns no value/dependency with an empty Host grant", OK: err == nil && resp.OK != nil && !*resp.OK && resp.Error != nil && resp.Error.Code == "QUERY_FAILED" && len(resp.Result) == 0 && len(out.deps) == 0 && out.reclaimed, Detail: fmt.Sprintf("response=%s dependencies=%v reclaimed=%v", describeError(resp), out.deps, out.reclaimed), Error: errorText(err), Envelope: env}
}

func caseMalformedQueryBudget(ctx context.Context, r *runner) step {
	req := newRequest("case-malformed-budget", map[string]any{"fault": "malformed_query_budget"})
	out, err := r.invoke(ctx, req, 3*time.Second)
	value := fixtureResult{}
	if err == nil {
		value, err = resultOf(out, req.InvocationID)
	}
	return step{CaseID: "F0-E02/malformed-query-budget", Name: "malformed query attempts consume the budget", Expected: "Four malformed attempts return -1 and attempt five returns -4", OK: err == nil && value.QueryRows == "-4" && len(out.deps) == 0 && out.reclaimed, Detail: fmt.Sprintf("guest result=%s dependencies=%v", value.QueryRows, out.deps), Error: errorText(err), Envelope: r.saveEnvelope("malformed-query-budget", mustJSON(req), out.raw)}
}

func caseMemoryLimit(ctx context.Context, r *runner) step {
	req := newRequest("case-memory-limit", map[string]any{"fault": "memory_limit"})
	out, err := r.invoke(ctx, req, 3*time.Second)
	// A generic trap is not sufficient: the real Go allocator must report the
	// failed memory growth and the invocation must leave no reusable instance.
	memoryFailure := strings.Contains(out.stderr, "out of memory") || strings.Contains(out.stderr, "cannot allocate memory")
	return step{CaseID: "F0-E02/memory-budget", Name: "real Go memory growth is bounded", Expected: "A 256 MiB retained allocation fails under the configured 128 MiB memory maximum; the instance is destroyed", OK: err != nil && memoryFailure && out.reclaimed, Detail: fmt.Sprintf("limit_bytes=%d elapsed=%s reclaimed=%v allocator=%s cause=%v", uint64(memoryPages)*65536, out.elapsed, out.reclaimed, strings.SplitN(out.stderr, "\n", 2)[0], err)}
}

func caseCancellation(ctx context.Context, r *runner, id, fault string, timeout time.Duration, upstream bool) step {
	if fault == "blocking_query" && !r.databaseConfigured {
		return step{CaseID: "A06-04/" + id, Name: id + " cancellation and reclamation", Status: "blocked", Expected: "Cancel a real PostgreSQL query and reclaim its connection and guest resources", Error: "No disposable PostgreSQL fixture selected; set the variable named by -database-dsn-env. Timer-only unit fixtures do not prove database cancellation."}
	}
	input := map[string]any{"value": 1, "fault": fault}
	if fault == "sleep" {
		input["sleep_ms"] = 2000
	}
	req := newRequest("case-cancel-"+id, input)
	callCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	type completed struct {
		out outcome
		err error
	}
	done := make(chan completed, 1)
	start := time.Now()
	go func() { out, err := r.invoke(callCtx, req, timeout); done <- completed{out, err} }()
	readyDeadline := time.NewTimer(time.Second)
	defer readyDeadline.Stop()
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	ready := false
	var result completed
	finished := false
waitReady:
	for {
		stats := r.queries.stats()
		if (fault == "blocking_query" && stats.BlockedImports > 0) || (fault != "blocking_query" && stats.Handles > 0) {
			ready = true
			break
		}
		select {
		case result = <-done:
			finished = true
			break waitReady
		case <-readyDeadline.C:
			break waitReady
		case <-tick.C:
		}
	}
	if upstream || !ready {
		cancel()
	}
	cancelAt := time.Now()
	if !finished {
		select {
		case result = <-done:
		case <-time.After(cancellationBudget):
			return step{CaseID: "A06-04/" + id, Name: id + " cancellation", Expected: "Enter the declared fault, terminate and reclaim within the registered budget", Error: "invocation did not exit within the cancellation/reclamation budget"}
		}
	}
	elapsed := time.Since(start)
	reclaimElapsed := elapsed
	if upstream {
		reclaimElapsed = time.Since(cancelAt)
	}
	causeOK := isDeadline(result.err)
	if upstream {
		causeOK = result.err != nil && (strings.Contains(result.err.Error(), "context canceled")) && !isDeadline(result.err)
	}
	stats := r.queries.stats()
	ok := ready && causeOK && reclaimElapsed < cancellationBudget && result.out.reclaimed && r.active.Load() == 0 && stats.Sessions == 0 && stats.Handles == 0 && stats.Completed == 0 && stats.DatabaseConnections == 0
	return step{CaseID: "A06-04/" + id, Name: id + " cancellation and reclamation", Expected: "Observe the fault entry, the exact cancellation cause, and zero surviving instance/session/handles", OK: ok, Detail: fmt.Sprintf("entered=%v elapsed=%s reclamation=%s err=%v instance=%s reclaimed=%v", ready, elapsed, reclaimElapsed, result.err, result.out.instance, result.out.reclaimed), Metrics: map[string]any{"elapsed_ms": elapsed.Milliseconds(), "reclamation_ms": reclaimElapsed.Milliseconds(), "active_instances": r.active.Load(), "query_sessions": stats.Sessions, "query_handles": stats.Handles}, Envelope: r.saveEnvelope("cancel-"+id, mustJSON(req), result.out.raw)}
}

// nativeFixture performs the same bounded transform, echo and read-only fixture
// query as one guest call, with its stdin/stdout JSON round trip in memory.
func nativeFixture(req request) (fixtureResult, error) {
	raw, err := json.Marshal(req)
	if err != nil {
		return fixtureResult{}, err
	}
	var decoded struct {
		Input struct {
			Value     int64  `json:"value"`
			ValueText string `json:"value_text"`
			Text      string `json:"text"`
			Binary    string `json:"binary"`
		} `json:"input"`
	}
	if err = json.Unmarshal(raw, &decoded); err != nil {
		return fixtureResult{}, err
	}
	value := big.NewInt(decoded.Input.Value)
	if decoded.Input.ValueText != "" {
		var ok bool
		value, ok = new(big.Int).SetString(decoded.Input.ValueText, 10)
		if !ok {
			return fixtureResult{}, fmt.Errorf("invalid decimal input")
		}
	}
	value.Mul(value, big.NewInt(2))
	res := fixtureResult{ValueText: value.String(), QueryRows: "42", Text: decoded.Input.Text, Binary: decoded.Input.Binary}
	encoded, err := json.Marshal(map[string]any{"abi": "processor/v1", "invocation_id": req.InvocationID, "ok": true, "result": res})
	if err != nil {
		return res, err
	}
	env, err := validateResponse(encoded, req.InvocationID)
	if err != nil {
		return res, err
	}
	err = json.Unmarshal(env.Result, &res)
	return res, err
}

func currentRSS() (uint64, error) {
	if runtime.GOOS != "linux" {
		return 0, fmt.Errorf("RSS collection is not implemented for %s", runtime.GOOS)
	}
	data, err := os.ReadFile("/proc/self/statm")
	if err != nil {
		return 0, err
	}
	fields := strings.Fields(string(data))
	if len(fields) < 2 {
		return 0, fmt.Errorf("unexpected /proc/self/statm")
	}
	pages, err := strconv.ParseUint(fields[1], 10, 64)
	return pages * uint64(os.Getpagesize()), err
}

func durationMetrics(durations []time.Duration, total time.Duration, rss uint64) map[string]any {
	return map[string]any{"calls": len(durations), "p50_us": float64(percentile(durations, .5).Nanoseconds()) / 1000, "p95_us": float64(percentile(durations, .95).Nanoseconds()) / 1000, "p99_us": float64(percentile(durations, .99).Nanoseconds()) / 1000, "throughput_calls_per_second": float64(len(durations)) / total.Seconds(), "sampled_peak_host_rss_bytes": rss}
}

func caseCostComparison(ctx context.Context, r *runner) step {
	const name = "fixed-input native, single Wasm and three-stage costs"
	if _, err := currentRSS(); err != nil {
		return step{CaseID: "A06-04/cost-native-single-three", Name: name, Status: "blocked", Error: err.Error(), Expected: "Record complete-call distributions, throughput, instantiation cost and Host RSS for native and Wasm chains"}
	}
	all := map[string]any{}
	ok := true
	for _, mode := range []struct {
		name   string
		native bool
		stages int
	}{{"native_one", true, 1}, {"native_three", true, 3}, {"wasm_one", false, 1}, {"wasm_three", false, 3}} {
		durations := make([]time.Duration, 0, benchmarkCalls)
		instantiations := []time.Duration{}
		peakRSS := uint64(0)
		totalStart := time.Now()
		for i := 0; i < benchmarkCalls; i++ {
			input := map[string]any{"value_text": "21", "text": "固定 input 🙂", "binary": "AAECAw=="}
			callStart := time.Now()
			value := fixtureResult{}
			for stage := 0; stage < mode.stages; stage++ {
				req := newRequest(fmt.Sprintf("cost-%s-%d-%d", mode.name, i, stage), input)
				var err error
				if mode.native {
					value, err = nativeFixture(req)
				} else {
					var out outcome
					out, err = r.invoke(ctx, req, 3*time.Second)
					if err == nil {
						value, err = resultOf(out, req.InvocationID)
					}
					if !out.reclaimed && err == nil {
						err = fmt.Errorf("instance not reclaimed")
					}
					instantiations = append(instantiations, out.instantiate)
				}
				if err != nil {
					return step{CaseID: "A06-04/cost-native-single-three", Name: name, Error: mode.name + ": " + err.Error()}
				}
				input = map[string]any{"value_text": value.ValueText, "text": value.Text, "binary": value.Binary}
			}
			expected := "42"
			if mode.stages == 3 {
				expected = "168"
			}
			if value.ValueText != expected || value.Text != "固定 input 🙂" || value.Binary != "AAECAw==" {
				return step{CaseID: "A06-04/cost-native-single-three", Name: name, Error: "wrong value in " + mode.name}
			}
			durations = append(durations, time.Since(callStart))
			rss, err := currentRSS()
			if err != nil {
				return step{CaseID: "A06-04/cost-native-single-three", Name: name, Error: err.Error()}
			}
			if rss > peakRSS {
				peakRSS = rss
			}
		}
		metrics := durationMetrics(durations, time.Since(totalStart), peakRSS)
		metrics["stages"] = mode.stages
		metrics["measurement_scope"] = "Host process RSS sampled after complete calls; compiled cache is shared; a fresh instance is used for every Wasm stage"
		if !mode.native {
			metrics["fresh_instantiation_p50_us"] = float64(percentile(instantiations, .5).Nanoseconds()) / 1000
			metrics["fresh_instantiation_p95_us"] = float64(percentile(instantiations, .95).Nanoseconds()) / 1000
			budget := p95Budget
			if mode.stages == 3 {
				budget = chainP95Budget
			}
			metrics["p95_budget_us"] = budget.Microseconds()
			ok = ok && percentile(durations, .95) <= budget
		}
		ok = ok && peakRSS <= rssBudgetBytes
		all[mode.name] = metrics
	}
	return step{CaseID: "A06-04/cost-native-single-three", Name: name, Expected: "The same fixed input is correct in native/one/three-stage modes, with declared p95 and RSS budgets respected", OK: ok, Detail: "Native and Wasm distributions and fresh-instantiation costs recorded separately; budgets were fixed before the run", Metrics: all}
}
