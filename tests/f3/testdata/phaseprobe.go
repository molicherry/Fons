// This package is visible only through the paired experiment's Go overlay.
package phaseprobe

import (
	"cmp"
	"context"
	"slices"
	"sync"
	"time"
)

type phase struct {
	name    string
	start   time.Time
	elapsed time.Duration
	rows    map[string][]time.Duration
	batches map[string][]*sample
}

var lock sync.Mutex
var current *phase
var phases []*phase

func Start(name string) {
	lock.Lock()
	defer lock.Unlock()
	now := time.Now()
	if current != nil {
		current.elapsed = now.Sub(current.start)
	}
	current = &phase{name: name, start: now, rows: make(map[string][]time.Duration), batches: make(map[string][]*sample)}
	phases = append(phases, current)
}

// Test client and server share one process. Associate only simultaneous
// requests and never serialize operation digests, arguments or query text.
type sampleKey struct{}
type sample struct {
	key    [32]byte
	us     int64
	stages map[string]time.Duration
}

var live = make(map[[32]byte]*sample)

func Client(ctx context.Context) context.Context {
	return context.WithValue(ctx, sampleKey{}, &sample{stages: make(map[string]time.Duration)})
}

func Link(ctx context.Context, key [32]byte) {
	if s, ok := ctx.Value(sampleKey{}).(*sample); ok {
		lock.Lock()
		defer lock.Unlock()
		if live[key] != nil || len(live) >= 32 {
			panic("unexpected in-flight requests")
		}
		s.key = key
		live[key] = s
	}
}

func Command(ctx context.Context, key [32]byte) (context.Context, func()) {
	lock.Lock()
	s := live[key]
	lock.Unlock()
	if s == nil {
		panic("missing synthetic client")
	}
	c := context.WithValue(ctx, sampleKey{}, s)
	start := time.Now()
	return c, func() { Observe(c, "invoke", start) }
}

func Complete(ctx context.Context, batch string, us int64) {
	s := ctx.Value(sampleKey{}).(*sample)
	lock.Lock()
	defer lock.Unlock()
	if live[s.key] != s || current == nil || len(current.batches[batch]) >= 10000 {
		panic("invalid sample")
	}
	delete(live, s.key)
	s.key = [32]byte{}
	s.us = us
	current.batches[batch] = append(current.batches[batch], s)
}

// Retain the actual requests at these ranks, including each warm-up batch.
// Stage totals for these samples are nested inside invoke and the HTTP time.
func tails(samples []*sample) map[string]any {
	slices.SortStableFunc(samples, func(a, b *sample) int { return cmp.Compare(a.us, b.us) })
	result := map[string]any{"requests": len(samples)}
	for name, p := range map[string]int{"p95": 95, "p99": 99, "max": 100} {
		s := samples[(p*len(samples)-1)/100]
		row := map[string]float64{"http": float64(s.us) / 1000}
		for k, total := range s.stages {
			row[k] = float64(total) / 1e6
		}
		result[name] = row
	}
	return result
}

func Observe(ctx context.Context, name string, began time.Time) {
	elapsed := time.Since(began)
	lock.Lock()
	defer lock.Unlock()
	if current != nil {
		if s, ok := ctx.Value(sampleKey{}).(*sample); ok {
			s.stages[name] += elapsed
		}
		row := current.rows[name]
		if len(row) >= 200000 {
			panic("unexpected workload")
		}
		current.rows[name] = append(row, elapsed)
	}
}

// Sort only after all three traffic levels and the final ACK.
func Finish() map[string]any {
	lock.Lock()
	if len(live) != 0 {
		panic("unfinished HTTP requests")
	}
	current.elapsed = time.Since(current.start)
	current = nil
	lock.Unlock()
	result := map[string]any{}
	for _, p := range phases {
		stats := map[string]any{}
		for name, times := range p.rows {
			slices.Sort(times)
			total, slow := time.Duration(0), 0
			for _, d := range times {
				total += d
				if d >= 10*time.Millisecond {
					slow++
				}
			}
			ms := func(n int) float64 { return float64(times[(n*len(times)-1)/100]) / 1e6 }
			stats[name] = map[string]any{"count": len(times), "slow_10ms": slow, "total_ms": float64(total) / 1e6,
				"p50_ms": ms(50), "p95_ms": ms(95), "p99_ms": ms(99), "max_ms": ms(100)}
		}
		requests := map[string]any{}
		for name, batch := range p.batches {
			requests[name] = tails(batch)
		}
		result[p.name] = map[string]any{"tails_ms": requests, "seconds": p.elapsed.Seconds(), "timings": stats}
	}
	return result
}
