//go:build fons_wasm

package wasm

import (
	"context"

	"github.com/tetratelabs/wazero/experimental"
)

// A Go/WASI command typically grows from 43 to 52 pages on startup.
// Only the tagged Host holds scratch space, bounded by execution slots.
const startupBytes = 4 << 20

type startupBlock [startupBytes]byte
type startupCache chan *startupBlock

func (c startupCache) drain() {
	for range cap(c) {
		select {
		case <-c:
		default:
			return
		}
	}
}

// One owner per invocation. Never hand storage to another call from Free:
// the guest can exit from a host import while its call is still unwinding.
type invocationMemory struct {
	cache startupCache
	block *startupBlock
}

func (m *invocationMemory) context(ctx context.Context) context.Context {
	return experimental.WithMemoryAllocator(ctx, m)
}

func (m *invocationMemory) Allocate(capacity, maximum uint64) experimental.LinearMemory {
	if m.block != nil || capacity < startupBytes/2 || capacity > startupBytes || maximum < startupBytes {
		return newLinearMemory(capacity, maximum)
	}
	select {
	case b := <-m.cache:
		m.block = b
	default:
	}
	if m.block == nil {
		m.block = new(startupBlock)
	}
	return &linearMemory{data: m.block[:0], max: maximum}
}

// Run after the module has closed and before the scheduler releases the
// slot. Clear the complete allocation, including any reserved capacity.
// A separate allocation made by memory.grow is never cached.
func (m *invocationMemory) release() {
	b := m.block
	if b == nil {
		return
	}
	m.block = nil
	clear(b[:])
	select {
	case m.cache <- b:
	default:
	}
}

type linearMemory struct {
	data []byte
	max  uint64
}

func newLinearMemory(capacity, maximum uint64) experimental.LinearMemory {
	return &linearMemory{data: make([]byte, 0, min(capacity, maximum)), max: maximum}
}

func (m *linearMemory) Reallocate(size uint64) []byte {
	if size > m.max || size < uint64(len(m.data)) {
		return nil
	}
	if size > uint64(cap(m.data)) {
		// WebAssembly memory only grows. Go zeroes every newly exposed byte.
		next := make([]byte, size, min(m.max, max(size, 2*uint64(cap(m.data)))))
		copy(next, m.data)
		m.data = next
	}
	m.data = m.data[:size]
	return m.data
}

func (m *linearMemory) Free() {
	m.data, m.max = nil, 0
}
