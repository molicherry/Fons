//go:build fons_recovery && fons_data && fons_web && (linux || windows)

package workspace

import (
	"context"
	"fmt"
	"runtime"
	"testing"
	"time"

	"fons.dev/fons/internal/testdb"
)

func TestNativeLifecycle(t *testing.T) {
	for _, driver := range []string{"sqlite", "postgres"} {
		t.Run(driver, func(t *testing.T) { runLifecycle(t, driver) })
	}
}

func runLifecycle(t *testing.T, driver string) {
	s := profile(t, driver)
	root := t.TempDir()
	s.dirs = []string{root}
	usingRedis := runtime.GOOS == "linux"
	if usingRedis {
		for _, mode := range []string{"cache", "facts"} {
			r := testdb.StartRedis(t, mode)
			key := "FONS_CACHE"
			if mode == "facts" {
				key = "FONS_FACTS"
			}
			t.Setenv(key, r.URL)
			s.dirs = append(s.dirs, r.Dir)
		}
	}
	variable := "FONS_PRIMARY"
	s.stream = "primary"
	extra := driver == "sqlite"
	if extra {
		variable = "FONS_SOURCE_EXTRA"
		s.stream = "extra"
	}
	dsn := testdb.Postgres(t)
	s.pg = []string{dsn}
	t.Setenv(variable, dsn)
	shell := readBuild(t, "web")
	cfg, e := Init(t.Context(), root, Config{App: "life", Driver: driver, RuntimeDir: shell.Path, RuntimePin: shell.Release, Sources: extra, Cache: usingRedis, Facts: usingRedis, Events: true, Tasks: true})
	if e != nil {
		t.Fatal(e)
	}
	o, stop := start(t, root, cfg)
	s.operator = o
	defer func() {
		if t.Failed() {
			s.result["passed"] = false
		}
		s.result["cycle_us"] = s.cycleUS
		s.save()
	}()
	if extra {
		s.call("source.register", args{"operation_id": "register", "source_id": "extra", "connection_ref": "FONS_SOURCE_EXTRA"})
		s.bind(records.Owner, records.ID, "extra", "1")
	}
	s.active, e = s.h.eventSource(t.Context(), s.stream)
	if e != nil {
		t.Fatal(e)
	}
	for _, name := range []string{"editor", "inspector"} {
		p := readBuild(t, "examples/web/"+name)
		changeRelease(o, p, name, "install", "0")
		changeRelease(o, p, name, "activate", "0")
	}
	s.call("task.grant", args{"expected_revision": "1", "expires_at_ms": decimal(time.Now().Add(4 * time.Hour).UnixMilli())})
	if usingRedis {
		info := s.call("facts.status", args{})
		s.call("facts.open", args{"storage_identity": info["storage_identity"], "writers_stopped": true, "reconciled": true})
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	s.h.serveWeb(ctx, done)
	s.result["redis"] = usingRedis
	s.result["initial"] = s.resources(time.Now())
	s.save()
	t.Logf("seeding %d journaled HTTP writes", s.budget.Load.Initial)
	total := s.load()
	beganDrain := time.Now()
	s.drain(total, 0)
	s.result["initial_drain_ms"] = time.Since(beganDrain).Milliseconds()
	s.save()
	t.Logf("%d committed, active phase %ds", total, s.budget.Life.Active)
	ids := s.traffic()
	total += len(ids) * s.budget.Life.Writes
	s.drain(total, len(ids))
	s.cleanup(total, ids)
	t.Logf("retired %d events and %d tasks, idle phase %ds", total, len(ids), s.budget.Life.Idle)
	s.idle()
	s.drain(total+1, len(ids)+1)
	s.assertCounts(total+1, 1, 1)
	if usingRedis {
		if s.call("facts.receipt", args{"operation_id": "tick.1"})["revision"] != "1" {
			t.Fatal("first Redis effect missing")
		}
	}
	start := time.Now()
	cancel()
	drain, cancelDrain := context.WithTimeout(context.Background(), time.Duration(s.budget.Life.Shutdown)*time.Millisecond)
	defer cancelDrain()
	if e = s.h.drainWeb(drain); e != nil {
		t.Fatal(e)
	}
	select {
	case e = <-done:
		if e != nil {
			t.Fatal(e)
		}
	case <-drain.Done():
		t.Fatal("web drain stalled")
	}
	stop()
	ms := time.Since(start).Milliseconds()
	sessions, streams := s.h.web.server.Stats()
	workers := s.h.data.execution.running.Load()
	l := s.budget.Life
	if ms > l.Shutdown || sessions != l.Sessions || streams != l.Streams || workers != l.Workers {
		t.Fatalf("shutdown budget %dms %d %d %d", ms, sessions, streams, workers)
	}
	s.result["shutdown"] = args{"ms": ms, "workers": workers, "sessions": sessions, "streams": streams}
	// Check the release inventory, all SQL domains and optional durable
	// facts together after the last cycle using an independent reader.
	req := backupRequest(t, root)
	cut := mustRecovery(t, "backup", req)
	verify := verifyRequest(req, cut.Pin)
	v := mustRecovery(t, "verify", verify)
	d := v.Databases[len(v.Databases)-1]
	if d.Records != int64(total+1) || d.Receipts != 1 || v.EventEffects != d.Records || len(d.Streams) != 1 || d.Streams[0].Floor != d.Records || v.TaskEffects != int64(len(ids)+1) || v.Tasks != 1 || v.Active != 0 || v.Artifacts != 3 || usingRedis && (v.Facts == nil || v.Facts.Receipts != len(ids)) {
		t.Fatal("final recovery point differs from live totals")
	}
	s.result["verified"] = args{"records": d.Records, "receipts": d.Receipts, "floor": d.Streams[0].Floor, "events": v.EventEffects, "tasks": v.TaskEffects, "retained_tasks": v.Tasks, "active": v.Active, "releases": v.Artifacts}
	s.result["finished_at"] = timestamp()
	s.result["passed"] = true
}

func (s *trial) drain(events, tasks int) {
	s.t.Helper()
	expiry := time.Now().Add(time.Duration(s.budget.Life.DrainEvents) * time.Second)
	for {
		meta := s.call("execution.status", args{})
		stream := s.call("event.status", args{"source_id": s.stream})
		if meta["worker_errors"] != "0" || stream["failed"] != "0" {
			s.t.Fatal("worker or stream failed", meta, stream)
		}
		count := fmt.Sprint(events)
		if meta["event_effects"] == count && meta["task_effects"] == fmt.Sprint(tasks) && meta["active_tasks"] == "0" && stream["last_sequence"] == count && stream["acknowledged_sequence"] == count {
			return
		}
		if time.Now().After(expiry) {
			s.t.Fatal("drain timed out", meta, stream)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func (s *trial) traffic() []string {
	t := s.t
	t.Helper()
	l := s.budget.Life
	ids := []string{}
	pin := readBuild(t, "examples/web/editor")
	start := time.Now()
	end := start.Add(time.Duration(l.Active) * time.Second)
	period := time.Duration(l.Period) * time.Millisecond
	samples := []observation{s.resources(start)}
	next := start.Add(time.Duration(l.Sample) * time.Second)
	for i := 1; time.Now().Before(end); i++ {
		name := fmt.Sprintf("tick.%d", i)
		w := s.session()
		w.batch(name, l.Writes, l.Writes)
		w.close()
		rev := int64(2*i - 1)
		changeRelease(s.operator, pin, "editor", "disable", decimal(rev))
		changeRelease(s.operator, pin, "editor", "activate", decimal(rev+1))
		s.call("web.gc", args{})
		task := s.call("task.submit", args{"idempotency_key": name})
		ids = append(ids, task["task_id"].(string))
		if s.h.config.Facts {
			put := args{"operation_id": name, "key": "tick", "expected_revision": fmt.Sprint(i - 1), "value": args{"step": i}}
			for range 2 {
				if s.call("facts.put", put)["revision"] != fmt.Sprint(i) {
					t.Fatal("Redis duplicate")
				}
			}
			if s.call("cache.get", args{"record_id": name + "-0"})["data"].(args)["revision"] != "1" {
				t.Fatal("projection")
			}
		}
		target := start.Add(time.Duration(i) * period)
		if target.After(end) {
			target = end
		}
		if d := time.Until(target); d > 0 {
			time.Sleep(d)
		}
		if !time.Now().Before(next) {
			samples = append(samples, s.resources(start))
			next = next.Add(time.Duration(l.Sample) * time.Second)
			s.result["cycles"] = i
			s.result["active"] = samples
			s.save()
		}
	}
	if float64(len(ids)) < float64(l.Active*1000)/float64(l.Period)*l.MinCycles {
		t.Fatal("too few complete cycles", len(ids))
	}
	s.slope("active", samples)
	return ids
}
func (s *trial) idle() {
	l := s.budget.Life
	start := time.Now()
	samples := []observation{s.resources(start)}
	for i := l.Sample; i <= l.Idle; i += l.Sample {
		time.Sleep(time.Until(start.Add(time.Duration(i) * time.Second)))
		samples = append(samples, s.resources(start))
		s.result["idle"] = samples
		s.save()
	}
	s.slope("idle", samples)
}
