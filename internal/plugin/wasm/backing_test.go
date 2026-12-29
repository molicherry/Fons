//go:build fons_wasm

package wasm

import (
	"bytes"
	"context"
	"sync"
	"testing"

	"github.com/tetratelabs/wazero"
)

func TestProcessorV1BackingIsolation(t *testing.T) {
	const page = 65536
	h := NewHost()
	p, err := h.Compile(t.Context(), commandModule(43, nil, false))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Retire()

	// A module close, including one triggered by proc_exit, is not by
	// itself permission to hand storage to another invocation.
	first := invocationMemory{cache: h.buffers}
	mod, err := p.rt.InstantiateModule(first.context(t.Context()), p.code, wazero.NewModuleConfig().WithName("").WithStartFunctions())
	if err != nil {
		t.Fatal(err)
	}
	block := first.block
	if block == nil || !mod.Memory().WriteByte(0, 44) {
		t.Fatal("no startup block")
	}
	if _, ok := mod.Memory().Grow(64 - 43); !ok || !mod.Memory().WriteByte(startupBytes-1, 233) {
		t.Fatal("growth failed")
	}
	if err := mod.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(h.buffers) != 0 {
		t.Fatal("storage reused before return")
	}
	first.release()
	first.release()
	if len(h.buffers) != 1 || bytes.Count(block[:], []byte{0}) != startupBytes {
		t.Fatal("incomplete clearing or double return")
	}

	// A second lease receives the same capacity, with a fresh length and
	// entirely zero memory. Growth beyond it must use private storage.
	next := invocationMemory{cache: h.buffers}
	mem := next.Allocate(43*page, memoryPages*page)
	if next.block != block || len(mem.Reallocate(43*page)) != 43*page {
		t.Fatal("no reuse or wrong visible length")
	}
	data := mem.Reallocate(startupBytes)
	if bytes.Count(data, []byte{0}) != startupBytes {
		t.Fatal("stale memory")
	}
	data[0] = 21
	big := mem.Reallocate(startupBytes + page)
	if &big[0] == &block[0] || big[0] != 21 || big[startupBytes] != 0 {
		t.Fatal("incorrect growth")
	}
	mem.Free()
	next.release()
	if len(h.buffers) != 1 || block[0] != 0 {
		t.Fatal("returned a grown allocation")
	}
	for _, bounds := range [][2]uint64{{0, 32 * page}, {1 * page, 128 * page}, {43 * page, 48 * page}, {65 * page, 128 * page}} {
		small := invocationMemory{cache: h.buffers}
		m := small.Allocate(bounds[0], bounds[1])
		if small.block != nil || m.Reallocate(bounds[0]) == nil || m.Reallocate(bounds[1]+1) != nil {
			t.Fatal("unsupported capacity", bounds)
		}
		m.Free()
		small.release()
	}
	<-p.Retire()
	if len(h.buffers) != 0 {
		t.Fatal("retained memory without any program")
	}
}

func TestProcessorV1BackingConcurrency(t *testing.T) {
	h := NewHost()
	// Occupy all slots together, then interleave allocation and release.
	for round := range 4 {
		var ready, done sync.WaitGroup
		ready.Add(maxRunning)
		for i := range maxRunning {
			done.Go(func() {
				lease := invocationMemory{cache: h.buffers}
				mem := lease.Allocate(startupBytes, 2*startupBytes)
				data := mem.Reallocate(startupBytes)
				if bytes.Count(data, []byte{0}) != len(data) {
					t.Error("other invocation visible")
				}
				data[0] = byte(i + 1)
				data[len(data)-1] = byte(round + 1)
				ready.Done()
				ready.Wait()
				if data[0] != byte(i+1) || data[len(data)-1] != byte(round+1) {
					t.Error("aliased active memory")
				}
				mem.Free()
				lease.release()
			})
		}
		done.Wait()
		if len(h.buffers) != maxRunning || cap(h.buffers) != maxRunning {
			t.Fatal("unbounded or lost startup storage")
		}
	}
	h.buffers.drain()
	if len(h.buffers) != 0 {
		t.Fatal("drain incomplete")
	}
}
