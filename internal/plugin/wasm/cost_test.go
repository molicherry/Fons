//go:build fons_wasm && fons_cost && (linux || windows)

package wasm

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"fons.dev/fons/internal/plugin/wasm/testdata/cost"
	"github.com/tetratelabs/wazero"
)

// The native verifier runs each variant in a new, uninstrumented test process.
// Compilation, cold instantiation, complete calls and process high water are
// separate measurements. Disk I/O and RPC are covered by the Host workload.
func TestProcessorV1Costs(t *testing.T) {
	for _, variant := range []struct {
		name   string
		stages int
		guest  bool
	}{
		{"go1", 1, false}, {"go3", 3, false}, {"wasm1", 1, true}, {"wasm3", 3, true},
	} {
		t.Run(variant.name, func(t *testing.T) {
			chain := costChain{host: NewHost(), stages: variant.stages}
			if variant.guest {
				chain.compile(t)
			}
			var rows []map[string]any
			for _, task := range []string{"validate", "transform", "compute"} {
				for _, size := range []int{64, 4096} {
					input := cost.Value{Task: task, Text: strings.Repeat("Fons2026", size/8)}
					for _, workers := range []int{1, 4, 8} {
						rows = append(rows, chain.measure(t, input, workers))
					}
				}
			}
			for _, p := range chain.programs {
				<-p.Retire()
			}
			if len(chain.host.programs)+len(chain.host.buffers) != 0 {
				t.Fatal("compiled program or startup memory retained")
			}
			report, err := json.Marshal(map[string]any{
				"variant": variant.name, "stages": chain.stages, "guest_pin": chain.pin,
				"cold": chain.setup, "max_rss_kib": peakKiB(t), "rows": rows,
			})
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("F2A_COST %s", report)
		})
	}
}

type costChain struct {
	host     *Host
	stages   int
	pin      string
	programs []*Program
	setup    []map[string]int64
}

func (c *costChain) compile(t *testing.T) {
	raw := buildGuestAt(t, "testdata/cost/guest", "-s -w")
	c.pin = "sha256:" + hashBytes(raw)
	for range c.stages {
		elapsed := startABITimer(t)
		p, err := c.host.Compile(t.Context(), raw)
		if err != nil {
			t.Fatal(err)
		}
		compile := elapsed()
		t.Cleanup(func() { p.Retire() })
		c.programs = append(c.programs, p)
		cfg := wazero.NewModuleConfig().WithName("").WithStartFunctions()
		elapsed = startABITimer(t)
		mod, err := p.rt.InstantiateModule(instanceContext(t.Context()), p.code, cfg)
		fresh := elapsed()
		if err != nil {
			t.Fatal(err)
		}
		if err := mod.Close(t.Context()); err != nil {
			t.Fatal(err)
		}
		c.setup = append(c.setup, map[string]int64{
			"compile_us": compile.Microseconds(), "instantiate_us": fresh.Microseconds(),
			"peak_so_far_kib": peakKiB(t),
		})
	}
}

func (c *costChain) invoke(parent context.Context, id string, seq int, input, want cost.Value) error {
	ctx, cancel := context.WithTimeout(parent, 3*time.Second)
	defer cancel()
	got := input
	for stage := range c.stages {
		if len(c.programs) == 0 {
			got = cost.Apply(got)
			continue
		}
		req := request()
		req.Provider.ID = fmt.Sprintf("cost.step%d", stage)
		req.Provider.Release = c.pin
		req.Contract.ID = "cost." + input.Task
		req.InvocationID = fmt.Sprintf("%s-%d-%d", id, seq, stage)
		data, err := json.Marshal(got)
		if err != nil {
			return err
		}
		req.Input = data
		reply, err := c.programs[stage].Invoke(ctx, req, allow, nil)
		if err != nil {
			return err
		}
		got = cost.Value{}
		if err := json.Unmarshal(reply.Result, &got); err != nil {
			return err
		}
	}
	if got != want {
		return fmt.Errorf("incorrect %s result at stage count %d", id, c.stages)
	}
	return ctx.Err()
}

func (c *costChain) measure(t *testing.T, input cost.Value, workers int) map[string]any {
	task, size := input.Task, len(input.Text)
	want := input
	for range c.stages {
		want = cost.Apply(want)
	}
	if int(want.Stages) != c.stages || (task == "transform" && want.Text != strings.ToUpper(input.Text)) || (task != "transform" && want.Total == 0) {
		t.Fatal("invalid reference output")
	}
	ctx := t.Context()
	id := fmt.Sprintf("%s-%d-%d", task, size, workers)
	run := func(seq int) error { return c.invoke(ctx, id, seq, input, want) }
	const count = 100
	for i := range 10 {
		if err := run(-i - 1); err != nil {
			t.Fatal(err)
		}
	}
	elapsed := startABITimer(t)
	var latencies [count]time.Duration
	var failures [count]error
	var group sync.WaitGroup
	begin := make(chan struct{})
	for worker := range workers {
		group.Go(func() {
			<-begin
			for i := worker; i < count; i += workers {
				start := elapsed()
				failures[i] = run(i)
				latencies[i] = elapsed() - start
			}
		})
	}
	start := elapsed()
	close(begin)
	group.Wait()
	total := elapsed() - start
	for _, err := range failures {
		if err != nil {
			t.Fatalf("%s bytes=%d workers=%d: %v", task, size, workers, err)
		}
	}
	if len(c.host.running)+len(c.host.queued) != 0 {
		t.Fatal("execution slot retained")
	}
	slices.Sort(latencies[:])
	return map[string]any{
		"task": task, "input_bytes": size, "workers": workers, "warmups": 10, "calls": count, "errors": 0,
		"p50_ns": latencies[49].Nanoseconds(), "p95_ns": latencies[94].Nanoseconds(), "p99_ns": latencies[98].Nanoseconds(),
		"calls_per_second": float64(count) / total.Seconds(), "peak_so_far_kib": peakKiB(t),
	}
}
