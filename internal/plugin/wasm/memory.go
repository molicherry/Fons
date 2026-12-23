//go:build fons_wasm

package wasm

import (
	"context"

	"github.com/tetratelabs/wazero/experimental"
)

// The Go 1.26 command grows from 43 to 52 pages during startup. Reserve
// capacity for that growth without exposing a larger initial memory. Only
// the active call owns these bytes. Nothing survives in a Host buffer pool.
const startupBytes = 4 << 20

type linearMemory struct {
	data []byte
	max  uint64
}

func instanceContext(ctx context.Context) context.Context {
	return experimental.WithMemoryAllocator(ctx, experimental.MemoryAllocatorFunc(newLinearMemory))
}

func newLinearMemory(capacity, maximum uint64) experimental.LinearMemory {
	// Keep small modules small, and respect any lower per-module maximum.
	if capacity >= startupBytes/2 && capacity < startupBytes {
		capacity = startupBytes
	}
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
