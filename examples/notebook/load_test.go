package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"fons.dev/fons/sdk/host"
)

type sample struct {
	Mode      string  `json:"mode"`
	Round     int     `json:"round"`
	Clients   int     `json:"clients"`
	Reads     int     `json:"reads"`
	Writes    int     `json:"writes"`
	Rows      int     `json:"rows"`
	Elapsed   int64   `json:"elapsed_ns"`
	Latencies []int64 `json:"latencies_ns"`
}

func measure(t *testing.T, ctx context.Context, h *host.Host, mode string, n, clients int) sample {
	const count = 192
	s := sample{Mode: mode, Round: n, Clients: clients, Latencies: make([]int64, count)}
	text := strings.Repeat("x", 1024)
	var writes, reads, rows atomic.Int32
	run := func(i int) {
		id := fmt.Sprintf("%s-%d-%d", mode, n, i)
		if mode == "mixed" && i%4 != 0 {
			id = fmt.Sprintf("single-0-%d", i)
			resource := raw(target{id})
			then := time.Now()
			v, err := h.Query(ctx, get, resource)
			s.Latencies[i] = time.Since(then).Nanoseconds()
			var r record
			if err != nil || json.Unmarshal(v, &r) != nil || r.ID != id || r.Revision != 1 || r.Text != strings.ToUpper(text) {
				t.Error("query", id, err)
				return
			}
			reads.Add(1)
			return
		}
		command, size := put, 1
		data := raw(insert(id, text))
		if mode == "batch" {
			command, size = batch, 8
			list := entries{}
			for j := range size {
				list.Items = append(list.Items, insert(fmt.Sprintf("%s-%d", id, j), text))
			}
			data = raw(list)
		}
		op, err := h.NewOperation(ctx, command, data)
		if err != nil {
			t.Error("allocate", id, err)
			return
		}
		then := time.Now()
		r, err := h.Invoke(ctx, command, op, data)
		s.Latencies[i] = time.Since(then).Nanoseconds()
		if err != nil || r.Outcome != "succeeded" || r.OperationID != op {
			t.Error("apply", id, err)
			return
		}
		writes.Add(1)
		rows.Add(int32(size))
	}
	step := count
	if mode == "burst" {
		step = clients
	}
	began := time.Now()
	for start := 0; start < count; start += step {
		var group sync.WaitGroup
		ready := make(chan struct{})
		var next atomic.Int32
		for range clients {
			group.Go(func() {
				<-ready
				for {
					index := int(next.Add(1)) - 1
					if index >= step {
						return
					}
					run(start + index)
					if mode == "burst" {
						return
					}
				}
			})
		}
		close(ready)
		group.Wait()
	}
	s.Elapsed = time.Since(began).Nanoseconds()
	s.Writes, s.Rows, s.Reads = int(writes.Load()), int(rows.Load()), int(reads.Load())
	if t.Failed() || s.Writes+s.Reads != count {
		t.Fatalf("%s incomplete", mode)
	}
	sort.Slice(s.Latencies, func(i, j int) bool { return s.Latencies[i] < s.Latencies[j] })
	if s.Latencies[0] <= 0 || s.Latencies[190] >= int64(2*time.Second) || float64(count)*1e9/float64(s.Elapsed) < 30 {
		t.Fatalf("budget %s-%d", mode, n)
	}
	return s
}

// Run separately on the uninstrumented build. Reconcile receipt and owner
// counts outside this module once the Host has closed.
func TestIndependentLoad(t *testing.T) {
	dir := os.Getenv("NOTEBOOK_EVIDENCE")
	if dir == "" {
		t.Skip("acceptance directory required")
	}
	c, _, ctx := settings(t, "load")
	h := open(t, c)
	var samples []sample
	for _, v := range []struct {
		name    string
		clients int
	}{{"single", 1}, {"batch", 8}, {"mixed", 8}, {"burst", 32}} {
		for n := range 3 {
			samples = append(samples, measure(t, ctx, h, v.name, n, v.clients))
		}
	}
	stop(t, h)
	if err := os.WriteFile(filepath.Join(dir, "load.json"), raw(samples), 0600); err != nil {
		t.Fatal(err)
	}
}
