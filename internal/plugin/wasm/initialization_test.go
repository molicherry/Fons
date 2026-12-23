//go:build fons_wasm

package wasm

import (
	"bytes"
	"context"
	"encoding/binary"
	"testing"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
)

// Instantiate the original independently, without the allocator or compiler
// optimization. Compare all linear memory before running any guest function.
func checkInitialMemory(t *testing.T, raw []byte, actual api.Module) {
	t.Helper()
	ctx := t.Context()
	rt := wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfigInterpreter().WithMemoryLimitPages(memoryPages))
	defer rt.Close(context.Background())
	if _, err := wasi_snapshot_preview1.Instantiate(ctx, rt); err != nil {
		t.Fatal(err)
	}
	if err := installQueries(ctx, rt); err != nil {
		t.Fatal(err)
	}
	ref, err := rt.InstantiateWithConfig(ctx, raw, wazero.NewModuleConfig().WithName("").WithStartFunctions())
	if err != nil {
		t.Fatal(err)
	}
	contents := func(m api.Module) []byte {
		b, ok := m.Memory().Read(0, m.Memory().Size())
		if !ok {
			t.Fatal("inaccessible memory")
		}
		return b
	}
	got, want := contents(actual), contents(ref)
	if !bytes.Equal(got, want) {
		t.Fatal("changed initial memory")
	}
	_, body, end := dataSection(raw)
	segments, _ := binary.Uvarint(raw[body:end])
	t.Logf("F2A_MEMORY segments=%d initial_bytes=%d sha256=%s", segments, len(got), hashBytes(got))
}

func TestProcessorV1Initializers(t *testing.T) {
	const count = 1024
	ctx := t.Context()
	section := func(data []byte, id byte, content []byte) []byte {
		data = binary.AppendUvarint(append(data, id), uint64(len(content)))
		return append(data, content...)
	}
	base := commandModule(1, nil, false)
	prefix := binary.AppendUvarint(nil, count)
	segment := []byte{0, 0x41, 32, 0x0b, 2, 'a', 'b'}
	makeInput := func(base, last []byte) []byte {
		body := append(bytes.Clone(prefix), bytes.Repeat(segment, count-1)...)
		return section(bytes.Clone(base), 11, append(body, last...))
	}
	// Unordered, overlapping writes and a trailing custom section.
	last := []byte{0, 0x41, 31, 0x0b, 2, 'x', 'y'}
	raw := section(makeInput(base, last), 0, []byte{1, 'x', 11, 12})
	before := bytes.Clone(raw)
	image := compilationInput(ctx, raw)
	if bytes.Equal(raw, image) || !bytes.Equal(raw, before) || len(image) >= len(raw) {
		t.Fatal("expected a separate single initializer")
	}
	start, body, end := dataSection(image)
	if !bytes.Equal(image[:start], base) || image[body] != 1 || !bytes.Equal(image[end:], raw[len(raw)-6:]) {
		t.Fatal("changed unrelated section")
	}
	host := NewHost()
	p, err := host.Compile(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Retire()
	for range 2 {
		mod, err := p.rt.InstantiateModule(instanceContext(ctx), p.code, wazero.NewModuleConfig().WithName("").WithStartFunctions())
		if err != nil {
			t.Fatal(err)
		}
		checkInitialMemory(t, raw, mod)
		got, ok := mod.Memory().Read(30, 5)
		if !ok || string(got) != "\x00xyb\x00" || !mod.Memory().WriteByte(32, 0xff) {
			t.Fatal("order, overlap or instance isolation")
		}
		if err := mod.Close(ctx); err != nil {
			t.Fatal(err)
		}
	}
	// The optional data-count section precedes the six-byte code section.
	indexed := section(bytes.Clone(base[:len(base)-6]), 12, prefix)
	indexed = append(indexed, base[len(base)-6:]...)
	for name, data := range map[string][]byte{
		"small":           section(bytes.Clone(base), 11, append([]byte{1}, segment...)),
		"indexed":         makeInput(indexed, last),
		"passive":         makeInput(base, []byte{1, 1, 'p'}),
		"negative":        makeInput(base, []byte{0, 0x41, 0x7f, 0x0b, 1, 'v'}),
		"past memory":     makeInput(base, []byte{0, 0x41, 0x80, 0x80, 4, 0x0b, 1, 'v'}),
		"sparse":          makeInput(base, []byte{0, 0x41, 0x80, 0x80, 2, 0x0b, 1, 'v'}),
		"truncated":       raw[:len(raw)-7],
		"length overflow": append(bytes.Clone(raw), 11, 0xff, 0xff, 0xff, 0xff, 0x7f),
		"bad expression":  makeInput(base, []byte{0, 0x42, 0, 0x0b, 1, 'v'}),
		"implicit start":  makeInput(commandModule(1, nil, true), last),
		"second data":     section(bytes.Clone(raw), 11, []byte{0}),
	} {
		t.Run(name, func(t *testing.T) {
			if !bytes.Equal(data, compilationInput(ctx, data)) {
				t.Fatal("unexpected transformation")
			}
		})
	}
	if !bytes.Equal(before, raw) {
		t.Fatal("modified release bytes")
	}
}
