//go:build fons_wasm

package wasm

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"fons.dev/fons/internal/fault"
	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
)

// Assemble a valid command independently of the Go runtime's initial memory,
// import set and section layout. All its functions have signature () -> ().
func commandModule(pages int, imp []byte, start bool) []byte {
	b := []byte("\x00asm\x01\x00\x00\x00")
	section := func(id byte, data []byte) {
		b = binary.AppendUvarint(append(b, id), uint64(len(data)))
		b = append(b, data...)
	}
	section(1, []byte{1, 0x60, 0, 0})
	var fn byte
	if imp != nil {
		section(2, append([]byte{1}, imp...))
		if imp[len(imp)-2] == 0 && imp[len(imp)-1] == 0 {
			fn = 1 // an imported function occupies index zero
		}
	}
	section(3, []byte{1, 0})
	section(5, binary.AppendUvarint([]byte{1, 0}, uint64(pages)))
	section(7, []byte("\x02\x06_start\x00"+string([]byte{fn})+"\x06memory\x02\x00"))
	if start {
		section(8, []byte{fn})
	}
	section(10, []byte{1, 2, 0, 0x0b})
	return b
}

func memoryModule(t *testing.T, pages int) api.Module {
	t.Helper()
	p, err := NewHost().Compile(t.Context(), commandModule(pages, nil, false))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { <-p.Retire() })
	mod, err := p.rt.InstantiateModule(instanceContext(t.Context()), p.code, wazero.NewModuleConfig().WithName("").WithStartFunctions())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mod.Close(context.Background()) })
	return mod
}

func TestProcessorV1ModuleBoundaries(t *testing.T) {
	for _, pages := range []int{memoryPages - 1, memoryPages} {
		t.Run(fmt.Sprintf("memory-%d", pages), func(t *testing.T) {
			mem := memoryModule(t, pages).Memory()
			if mem.Size() != uint32(pages)*65536 {
				t.Fatal("unexpected initial memory")
			}
			if _, ok := mem.Grow(1); ok != (pages < memoryPages) {
				t.Fatal("unexpected growth at page boundary")
			}
			if _, ok := mem.Grow(1); ok || mem.Size() != memoryPages*65536 {
				t.Fatal("grew past memory ceiling")
			}
		})
	}
	host := NewHost()
	if p, err := host.Compile(t.Context(), commandModule(memoryPages+1, nil, false)); p != nil || fault.Public(err).Code != "UNSUPPORTED_VERSION" {
		t.Fatalf("exceeded initial memory: %v", err)
	}
	function := func(module, name string) []byte {
		data := append([]byte{byte(len(module))}, module...)
		data = append(append(data, byte(len(name))), name...)
		return commandModule(1, append(data, 0, 0), false)
	}
	rt := wazero.NewRuntime(t.Context())
	defer rt.Close(t.Context())
	for name, code := range map[string][]byte{
		"implicit start":  commandModule(1, nil, true),
		"imported global": commandModule(1, []byte("\x01x\x01y\x03\x7f\x00"), false),
		"imported table":  commandModule(1, []byte("\x01x\x01y\x01\x70\x00\x01"), false),
		"wrong signature": function(queryModule, "query_open"),
		"wrong module":    function("fons_query_v2", "query_open"),
		"write":           function(queryModule, "write"),
		"file":            function("wasi_snapshot_preview1", "path_open"),
		"network":         function("wasi_snapshot_preview1", "sock_accept"),
	} {
		t.Run(name, func(t *testing.T) {
			// A syntax error in the fixture must never satisfy the policy test.
			compiled, err := rt.CompileModule(t.Context(), code)
			if err != nil {
				t.Fatal(err)
			}
			defer compiled.Close(t.Context())
			if p, err := host.Compile(t.Context(), code); p != nil || fault.Public(err).Code != "UNSUPPORTED_VERSION" || len(host.programs) != 0 {
				t.Fatalf("expected rejection and no retained program: %v", err)
			}
		})
	}
}

func TestProcessorV1FreshMemory(t *testing.T) {
	const page = 65536
	ctx := t.Context()
	host := NewHost()
	p, err := host.Compile(ctx, commandModule(43, nil, false))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Retire()
	instantiate := func() api.Module {
		t.Helper()
		m, err := p.rt.InstantiateModule(instanceContext(ctx), p.code, wazero.NewModuleConfig().WithName("").WithStartFunctions())
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	for range 2 {
		mod := instantiate()
		mem := mod.Memory()
		if mem.Size() != 43*page || mem.WriteByte(43*page, 1) {
			t.Fatal("reserved memory became visible")
		}
		var last uint32
		for _, pages := range []uint32{43, 52, 64, 65, memoryPages} {
			if add := pages - mem.Size()/page; add > 0 {
				if _, ok := mem.Grow(add); !ok {
					t.Fatal("growth refused", pages)
				}
			}
			if last != 0 {
				if b, ok := mem.ReadByte(last - 1); !ok || b != 123 {
					t.Fatal("guest data lost during growth")
				}
			}
			data, ok := mem.Read(last, pages*page-last)
			if !ok || bytes.Count(data, []byte{0}) != len(data) || !mem.WriteByte(pages*page-1, 123) {
				t.Fatal("dirty or inaccessible new memory", pages)
			}
			last = pages * page
		}
		if _, ok := mem.Grow(1); ok {
			t.Fatal("exceeded module ceiling")
		}
		if err := mod.Close(ctx); err != nil {
			t.Fatal(err)
		}
	}
	// Also check lower maxima, zero-page modules and growth after free.
	for _, n := range []uint64{0, 1, 43, 52, 64, 65, memoryPages} {
		m := newLinearMemory(n*page, n*page)
		b := m.Reallocate(n * page)
		if b == nil || uint64(len(b)) != n*page || uint64(cap(b)) > n*page || m.Reallocate((n+1)*page) != nil {
			t.Fatalf("module maximum of %d pages lost", n)
		}
		m.Free()
		if m.Reallocate(page) != nil {
			t.Fatal("growth after free")
		}
	}
}

func TestProcessorV1QueryTransport(t *testing.T) {
	mod := memoryModule(t, 2)
	const document = `{"query":"test","version":"1.0.0","input":null}`
	session := func(value string, err error) (context.Context, *querySession) {
		s := &querySession{handles: map[int32][]byte{}, query: func(_ context.Context, _, _ string, _ json.RawMessage) (json.RawMessage, error) {
			return json.RawMessage(value), err
		}}
		return context.WithValue(t.Context(), sessionKey{}, s), s
	}
	open := func(ctx context.Context, data string) int32 {
		if !mod.Memory().Write(0, []byte(data)) {
			t.Fatal("invalid test input")
		}
		return openQuery(ctx, mod, 0, uint32(len(data)))
	}
	t.Run("request bytes", func(t *testing.T) {
		for _, delta := range []int{-1, 0, 1} {
			ctx, s := session("null", nil)
			h := open(ctx, document+strings.Repeat(" ", maxRequest-len(document)+delta))
			if (delta <= 0 && h <= 0) || (delta > 0 && (h != -1 || s.failed == nil || len(s.handles) != 0)) {
				t.Fatalf("request %+d returned %d", delta, h)
			}
		}
	})
	t.Run("cumulative response bytes", func(t *testing.T) {
		for _, delta := range []int{-1, 0, 1} {
			// Closing a small first response cannot refund the byte budget.
			const envelope = `{"ok":true,"value":""}`
			ctx, s := session(`""`, nil)
			if closeQuery(ctx, open(ctx, document)) != 0 || s.total != len(envelope) {
				t.Fatal("first response unaccounted")
			}
			s.query = func(context.Context, string, string, json.RawMessage) (json.RawMessage, error) {
				return json.RawMessage(`"` + strings.Repeat("x", maxQueryBytes-2*len(envelope)+delta) + `"`), nil
			}
			h := open(ctx, document)
			if delta <= 0 && (h <= 0 || s.total != maxQueryBytes+delta) || delta > 0 && (h != -4 || len(s.handles) != 0 || s.failed == nil) {
				t.Fatalf("response %+d returned %d, total %d", delta, h, s.total)
			}
		}
	})
	t.Run("copy, isolation and cancellation", func(t *testing.T) {
		ctx, s := session(`"abc"`, nil)
		h := open(ctx, document)
		n := uint32(queryLen(ctx, h))
		if h <= 0 || n != uint32(len(s.handles[h])) {
			t.Fatal("response missing")
		}
		end := mod.Memory().Size() - n
		check, _ := mod.Memory().Read(end, n)
		if readQuery(ctx, mod, h, end, n-1) != -2 || readQuery(ctx, mod, h, end, n+1) != -1 ||
			readQuery(ctx, mod, h, ^uint32(0)-1, n) != -1 || !bytes.Equal(check, make([]byte, n)) {
			t.Fatal("partial or out-of-range copy")
		}
		other, _ := session("null", nil)
		if queryLen(other, h) != -3 || readQuery(other, mod, h, 0, n) != -3 || closeQuery(other, h) != -3 {
			t.Fatal("cross-instance access")
		}
		canceled, cancel := context.WithCancel(ctx)
		cancel()
		if open(canceled, document) != -5 || queryLen(canceled, h) != -5 || readQuery(canceled, mod, h, 0, n) != -5 || closeQuery(canceled, h) != -5 {
			t.Fatal("cancellation not observed")
		}
		if readQuery(ctx, mod, h, end, n) != int32(n) || !bytes.Equal(check, s.handles[h]) || closeQuery(ctx, h) != 0 || closeQuery(ctx, h) != -3 {
			t.Fatal("copy/close failed")
		}
		if next := open(ctx, document); next <= h {
			t.Fatal("reused handle")
		}
	})
	t.Run("invalid attempts consume quota", func(t *testing.T) {
		ctx, s := session("null", nil)
		if openQuery(ctx, mod, ^uint32(0)-1, 4) != -1 {
			t.Fatal("wrapped pointer")
		}
		for _, bad := range []string{"", "{}{}", strings.Replace(document, "1.0.0", "01.0.0", 1),
			strings.Replace(document, "test", "TEST", 1), `{"query":"test","version":"1.0.0"}`,
			`{"QUERY":"test","version":"1.0.0","input":null}`, `{"query":"test","version":"1.0.0","input":{},"sql":"x"}`} {
			if open(ctx, bad) != -1 {
				t.Fatalf("accepted %q", bad)
			}
		}
		if s.calls != maxQueries || open(ctx, document) != -4 || len(s.handles) != 0 || fault.Public(s.failed).Reason != "plugin.protocol-invalid" {
			t.Fatal("malformed requests bypassed budget or masked first failure")
		}
	})
	t.Run("business and host failures", func(t *testing.T) {
		for _, code := range []string{"NOT_FOUND", "FORBIDDEN", "CONFLICT"} {
			ctx, s := session("null", fault.New(code, "private-reason"))
			h := open(ctx, document)
			expected := fmt.Sprintf(`{"ok":false,"error":{"code":%q,"message":%q}}`, code, fault.New(code, "").Message)
			if h <= 0 || !sameJSON(s.handles[h], []byte(expected)) || fault.Public(s.failed).Code != code || strings.Contains(fault.Public(s.failed).Reason, "private") {
				t.Fatalf("unsafe %s error: %s", code, s.handles[h])
			}
		}
		ctx, s := session("null", fault.New("STALE_PLAN", "query.stale"))
		if open(ctx, document) != -6 || len(s.handles) != 0 || fault.Public(s.failed).Code != "STALE_PLAN" {
			t.Fatal("host failure created a result")
		}
		for _, bad := range []string{`null,"extra":true`, `{"a":1,"a":2}`, strings.Repeat("[", 64) + "0" + strings.Repeat("]", 64)} {
			ctx, s := session(bad, nil)
			if open(ctx, document) != -6 || s.failed == nil || len(s.handles) != 0 {
				t.Fatal("unsafe query response")
			}
		}
	})
}
