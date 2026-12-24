//go:build fons_recovery && fons_data && fons_web && (linux || windows)

package workspace

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/modules/execution"
	rec "fons.dev/fons/internal/recovery"
)

type trialBudget struct {
	Load struct {
		Initial     int     `json:"initial_records"`
		Bytes       int     `json:"payload_bytes"`
		Reject      []int   `json:"rejected_bytes"`
		Concurrency []int   `json:"concurrency"`
		Repeat      int     `json:"repetitions"`
		Warm        int     `json:"warmup_per_level"`
		Measured    int     `json:"measured_per_level"`
		P95         float64 `json:"p95_ms"`
		P99         float64 `json:"p99_ms"`
		Errors      int     `json:"maximum_errors"`
	}
	Life struct {
		Active      int     `json:"active_seconds"`
		Idle        int     `json:"idle_seconds"`
		Extended    int     `json:"extended_linux_phase_seconds"`
		Period      int     `json:"cycle_ms"`
		Writes      int     `json:"writes_per_cycle"`
		Sample      int     `json:"sample_seconds"`
		MinCycles   float64 `json:"minimum_cycles_fraction"`
		Retention   int64   `json:"retention_ms"`
		DrainEvents int     `json:"backlog_deadline_seconds"`
		Cleanup     int     `json:"max_reclaim_seconds"`
		Shutdown    int64   `json:"drain_ms"`
		PeakRSS     int64   `json:"peak_rss_mib"`
		Disk        int64   `json:"max_disk_growth_mib"`
		Handles     int64   `json:"peak_handles"`
		Goroutines  int64   `json:"peak_goroutines"`
		Connections int64   `json:"max_pg_connections_per_database"`
		Workers     int32   `json:"remaining_workers"`
		Sessions    int     `json:"remaining_sessions"`
		Streams     int     `json:"remaining_streams"`
		IdleHandles int64   `json:"idle_extra_handles"`
		IdleGo      int64   `json:"idle_extra_goroutines"`
		RSSRate     float64 `json:"max_idle_rss_mib_per_minute"`
		DiskRate    float64 `json:"max_idle_disk_mib_per_minute"`
		HandleRate  float64 `json:"max_idle_handles_per_minute"`
		GoRate      float64 `json:"max_idle_goroutines_per_minute"`
	} `json:"lifecycle"`
}

type observation struct {
	At          int64 `json:"elapsed_ms"`
	RSS         int64 `json:"rss_bytes"`
	Peak        int64 `json:"peak_rss_bytes"`
	Handles     int64 `json:"handles"`
	Go          int64 `json:"goroutines"`
	Disk        int64 `json:"disk_bytes"`
	Connections int64 `json:"max_pg_connections"`
	Workers     int32 `json:"workers"`
	Sessions    int   `json:"sessions"`
	Streams     int   `json:"streams"`
}
type trial struct {
	operator
	budget   trialBudget
	dirs, pg []string
	base     int64
	result   args
	report   string
	name     string
	stream   string
	active   *core.Domain
	cycleUS  [][]int64
	clock    requestClock
}

func profile(t *testing.T, driver string) *trial {
	if os.Getenv("FONS_F3_LIFECYCLE") != "1" {
		t.Skip("run with the F3 acceptance driver")
	}
	if runtime.Version() != "go1.26.0" || runtime.GOARCH != "amd64" || runtime.GOMAXPROCS(0) != 4 {
		t.Fatal("unexpected platform")
	}
	raw := fileBytes(t, "../../tests/f3/budget.json")
	s := &trial{name: driver}
	if e := json.Unmarshal(raw, &s.budget); e != nil {
		t.Fatal(e)
	}
	b := s.budget.Load
	l := &s.budget.Life
	if b.Initial != 10000 || b.Bytes != 1024 || b.Repeat != 3 || b.Errors != 0 || l.Active != l.Idle || l.Retention != execution.RetentionMS || l.Active < 180 || l.Sample <= 0 || l.Writes <= 0 || l.Period <= 0 {
		t.Fatal("budget mismatch")
	}
	if os.Getenv("FONS_F3_EXTENDED") == "1" {
		if runtime.GOOS != "linux" {
			t.Fatal("extended profile requires Linux")
		}
		s.name += "-extended"
		l.Active, l.Idle = l.Extended, l.Extended
	}
	s.clock = nativeRequestClock()
	if s.clock.Frequency <= 1000 || s.clock.now() < 0 {
		t.Fatal("invalid request clock")
	}
	s.result = args{"request_clock": s.clock, "passed": false, "profile": s.name, "budget_digest": rec.Digest(raw), "started_at": timestamp(), "active_seconds": l.Active, "idle_seconds": l.Idle, "measurement": "Host and HTTP driver in one native Go test process"}
	dir := os.Getenv("FONS_F3_REPORT")
	if !filepath.IsAbs(dir) {
		t.Fatal("missing F3 report directory")
	}
	s.report = filepath.Join(dir, "lifecycle-"+s.name+".json")
	return s
}

func (s *trial) save() {
	b, e := json.MarshalIndent(s.result, "", "  ")
	if e != nil {
		s.t.Fatal(e)
	}
	if e = os.WriteFile(s.report, append(b, '\n'), 0600); e != nil {
		s.t.Fatal(e)
	}
}

func (s *trial) resources(began time.Time) observation {
	t := s.t
	t.Helper()
	rss, peak, n := processUsage(t)
	sessions, streams := s.h.web.server.Stats()
	o := observation{At: time.Since(began).Milliseconds(), RSS: rss, Peak: peak, Handles: n, Go: int64(runtime.NumGoroutine()), Workers: s.h.data.execution.running.Load(), Sessions: sessions, Streams: streams}
	for _, dir := range s.dirs {
		if e := filepath.Walk(dir, func(_ string, st os.FileInfo, e error) error {
			if os.IsNotExist(e) {
				return nil
			}
			if e == nil && st.Mode().IsRegular() {
				o.Disk += st.Size()
			}
			return e
		}); e != nil {
			t.Fatal(e)
		}
	}
	for _, dsn := range s.pg {
		c, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		db, e := pgx.Connect(c, dsn)
		if e != nil {
			cancel()
			t.Fatal("metrics connection")
		}
		var size, sessions int64
		e = db.QueryRow(c, `SELECT pg_database_size(current_database()),(SELECT count(*) FROM pg_stat_activity
        WHERE datname=current_database() AND backend_type='client backend' AND pid<>pg_backend_pid())`).Scan(&size, &sessions)
		_ = db.Close(c)
		cancel()
		if e != nil {
			t.Fatal("database counters")
		}
		o.Disk += size
		o.Connections = max(o.Connections, sessions)
	}
	l := s.budget.Life
	if s.base == 0 {
		s.base = o.Disk
	}
	if rss < 1 || peak < 1 || n < 1 || o.Disk <= 0 || peak > l.PeakRSS<<20 || o.Disk-s.base > l.Disk<<20 || n > l.Handles || o.Go > l.Goroutines || o.Connections > l.Connections || o.Workers != 2 {
		s.result["violation"] = o
		s.save()
		t.Fatalf("resource budget exceeded %+v", o)
	}
	return o
}

func (s *trial) slope(name string, samples []observation) {
	t := s.t
	t.Helper()
	// Ordinary least squares against actual elapsed wall time. An endpoint
	// delta is checked separately so one late jump is also visible.
	rate := func(value func(observation) int64) float64 {
		var x, y, xx, xy float64
		for _, m := range samples {
			a, b := float64(m.At)/60000, float64(value(m))
			x += a
			y += b
			xx += a * a
			xy += a * b
		}
		n := float64(len(samples))
		if n < 3 || n*xx <= x*x {
			t.Fatal("insufficient samples")
		}
		return (n*xy - x*y) / (n*xx - x*x)
	}
	rss := rate(func(m observation) int64 { return m.RSS }) / (1 << 20)
	disk := rate(func(m observation) int64 { return m.Disk }) / (1 << 20)
	handles := rate(func(m observation) int64 { return m.Handles })
	goroutines := rate(func(m observation) int64 { return m.Go })
	s.result[name] = samples
	s.result[name+"_growth_per_minute"] = args{"rss_mib": rss, "disk_mib": disk, "handles": handles, "goroutines": goroutines}
	s.save()
	if name == "idle" {
		first, last := samples[0], samples[len(samples)-1]
		l := s.budget.Life
		if last.At < int64(l.Idle)*1000 || last.Handles-first.Handles > l.IdleHandles || last.Go-first.Go > l.IdleGo || rss > l.RSSRate || disk > l.DiskRate || handles > l.HandleRate || goroutines > l.GoRate {
			t.Fatalf("idle growth budget exceeded %+v", s.result[name+"_growth_per_minute"])
		}
	}
}
