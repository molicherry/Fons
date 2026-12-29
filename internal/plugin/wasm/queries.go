//go:build fons_wasm

package wasm

import (
	"context"
	"encoding/json"
	"math"
	"sync/atomic"

	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/jsonwire"
	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
)

const (
	maxQueries    = 8
	maxHandles    = 4
	maxRequest    = 4096
	maxQueryBytes = 64 << 10
)

type Query func(context.Context, string, string, json.RawMessage) (json.RawMessage, error)

type sessionKey struct{}
type querySession struct {
	query        Query
	handles      map[int32][]byte
	calls, total int
	failed       error
}

// Keep positive handles unique even between simultaneous instances. Exhaustion
// fails closed instead of making a stale handle valid again.
var nextHandle atomic.Int64

func installQueries(ctx context.Context, rt wazero.Runtime) error {
	_, err := rt.NewHostModuleBuilder(queryModule).
		NewFunctionBuilder().WithFunc(openQuery).Export("query_open").
		NewFunctionBuilder().WithFunc(queryLen).Export("query_len").
		NewFunctionBuilder().WithFunc(readQuery).Export("query_read").
		NewFunctionBuilder().WithFunc(closeQuery).Export("query_close").
		Instantiate(ctx)
	return err
}

func (s *querySession) fail(err error, code int32) int32 {
	if s.failed == nil {
		s.failed = err
	}
	return code
}

func openQuery(ctx context.Context, mod api.Module, ptr, size uint32) int32 {
	s := ctx.Value(sessionKey{}).(*querySession)
	if ctx.Err() != nil {
		return -5
	}
	s.calls++
	if s.calls > maxQueries || len(s.handles) >= maxHandles {
		return s.fail(exhausted(), -4)
	}
	mem := mod.Memory()
	if size == 0 || size > maxRequest || mem == nil || uint64(ptr)+uint64(size) > uint64(mem.Size()) {
		return s.fail(invalid(), -1)
	}
	buf, ok := mem.Read(ptr, size)
	if !ok {
		return s.fail(invalid(), -1)
	}
	var req struct {
		ID      string          `json:"query"`
		Version string          `json:"version"`
		Input   json.RawMessage `json:"input"`
	}
	if jsonwire.StrictDecode(append([]byte(nil), buf...), &req) != nil || !ValidID(req.ID) || !ValidVersion(req.Version) || req.Input == nil {
		return s.fail(invalid(), -1)
	}
	var value json.RawMessage
	var err error
	if s.query == nil {
		err = fault.New("FORBIDDEN", "plugin.query-denied")
	} else {
		value, err = s.query(ctx, req.ID, req.Version, req.Input)
	}
	if ctx.Err() != nil {
		return -5
	}
	var response []byte
	if err != nil {
		// A denial is a JSON result for the guest, and poisons the whole write
		// even if that guest ignores it and prints a valid success response.
		public := fault.Public(err)
		switch public.Code {
		case "CONFLICT", "NOT_FOUND":
			public = fault.New(public.Code, "plugin.query-failed")
		case "STALE_PLAN", "OWNERSHIP_LOST", "NOT_READY", "RESOURCE_EXHAUSTED", "INTERNAL":
			return s.fail(err, -6)
		default:
			public = fault.New("FORBIDDEN", "plugin.query-denied")
		}
		s.fail(public, -6)
		response, _ = json.Marshal(map[string]any{"ok": false, "error": map[string]string{"code": public.Code, "message": public.Message}})
	} else {
		if len(value) > maxQueryBytes {
			return s.fail(exhausted(), -4)
		}
		// First require a single value. Then check depth and the strict JSON
		// profile on the actual envelope, including its outer object.
		if !json.Valid(value) {
			return s.fail(invalid(), -6)
		}
		response = append(append([]byte(`{"ok":true,"value":`), value...), '}')
		if jsonwire.Validate(response) != nil {
			return s.fail(invalid(), -6)
		}
	}
	if len(response) > maxQueryBytes-s.total {
		return s.fail(exhausted(), -4)
	}
	h := nextHandle.Add(1)
	if h <= 0 || h > math.MaxInt32 {
		return s.fail(exhausted(), -4)
	}
	s.total += len(response)
	s.handles[int32(h)] = response
	return int32(h)
}

func queryLen(ctx context.Context, h int32) int32 {
	if ctx.Err() != nil {
		return -5
	}
	data, ok := ctx.Value(sessionKey{}).(*querySession).handles[h]
	if !ok {
		return -3
	}
	return int32(len(data))
}
func readQuery(ctx context.Context, mod api.Module, h int32, ptr, capacity uint32) int32 {
	if ctx.Err() != nil {
		return -5
	}
	data, ok := ctx.Value(sessionKey{}).(*querySession).handles[h]
	if !ok {
		return -3
	}
	if uint32(len(data)) > capacity {
		return -2
	}
	mem := mod.Memory()
	if mem == nil || uint64(ptr)+uint64(capacity) > uint64(mem.Size()) || !mem.Write(ptr, data) {
		return -1
	}
	return int32(len(data))
}
func closeQuery(ctx context.Context, h int32) int32 {
	if ctx.Err() != nil {
		return -5
	}
	s := ctx.Value(sessionKey{}).(*querySession)
	if _, ok := s.handles[h]; !ok {
		return -3
	}
	delete(s.handles, h)
	return 0
}
