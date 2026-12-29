//go:build linux

package f1_test

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"fons.dev/fons/internal/controlwire"
	"fons.dev/fons/internal/local"
)

// This is a bounded regression workload, not a release SLO. All workload sizes
// and pass/fail thresholds come from the versioned budget read before execution.
func TestF1PerformanceBudget(t *testing.T) {
	budgetBytes, err := os.ReadFile("budgets.json")
	if err != nil {
		t.Fatal(err)
	}
	var budget struct {
		Version  int    `json:"version"`
		Scope    string `json:"scope"`
		Workload struct {
			TextBytes        int `json:"text_bytes"`
			WarmupCommands   int `json:"warmup_commands"`
			MeasuredCommands int `json:"measured_commands"`
			Concurrency      int `json:"concurrency"`
		} `json:"workload"`
		Limits struct {
			DeadlineMS int `json:"command_deadline_ms"`
		} `json:"limits"`
		Thresholds struct {
			P95MS      float64 `json:"p95_ms"`
			P99MS      float64 `json:"p99_ms"`
			Throughput float64 `json:"throughput_per_second"`
			MaxRSSKiB  int64   `json:"max_rss_kib"`
			Errors     int     `json:"errors"`
		} `json:"thresholds"`
	}
	if err := json.Unmarshal(budgetBytes, &budget); err != nil {
		t.Fatal(err)
	}
	if budget.Version != 1 || budget.Workload.TextBytes < 1 || budget.Workload.TextBytes > 1024 || budget.Workload.WarmupCommands < 1 || budget.Workload.MeasuredCommands < 1 || budget.Workload.Concurrency < 1 || budget.Workload.Concurrency > budget.Workload.MeasuredCommands || budget.Limits.DeadlineMS < 1 || budget.Thresholds.P95MS <= 0 || budget.Thresholds.P99MS <= 0 || budget.Thresholds.Throughput <= 0 || budget.Thresholds.MaxRSSKiB <= 0 || budget.Thresholds.Errors != 0 {
		t.Fatal("invalid predeclared performance budget")
	}

	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(t.TempDir(), "fons")
	buildCtx, cancelBuild := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancelBuild()
	build := exec.CommandContext(buildCtx, filepath.Join(runtime.GOROOT(), "bin", "go"), "build", "-o", binary, "./cmd/fons")
	build.Dir = root
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build foreground CLI: %v\n%s", err, output)
	}
	f := newFixture(t, binary)
	host, _ := f.start(false)

	rpc := func(ctx context.Context, method string, params any) (json.RawMessage, error) {
		conn, err := local.Dial(ctx, f.database)
		if err != nil {
			return nil, err
		}
		response, err := controlwire.Call(ctx, conn, method, params)
		if err != nil {
			return nil, err
		}
		if !response.OK {
			return nil, response.Error
		}
		return response.Result, nil
	}
	deadline := time.Duration(budget.Limits.DeadlineMS) * time.Millisecond
	metadataCtx, cancelMetadata := context.WithTimeout(context.Background(), deadline)
	windowJSON, err := rpc(metadataCtx, "command.window", map[string]any{
		"command_id": commandID, "contract_version": "1.0.0",
		"input": map[string]string{"record_id": "budget-window", "expected_revision": "0", "text": "a"},
	})
	cancelMetadata()
	if err != nil {
		t.Fatal(err)
	}
	window := decode[struct {
		Epoch           string `json:"window_epoch"`
		NowMS           string `json:"now_ms"`
		ContractVersion string `json:"contract_version"`
	}](t, windowJSON)
	if len(window.Epoch) != 32 || len(window.NowMS) != 13 || window.ContractVersion != "1.0.0" {
		t.Fatalf("invalid server-provided operation window: %s", windowJSON)
	}
	text, expected := strings.Repeat("a", budget.Workload.TextBytes), strings.Repeat("A", budget.Workload.TextBytes)
	invoke := func(recordID string) error {
		var nonce [16]byte
		if _, err := rand.Read(nonce[:]); err != nil {
			return err
		}
		operationID := window.Epoch + "." + window.NowMS + "." + hex.EncodeToString(nonce[:])
		ctx, cancel := context.WithTimeout(context.Background(), deadline)
		defer cancel()
		response, err := rpc(ctx, "command.invoke", map[string]any{
			"command_id": commandID, "contract_version": "1.0.0", "operation_id": operationID,
			"input": map[string]string{"record_id": recordID, "expected_revision": "0", "text": text},
		})
		if err != nil {
			return err
		}
		var result commandResult
		if err := json.Unmarshal(response, &result); err != nil {
			return err
		}
		if result.OperationID != operationID || result.Outcome != "succeeded" || result.Value.RecordID != recordID || result.Value.Text != expected || result.Value.Revision != "1" {
			return fmt.Errorf("incorrect committed result for %s", recordID)
		}
		return nil
	}
	for i := 0; i < budget.Workload.WarmupCommands; i++ {
		if err := invoke(fmt.Sprintf("warmup-%04d", i)); err != nil {
			t.Fatalf("warmup command %d: %v", i, err)
		}
	}

	latencies := make([]float64, budget.Workload.MeasuredCommands)
	errorsByIndex := make([]error, budget.Workload.MeasuredCommands)
	jobs := make(chan int)
	var workers sync.WaitGroup
	for i := 0; i < budget.Workload.Concurrency; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for index := range jobs {
				started := time.Now()
				errorsByIndex[index] = invoke(fmt.Sprintf("measured-%04d", index))
				latencies[index] = float64(time.Since(started)) / float64(time.Millisecond)
			}
		}()
	}
	started := time.Now()
	for i := 0; i < budget.Workload.MeasuredCommands; i++ {
		jobs <- i
	}
	close(jobs)
	workers.Wait()
	elapsed := time.Since(started)

	// VmHWM is maintained by the kernel for the whole Host lifetime and includes
	// peaks between samples. Read it before shutdown removes the /proc entry.
	peakRSS, err := hostPeakRSSKiB(host.cmd.Process.Pid)
	if err != nil {
		t.Fatal(err)
	}
	doctorCtx, cancelDoctor := context.WithTimeout(context.Background(), deadline)
	doctor, err := rpc(doctorCtx, "host.doctor", map[string]any{})
	cancelDoctor()
	if err != nil {
		t.Fatal(err)
	}
	environment := decode[map[string]any](t, doctor)
	if environment["os"] != runtime.GOOS || environment["arch"] != runtime.GOARCH || environment["journal_mode"] != "wal" || environment["synchronous"] != "FULL" || environment["foreign_keys"] != true {
		t.Fatalf("unexpected Host environment: %s", doctor)
	}
	db := f.openReadOnly()
	var sqliteVersion, journalMode string
	if err := db.QueryRow("SELECT sqlite_version()").Scan(&sqliteVersion); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	if err := db.QueryRow("PRAGMA journal_mode").Scan(&journalMode); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	_ = db.Close()
	if journalMode != "wal" {
		t.Fatalf("actual SQLite journal=%s", journalMode)
	}
	environment["sqlite_version"] = sqliteVersion
	environment["sqlite_driver"] = "modernc.org/sqlite v1.61.0"
	environment["logical_cpus"] = runtime.NumCPU()
	environment["host_pid"] = strconv.Itoa(host.cmd.Process.Pid)
	environment["transport"] = "unix socket; one connection per request"

	errorCount := 0
	errorDetails := []string{}
	for i, err := range errorsByIndex {
		if err != nil {
			errorCount++
			errorDetails = append(errorDetails, fmt.Sprintf("command %d: %v", i, err))
		}
	}
	sort.Float64s(latencies)
	percentile := func(p float64) float64 {
		return latencies[int(math.Ceil(float64(len(latencies))*p))-1]
	}
	p50, p95, p99 := percentile(.50), percentile(.95), percentile(.99)
	throughput := float64(budget.Workload.MeasuredCommands) / elapsed.Seconds()
	budgetDigest := sha256.Sum256(budgetBytes)
	metrics := map[string]any{
		"version": 1, "scope": budget.Scope, "generated_at": time.Now().UTC().Format(time.RFC3339Nano),
		"budgets_sha256": hex.EncodeToString(budgetDigest[:]), "environment": environment,
		"workload": budget.Workload, "thresholds": budget.Thresholds,
		"p50_ms": p50, "p95_ms": p95, "p99_ms": p99, "throughput_per_second": throughput,
		"measured_seconds": elapsed.Seconds(), "max_rss_kib": peakRSS, "rss_source": "/proc/<Host-pid>/status VmHWM",
		"errors": errorCount, "error_details": errorDetails,
	}
	passed := errorCount == budget.Thresholds.Errors && p95 <= budget.Thresholds.P95MS && p99 <= budget.Thresholds.P99MS && throughput >= budget.Thresholds.Throughput && peakRSS <= budget.Thresholds.MaxRSSKiB
	metrics["passed"] = passed
	encoded, err := json.MarshalIndent(metrics, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("F1_METRICS %s", encoded)
	if output := os.Getenv("FONS_F1_METRICS_OUT"); output != "" {
		if err := os.WriteFile(output, append(encoded, '\n'), 0600); err != nil {
			t.Fatalf("write metrics artifact: %v", err)
		}
	}

	// Validate the authoritative atomic effects, not just the successful RPC
	// count, and confirm the foreground Host really releases its physical slot.
	want := budget.Workload.WarmupCommands + budget.Workload.MeasuredCommands
	f.assertCounts(want, want)
	f.stop(host)
	lock, err := local.Acquire(f.database)
	if err != nil {
		t.Fatalf("stopped Host retained instance exclusion: %v", err)
	}
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	if !passed {
		t.Fatalf("predeclared F1 budget failed: p95=%.3fms p99=%.3fms throughput=%.1f/s RSS=%dKiB errors=%d (%v)", p95, p99, throughput, peakRSS, errorCount, errorDetails)
	}
}

func hostPeakRSSKiB(pid int) (int64, error) {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
	if err != nil {
		return 0, err
	}
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 3 && fields[0] == "VmHWM:" && fields[2] == "kB" {
			value, err := strconv.ParseInt(fields[1], 10, 64)
			if err != nil || value <= 0 {
				return 0, fmt.Errorf("invalid Host VmHWM: %q", line)
			}
			return value, nil
		}
	}
	return 0, fmt.Errorf("Host VmHWM is unavailable")
}
