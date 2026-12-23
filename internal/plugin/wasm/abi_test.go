//go:build fons_wasm

package wasm

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/jsonwire"
	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
)

// Changes to the published ABI require a separately versioned baseline.
const profileSHA256 = "7ad2b0be8e92a8bf98895289918fe09851ecb22378817ffd36701f34322a9567"

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("../../..", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}
func hashBytes(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }

func TestProcessorV1ContractLock(t *testing.T) {
	var spec struct {
		ABI       string
		Imports   map[string]map[string]struct{ Params, Results []string }
		Limits    map[string]int
		Transport map[string]int32
		SHA256    map[string]string
	}
	data := fixture(t, "docs/contracts/processor-v1.abi.json")
	if hashBytes(data) != profileSHA256 || json.Unmarshal(data, &spec) != nil || spec.ABI != ABI {
		t.Fatal("processor/v1 baseline drift")
	}
	for path, hash := range spec.SHA256 {
		if hashBytes(fixture(t, path)) != hash {
			t.Fatalf("changed ABI input %s", path)
		}
	}
	if len(spec.Imports) != len(allowedImports) {
		t.Fatal("module count changed")
	}
	names := func(types []api.ValueType) []string {
		var result []string
		for _, v := range types {
			result = append(result, api.ValueTypeName(v))
		}
		return result
	}
	for module, list := range spec.Imports {
		if len(list) != len(allowedImports[module]) {
			t.Fatalf("import count for %s", module)
		}
		for name, def := range list {
			actual, ok := allowedImports[module][name]
			if !ok || !slices.Equal(names(actual.params), def.Params) || !slices.Equal(names(actual.results), def.Results) {
				t.Fatalf("changed %s.%s", module, name)
			}
		}
	}
	limits := map[string]int{"memory_pages": memoryPages, "module_bytes": MaxModuleBytes, "input_bytes": maxIO, "output_bytes": maxIO,
		"stderr_bytes": maxLog, "json_depth": 64, "query_count": maxQueries, "query_request_bytes": maxRequest, "open_query_handles": maxHandles, "query_response_bytes": maxQueryBytes}
	if !maps.Equal(spec.Limits, limits) {
		t.Fatalf("changed limits: %+v", limits)
	}
	var budget struct{ Limits map[string]int }
	if json.Unmarshal(fixture(t, "tests/f2a/budgets.json"), &budget) != nil {
		t.Fatal("invalid processor budget")
	}
	for name, v := range limits {
		if name == "json_depth" {
			continue
		}
		if name == "memory_pages" {
			name = "memory_pages_per_instance"
		}
		if budget.Limits[name] != v {
			t.Fatalf("budget diverged for %s", name)
		}
	}
	if !maps.Equal(spec.Transport, map[string]int32{"invalid_request_or_memory": -1, "short_buffer": -2, "invalid_handle": -3, "quota": -4, "canceled": -5, "host_failure": -6}) {
		t.Fatal("changed transport errors")
	}
}

func sameJSON(a, b json.RawMessage) bool {
	x, e := jsonwire.Canonical(a)
	y, f := jsonwire.Canonical(b)
	return e == nil && f == nil && bytes.Equal(x, y)
}

func TestProcessorV1IndependentGuest(t *testing.T) {
	var examples struct {
		Cases []struct {
			Name                                           string
			Request, QueryRequest, QueryResponse, Response json.RawMessage
		}
		Invalid []struct {
			Direction string
			Document  json.RawMessage
		}
	}
	if err := json.Unmarshal(fixture(t, "docs/contracts/examples/processor-v1.vectors.json"), &examples); err != nil {
		t.Fatal(err)
	}
	code := buildGuestAt(t, "../../../examples/processors/compat", "-s -w")
	host := NewHost()
	started := time.Now()
	program, err := host.Compile(t.Context(), code)
	if err != nil {
		t.Fatal(err)
	}
	defer program.Retire()
	compiled := time.Since(started)
	// Measure a fresh instance separately from the complete invocation.
	// No _start or query is run in this first, discarded instance.
	started = time.Now()
	instance, err := program.rt.InstantiateModule(instanceContext(t.Context()), program.code, wazero.NewModuleConfig().WithName("").WithStartFunctions())
	if err != nil {
		t.Fatal(err)
	}
	instantiated := time.Since(started)
	checkInitialMemory(t, code, instance)
	compiledInput := compilationInput(t.Context(), code)
	_, body, end := dataSection(compiledInput)
	if body == 0 || body >= end || compiledInput[body] != 1 {
		t.Fatal("the independent guest no longer exercises a single static initializer")
	}
	if err := instance.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Logf("F2A_ABI guest_sha256=%s compile_us=%d instantiate_us=%d", hashBytes(code), compiled.Microseconds(), instantiated.Microseconds())
	for _, v := range examples.Cases {
		t.Run(v.Name, func(t *testing.T) {
			var req Request
			if err := jsonwire.StrictDecode(v.Request, &req); err != nil {
				t.Fatal(err)
			}
			if encoded, err := encodeRequest(req); err != nil || !sameJSON(encoded, v.Request) {
				t.Fatalf("request mismatch: %v", err)
			}
			if req.Provider.Release != "sha256:"+hashBytes(code) {
				t.Fatal("compatibility guest changed")
			}
			calls := 0
			r, err := program.Invoke(t.Context(), req, allow, func(_ context.Context, id, version string, input json.RawMessage) (json.RawMessage, error) {
				calls++
				query, _ := json.Marshal(map[string]any{"query": id, "version": version, "input": input})
				if !sameJSON(query, v.QueryRequest) {
					t.Errorf("query differs: %s", query)
				}
				var out struct {
					OK    bool
					Value json.RawMessage
				}
				if json.Unmarshal(v.QueryResponse, &out) != nil || !out.OK {
					t.Fatal("invalid response fixture")
				}
				return out.Value, nil
			})
			if v.Name == "overflow" {
				if calls != 0 || fault.Public(err).Reason != "plugin.rejected" || r.OK {
					t.Fatalf("binary limit: %v", err)
				}
				return
			}
			if err != nil || !r.OK || calls != 1 {
				t.Fatalf("calls=%d err=%v", calls, err)
			}
			got, _ := json.Marshal(r)
			if !sameJSON(got, v.Response) {
				t.Fatalf("response differs: %s", got)
			}
		})
	}
	for _, v := range examples.Invalid {
		switch v.Direction {
		case "response":
			if _, e := decodeResponse(v.Document, "probe-empty"); e == nil {
				t.Fatalf("accepted %s", v.Document)
			}
		case "request":
			var r Request
			if jsonwire.StrictDecode(v.Document, &r) == nil {
				if data, e := encodeRequest(r); e == nil && sameJSON(v.Document, data) {
					t.Fatalf("emittable negative request %s", v.Document)
				}
			}
		}
	}
}

func TestProcessorV1InvalidRequestNeverAdmitted(t *testing.T) {
	p := &Program{}
	for name, edit := range map[string]func(*Request){
		"bad ID":           func(r *Request) { r.Provider.ID = "Not.a.plugin" },
		"bad pin":          func(r *Request) { r.Provider.Release = "1.0.0" },
		"control byte":     func(r *Request) { r.Provider.Generation = "foo\x7f" },
		"invalid UTF-8":    func(r *Request) { r.InvocationID = string([]byte{255}) },
		"long invocation":  func(r *Request) { r.InvocationID = strings.Repeat("a", 129) },
		"bad version":      func(r *Request) { r.Contract.Version = "01.3.0" },
		"zero revision":    func(r *Request) { r.ConfigRevision = 0 },
		"missing snapshot": func(r *Request) { r.Snapshot = nil },
		"duplicate":        func(r *Request) { r.Input = json.RawMessage(`{"a":1,"a":2}`) },
		"unsafe int":       func(r *Request) { r.Input = json.RawMessage(`9007199254740993`) },
		"null config":      func(r *Request) { r.Config = json.RawMessage("null") },
		"deep input":       func(r *Request) { r.Input = json.RawMessage(strings.Repeat("[", 64) + "0" + strings.Repeat("]", 64)) },
	} {
		t.Run(name, func(t *testing.T) {
			r := request()
			edit(&r)
			_, err := p.Invoke(t.Context(), r, func(context.Context) error { t.Fatal("admitted invalid request"); return nil }, nil)
			if fault.Public(err).Reason != "plugin.protocol-invalid" {
				t.Fatal(err)
			}
		})
	}
}
