//go:build fons_data && fons_web && fons_web_series && linux

package f2_test

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"fons.dev/fons/internal/workspace"
)

// Use the native smoke driver against a separate Web-only executable.
// Keep the session, HTTP connection pool and store across all 96 groups.
func TestWebSeries(t *testing.T) {
	out := fixture(t, "REPORT")
	var cfg struct {
		Smoke limits `json:"smoke"`
	}
	read(t, "budget.json", &cfg)
	l := cfg.Smoke
	if runtime.Version() != "go1.26.0" || runtime.GOARCH != "amd64" || runtime.GOMAXPROCS(0) != 4 ||
		l.Initial != 10000 || l.Size != 1024 || l.Count != 192 || l.Warm != 32 || !slices.Contains(l.Concurrency, 32) {
		t.Fatal("unexpected Web series inputs")
	}
	site := t.TempDir()
	svc := setup(t, "sqlite", false, false)
	p := prepare(t, site, fixture(t, "WEB_BIN"), "sqlite", svc, true, l)
	before := bytesUsed(t, svc, site)
	d := newDriver(t, p)
	batches := []object{d.webBatch(t, l, 0, l.Warm, time.Time{}, nil)}
	// Keep all completed groups including a failed one. Neither response
	// bodies nor live credentials belong in a timing report.
	defer func() {
		if t.Failed() {
			save(t, filepath.Join(out, "rejected.json"), batches)
		}
	}()
	// Reuse each latency's end timestamp. Keep partial intervals so the
	// counts reconcile with all acknowledged operations after warm-up.
	ends := make([]time.Duration, 96*l.Count)
	started := time.Now()
	for n := 1; n <= 96 && !t.Failed(); n++ {
		batches = append(batches, d.webBatch(t, l, n, l.Count, started, ends[(n-1)*l.Count:n*l.Count]))
	}
	elapsed := time.Since(started)
	d.client.CloseIdleConnections()
	if t.Failed() {
		p.stop(t, l.Shutdown)
		return
	}
	const interval = 100 * time.Millisecond
	buckets := make([]int, elapsed/interval+1)
	for _, end := range ends {
		if end <= 0 || end > elapsed {
			t.Fatal("response outside active interval")
		}
		buckets[end/interval]++
	}
	peakBytes := peak(t, p.cmd.Process.Pid)
	growth := bytesUsed(t, svc, site) - before
	p.stop(t, l.Shutdown)
	if peakBytes > l.RSS<<20 || growth > l.Growth<<20 || l.Workers != 0 {
		t.Fatalf("resource budget peak %d growth %d", peakBytes, growth)
	}

	db, err := sql.Open("sqlite", workspace.Location(site))
	must(t, err)
	defer db.Close()
	var rows, seeds, receipts, matched int
	must(t, db.QueryRow(`SELECT count(*), count(*) FILTER (WHERE last_operation_id='seed' AND revision=1 AND text=?)
         FROM example_transform_records`, strings.Repeat("B", l.Size)).Scan(&rows, &seeds))
	must(t, db.QueryRow(`SELECT count(*) FROM fons_command_receipts`).Scan(&receipts))
	must(t, db.QueryRow(`SELECT count(*) FROM example_transform_records r
         JOIN fons_command_receipts c ON r.app_id=c.app_id AND r.last_operation_id=c.operation_id
         WHERE r.app_id='studio' AND r.revision=1 AND r.text=? AND c.outcome='succeeded'
           AND c.command_id='example.transform.put' AND c.idempotency_scope='deployment:workspace'
           AND json_extract(c.target_scope_json,'$.record_id')=r.record_id
           AND json_extract(c.result_json,'$.record_id')=r.record_id
           AND json_extract(c.result_json,'$.text')=r.text
           AND json_extract(c.result_json,'$.revision')='1'`, strings.Repeat("A", l.Size)).Scan(&matched))
	if seeds != l.Initial || rows != seeds+receipts || receipts != l.Warm+96*l.Count || matched != receipts {
		t.Fatalf("mismatch after shutdown: %d rows, %d seeds, %d receipts, %d matches", rows, seeds, receipts, matched)
	}
	save(t, filepath.Join(out, "series.json"), object{
		"completed_100ms": buckets, "clients": 32, "elapsed_ns": elapsed.Nanoseconds(), "batches": batches, "initial": seeds,
		"records": rows, "receipts": receipts, "matched": matched, "peak_bytes": peakBytes,
		"growth_bytes": growth, "shutdown_ms": p.shutdown,
		"host_user_ms":   p.cmd.ProcessState.UserTime().Milliseconds(),
		"host_system_ms": p.cmd.ProcessState.SystemTime().Milliseconds(),
	})
}

func (d driver) webBatch(t *testing.T, l limits, group, n int, startSeries time.Time, ends []time.Duration) object {
	t.Helper()
	text, want := strings.Repeat("a", l.Size), strings.Repeat("A", l.Size)
	latencies := make([]int64, n)
	failures := make([]error, n)
	ctx, cancel := context.WithTimeout(t.Context(), time.Duration(l.Seconds)*time.Second)
	defer cancel()
	queue := make(chan int)
	var workers sync.WaitGroup
	for range 32 {
		workers.Go(func() {
			for i := range queue {
				start := time.Now()
				request, done := context.WithTimeout(ctx, 5*time.Second)
				failures[i] = d.invoke(request, fmt.Sprintf("series-%d-%d", group, i), text, want)
				done()
				end := time.Now()
				latencies[i] = end.Sub(start).Nanoseconds()
				if ends != nil {
					ends[i] = end.Sub(startSeries)
				}
			}
		})
	}
	start := time.Now()
	for i := range n {
		queue <- i
	}
	close(queue)
	workers.Wait()
	elapsed := time.Since(start)
	failed := 0
	for _, err := range failures {
		if err != nil {
			failed++
		}
	}
	sorted := slices.Clone(latencies)
	slices.Sort(sorted)
	q := func(p float64) float64 { return float64(sorted[int(math.Ceil(p*float64(n)))-1]) / 1e6 }
	if failed != 0 || sorted[0] < 1 || elapsed > time.Duration(l.Seconds)*time.Second || q(.95) > l.P95 || q(.99) > l.P99 {
		t.Errorf("group %d errors %d elapsed %v p95 %.3f p99 %.3f", group, failed, elapsed, q(.95), q(.99))
	}
	return object{"group": group, "elapsed_ns": elapsed.Nanoseconds(), "latencies_ns": latencies, "errors": failed}
}
