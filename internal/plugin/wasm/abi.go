//go:build fons_wasm

package wasm

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"regexp"
	"unicode/utf8"

	"fons.dev/fons/internal/jsonwire"
	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
)

var (
	idPattern      = regexp.MustCompile(`^[a-z][a-z0-9]*([.-][a-z0-9]+)*$`)
	versionPattern = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)
	releasePattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
)

func ValidID(s string) bool      { return len(s) <= 128 && idPattern.MatchString(s) }
func ValidRelease(s string) bool { return releasePattern.MatchString(s) }
func ValidVersion(s string) bool { return len(s) <= 64 && versionPattern.MatchString(s) }

func opaque(s string) bool {
	if s == "" || len(s) > 128*utf8.UTFMax || !utf8.ValidString(s) || utf8.RuneCountInString(s) > 128 {
		return false
	}
	for _, r := range s {
		if r < 32 || r == 127 {
			return false
		}
	}
	return true
}

// Validate the exact envelope sent to stdin. Owner-defined values are
// validated separately by the extension point. Explicit JSON null and an
// omitted RawMessage must remain distinguishable.
func encodeRequest(req Request) ([]byte, error) {
	if req.ABI != ABI || !opaque(req.InvocationID) || !opaque(req.Provider.Generation) ||
		!ValidID(req.Provider.ID) || !ValidRelease(req.Provider.Release) ||
		!ValidID(req.Contract.ID) || !ValidVersion(req.Contract.Version) ||
		req.BindingRevision < 1 || req.ConfigRevision < 1 || len(req.Input) == 0 || len(req.Snapshot) == 0 {
		return nil, invalid()
	}
	if len(req.Input)+len(req.Snapshot)+len(req.Config) > maxIO {
		return nil, exhausted()
	}
	if !bytes.HasPrefix(bytes.TrimSpace(req.Config), []byte("{")) {
		return nil, invalid()
	}
	data, err := json.Marshal(req)
	if err != nil {
		return nil, invalid()
	}
	if len(data) > maxIO {
		return nil, exhausted()
	}
	if jsonwire.Validate(data) != nil {
		return nil, invalid()
	}
	return data, nil
}

const queryModule = "fons_query_v1"

type signature struct{ params, results []api.ValueType }

func returnsI32(n int) signature {
	return signature{bytes.Repeat([]byte{api.ValueTypeI32}, n), []api.ValueType{api.ValueTypeI32}}
}

// Mirrored verbatim by the machine contract and checked as an exact set.
// No wildcard linkage, including within wasi_snapshot_preview1.
var allowedImports = map[string]map[string]signature{
	wasi_snapshot_preview1.ModuleName: {
		"sched_yield":    returnsI32(0),
		"proc_exit":      {[]api.ValueType{api.ValueTypeI32}, nil},
		"clock_time_get": {[]api.ValueType{api.ValueTypeI32, api.ValueTypeI64, api.ValueTypeI32}, []api.ValueType{api.ValueTypeI32}},
		"args_get":       returnsI32(2), "args_sizes_get": returnsI32(2),
		"environ_get": returnsI32(2), "environ_sizes_get": returnsI32(2),
		"fd_write": returnsI32(4), "random_get": returnsI32(2), "poll_oneoff": returnsI32(4),
		"fd_close": returnsI32(1), "fd_read": returnsI32(4), "fd_fdstat_get": returnsI32(2),
		"fd_fdstat_set_flags": returnsI32(2), "fd_prestat_get": returnsI32(2), "fd_prestat_dir_name": returnsI32(3),
	},
	queryModule: {
		"query_open": returnsI32(2), "query_len": returnsI32(1), "query_read": returnsI32(3), "query_close": returnsI32(1),
	},
}

// wazero has already validated section syntax. Its CompiledModule API only
// exposes imported functions and memories. Check the complete import count
// to reject tables and globals too, and disallow an implicit start section
// that could execute before the explicitly invoked _start command.
func explicitEntry(data []byte, functions int) bool {
	if len(data) < 8 {
		return false
	}
	data = data[8:]
	for len(data) > 0 {
		id := data[0]
		length, n := binary.Uvarint(data[1:])
		if n <= 0 || length > uint64(len(data)-n-1) || id == 8 {
			return false
		}
		data = data[1+n:]
		if id == 2 {
			count, k := binary.Uvarint(data[:length])
			if k <= 0 || count != uint64(functions) {
				return false
			}
		}
		data = data[length:]
	}
	return true
}

func compatible(code wazero.CompiledModule, data []byte) bool {
	start := code.ExportedFunctions()["_start"]
	if start == nil || len(start.ParamTypes()) != 0 || len(start.ResultTypes()) != 0 ||
		len(code.ImportedMemories()) != 0 || code.ExportedMemories()["memory"] == nil {
		return false
	}
	functions := code.ImportedFunctions()
	if !explicitEntry(data, len(functions)) {
		return false
	}
	for _, fn := range functions {
		module, name, _ := fn.Import()
		s, ok := allowedImports[module][name]
		if !ok || !bytes.Equal(fn.ParamTypes(), s.params) || !bytes.Equal(fn.ResultTypes(), s.results) {
			return false
		}
	}
	return true
}
