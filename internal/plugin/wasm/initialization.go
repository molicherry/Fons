//go:build fons_wasm

package wasm

import (
	"context"
	"encoding/binary"
	"runtime"

	"github.com/tetratelabs/wazero"
)

// The Go linker omits runs of zeroes, producing tens of thousands of
// active data segments. Avoid evaluating every offset for each fresh guest.
// The original release and the bytes used for its pin never change.
func compilationInput(ctx context.Context, data []byte) []byte {
	start, body, end := dataSection(data)
	if start == 0 {
		return data
	}
	count, n := binary.Uvarint(data[body:end])
	if n <= 0 || count < 1024 {
		return data
	}

	initial := validatedMemorySize(ctx, data)
	// Large Go modules leave tens of MiB of interpreter code unreachable.
	// Reclaim it before starting the execution compiler. This runs only
	// during preparation of large, segmented releases, never per call.
	if len(data) >= 1<<20 {
		runtime.GC()
	}
	keep := len(data) - (end - start)
	// Skip sparse images and reserve at most 16 bytes for the new header.
	limit := min(initial, 2*(end-body), MaxModuleBytes-keep-16)
	if limit <= 0 {
		return data
	}
	image := initialBytes(data[body+n:end], count, limit)
	if len(image) == 0 {
		return data
	}
	// One active segment at byte zero. Copy every other section verbatim.
	header := binary.AppendUvarint([]byte{1, 0, 0x41, 0, 0x0b}, uint64(len(image)))
	result := make([]byte, 0, keep+16+len(image))
	result = append(result, data[:start]...)
	result = binary.AppendUvarint(append(result, 11), uint64(len(header)+len(image)))
	result = append(result, header...)
	result = append(result, image...)
	return append(result, data[end:]...)
}

// Validate the exact original with the same features and memory limit.
// No guest runs. The execution compiler independently validates the result.
// Return only the size so no interpreter state survives into compilation.
func validatedMemorySize(ctx context.Context, data []byte) int {
	check := wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfigInterpreter().WithMemoryLimitPages(memoryPages))
	defer check.Close(context.Background())
	original, err := check.CompileModule(ctx, data)
	if err != nil || !compatible(original, data) || ctx.Err() != nil {
		return 0
	}
	// compatible excludes imported memory. Threads and shared memory are
	// disabled. Every instance starts with private, zero-filled memory.
	return int(original.ExportedMemories()["memory"].Min()) * 65536
}

// memory.init and data.drop require a data-count section. Without it a
// validated module cannot observe data indices. Never rewrite indexed data.
func dataSection(data []byte) (start, body, end int) {
	for pos := 8; pos < len(data); {
		size, n := binary.Uvarint(data[pos+1:])
		if n <= 0 || n > 5 || size > uint64(len(data)-pos-1-n) {
			return 0, 0, 0
		}
		next := pos + 1 + n + int(size)
		switch data[pos] {
		case 12: // data count
			return 0, 0, 0
		case 11: // data
			if start != 0 {
				return 0, 0, 0
			}
			start, body, end = pos, pos+1+n, next
		}
		pos = next
	}
	return
}

func initialBytes(segments []byte, count uint64, limit int) []byte {
	image := make([]byte, limit)
	used := 0
	for ; count > 0; count-- {
		// Active, implicit memory 0, nonnegative i32.const ... end.
		if len(segments) < 4 || segments[0] != 0 || segments[1] != 0x41 {
			return nil
		}
		offset, k := binary.Uvarint(segments[2:])
		if k <= 0 || len(segments) <= 2+k || segments[1+k]&0x40 != 0 || segments[2+k] != 0x0b || offset > uint64(limit) {
			return nil
		}
		segments = segments[3+k:]
		size, k := binary.Uvarint(segments)
		if k <= 0 || size > uint64(len(segments)-k) || size > uint64(limit)-offset {
			return nil
		}
		segments = segments[k:]
		// Preserve order, including later writes overlapping earlier ones.
		copy(image[offset:], segments[:size])
		used = max(used, int(offset+size))
		segments = segments[size:]
	}
	if len(segments) != 0 {
		return nil
	}
	return image[:used]
}
