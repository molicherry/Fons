package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
)

// The query tests use real wazero linear memory. Guest build/import execution is
// tested separately by the processor experiment; no api.Module mocks hide its
// memory-bound behavior here.
func queryFixture(t *testing.T, grant *queryGrant) (context.Context, *queryServer, api.Module) {
	t.Helper()
	ctx := context.Background()
	if grant != nil {
		ctx = withQueryGrant(ctx, *grant)
	}
	rt := wazero.NewRuntime(ctx)
	t.Cleanup(func() { _ = rt.Close(context.Background()) })
	// (module (memory (export "memory") 1))
	binary := []byte{0, 97, 115, 109, 1, 0, 0, 0, 5, 3, 1, 0, 1, 7, 10, 1, 6, 109, 101, 109, 111, 114, 121, 2, 0}
	mod, err := rt.InstantiateWithConfig(ctx, binary, wazero.NewModuleConfig().WithName(t.Name()))
	if err != nil {
		t.Fatal(err)
	}
	server := newQueryServer()
	server.begin(mod.Name(), ctx)
	t.Cleanup(func() { server.end(mod.Name()); server.depsOf(mod.Name()) })
	return ctx, server, mod
}

func writeQuery(t *testing.T, mod api.Module, raw string) (uint32, uint32) {
	t.Helper()
	const ptr = uint32(1024)
	if !mod.Memory().Write(ptr, []byte(raw)) {
		t.Fatal("cannot write query fixture")
	}
	return ptr, uint32(len(raw))
}

const rowQuery = `{"query":"example.row_count","version":"1.0.0","input":{}}`

func TestEveryMalformedQueryAttemptConsumesBudget(t *testing.T) {
	cases := []struct {
		name, raw   string
		ptr, length uint32
	}{
		{name: "zero length", ptr: 0, length: 0},
		{name: "oversized length", ptr: 0, length: maxQueryRequestBytes + 1},
		{name: "out of bounds", ptr: ^uint32(0), length: 2},
		{name: "bad JSON", raw: "{"},
		{name: "unknown field", raw: `{"query":"example.row_count","version":"1.0.0","input":{},"sql":"private"}`},
		{name: "missing input", raw: `{"query":"example.row_count","version":"1.0.0"}`},
		{name: "case-folded alias", raw: `{"query":"example.row_count","QUERY":"example.blocking","version":"1.0.0","input":{}}`},
		{name: "invalid UTF-8", raw: "{\"query\":\"example.row_count\",\"version\":\"1.0.0\",\"input\":\"\xff\"}"},
		{name: "duplicate key", raw: `{"query":"example.row_count","query":"example.blocking","version":"1.0.0","input":{}}`},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			ctx, server, mod := queryFixture(t, nil)
			ptr, length := test.ptr, test.length
			if test.raw != "" {
				ptr, length = writeQuery(t, mod, test.raw)
			}
			for attempt := 1; attempt <= maxQueriesPerCall; attempt++ {
				if got := server.open(ctx, mod, ptr, length); got != -1 {
					t.Fatalf("attempt %d: got %d, want -1", attempt, got)
				}
			}
			if got := server.open(ctx, mod, ptr, length); got != -4 {
				t.Fatalf("exhausted malformed attempts: got %d, want -4", got)
			}
		})
	}
}

func TestQueryCountAndOpenHandleLimitsAreIndependent(t *testing.T) {
	t.Run("cumulative query count", func(t *testing.T) {
		ctx, server, mod := queryFixture(t, nil)
		ptr, length := writeQuery(t, mod, rowQuery)
		previous := int32(0)
		for i := 0; i < maxQueriesPerCall; i++ {
			handle := server.open(ctx, mod, ptr, length)
			if handle <= previous {
				t.Fatalf("handle %d did not advance beyond %d", handle, previous)
			}
			previous = handle
			if got := server.closeHandle(ctx, mod, handle); got != 0 {
				t.Fatalf("close: %d", got)
			}
		}
		if got := server.open(ctx, mod, ptr, length); got != -4 {
			t.Fatalf("fifth query got %d", got)
		}
		if got := server.stats().Handles; got != 0 {
			t.Fatalf("open handles after closing each query: %d", got)
		}
	})
	t.Run("simultaneously open handles", func(t *testing.T) {
		ctx, server, mod := queryFixture(t, nil)
		ptr, length := writeQuery(t, mod, rowQuery)
		first := server.open(ctx, mod, ptr, length)
		second := server.open(ctx, mod, ptr, length)
		if first <= 0 || second <= first {
			t.Fatalf("invalid handles %d %d", first, second)
		}
		if got := server.open(ctx, mod, ptr, length); got != -4 {
			t.Fatalf("handle limit got %d", got)
		}
		if got := server.closeHandle(ctx, mod, first); got != 0 {
			t.Fatalf("close got %d", got)
		}
		if got := server.open(ctx, mod, ptr, length); got <= second {
			t.Fatalf("reused/invalid handle %d", got)
		}
	})
}

func TestDeniedQueryHasNoDataOrDependency(t *testing.T) {
	grant := queryGrant{Principal: "fixture-denied", AllowedQueries: map[string]bool{}}
	ctx, server, mod := queryFixture(t, &grant)
	ptr, length := writeQuery(t, mod, rowQuery)
	handle := server.open(ctx, mod, ptr, length)
	if handle <= 0 {
		t.Fatalf("business denial should be a readable response, got %d", handle)
	}
	body := readQueryResult(t, ctx, server, mod, handle)
	var result struct {
		OK    bool `json:"ok"`
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		t.Fatal(err)
	}
	if result.OK || result.Error.Code != "FORBIDDEN" || bytes.Contains(body, []byte("42")) || bytes.Contains(body, []byte(`"value"`)) {
		t.Fatalf("unsafe denial: %s", body)
	}
	server.end(mod.Name())
	if deps := server.depsOf(mod.Name()); len(deps) != 0 {
		t.Fatalf("denied query registered deps: %v", deps)
	}
	if got := server.stats(); got != (queryStats{}) {
		t.Fatalf("not reclaimed: %+v", got)
	}
}

func TestExactQueryVersionAndCopiedGrant(t *testing.T) {
	grant := queryGrant{Principal: "fixture-reader", AllowedQueries: map[string]bool{"example.row_count@1.0.0": true, "example.row_count@9.0.0": true}}
	ctx, server, mod := queryFixture(t, &grant)
	grant.AllowedQueries["example.row_count@1.0.0"] = false
	ptr, length := writeQuery(t, mod, rowQuery)
	handle := server.open(ctx, mod, ptr, length)
	if got := readQueryResult(t, ctx, server, mod, handle); !bytes.Contains(got, []byte(`"rows":"42"`)) {
		t.Fatalf("Host grant changed after admission: %s", got)
	}
	server.closeHandle(ctx, mod, handle)
	ptr, length = writeQuery(t, mod, strings.Replace(rowQuery, "1.0.0", "9.0.0", 1))
	handle = server.open(ctx, mod, ptr, length)
	if got := readQueryResult(t, ctx, server, mod, handle); !bytes.Contains(got, []byte("UNSUPPORTED_VERSION")) || bytes.Contains(got, []byte("42")) {
		t.Fatalf("unregistered version executed: %s", got)
	}
	server.end(mod.Name())
	if deps := server.depsOf(mod.Name()); len(deps) != 1 || deps[0] != "example.row_count@1.0.0" {
		t.Fatalf("wrong dependencies %v", deps)
	}
}

func TestReadBoundsAndShortBufferDoNotPartiallyWrite(t *testing.T) {
	ctx, server, mod := queryFixture(t, nil)
	ptr, length := writeQuery(t, mod, rowQuery)
	handle := server.open(ctx, mod, ptr, length)
	const destination = uint32(2048)
	sentinel := bytes.Repeat([]byte{0xa5}, 128)
	mod.Memory().Write(destination, sentinel)
	if got := server.read(ctx, mod, handle, destination, 2); got != -2 {
		t.Fatalf("short read got %d", got)
	}
	actual, _ := mod.Memory().Read(destination, uint32(len(sentinel)))
	if !bytes.Equal(actual, sentinel) {
		t.Fatal("short read modified guest memory")
	}
	if got := server.read(ctx, mod, handle, ^uint32(0)-2, 128); got != -1 {
		t.Fatalf("overflowing buffer got %d", got)
	}
	if got := server.read(ctx, mod, handle, destination, ^uint32(0)); got != -1 {
		t.Fatalf("out of bounds capacity got %d", got)
	}
	one := readQueryResult(t, ctx, server, mod, handle)
	two := readQueryResult(t, ctx, server, mod, handle)
	if !bytes.Equal(one, two) {
		t.Fatal("immutable result changed between reads")
	}
	server.closeHandle(ctx, mod, handle)
	if got := server.length(ctx, mod, handle); got != -3 {
		t.Fatalf("closed handle len got %d", got)
	}
	if got := server.closeHandle(ctx, mod, handle); got != -3 {
		t.Fatalf("closed handle close got %d", got)
	}
}

func TestExitReclaimsLeakedHandlesAndDependencyRetention(t *testing.T) {
	ctx, server, mod := queryFixture(t, nil)
	ptr, length := writeQuery(t, mod, rowQuery)
	if got := server.open(ctx, mod, ptr, length); got != 1 {
		t.Fatalf("initial handle %d", got)
	}
	server.end(mod.Name())
	if got := server.stats(); got.Sessions != 0 || got.Handles != 0 || got.Completed != 1 {
		t.Fatalf("exit retained live resources: %+v", got)
	}
	if deps := server.depsOf(mod.Name()); len(deps) != 1 {
		t.Fatalf("lost dependencies: %v", deps)
	}
	if got := server.stats(); got != (queryStats{}) {
		t.Fatalf("completed deps not drained: %+v", got)
	}
	server.begin(mod.Name(), ctx)
	if got := server.length(ctx, mod, 1); got != -3 {
		t.Fatalf("new instance read old handle: %d", got)
	}
}

func TestBlockingImportObservesCancellation(t *testing.T) {
	ctx, server, mod := queryFixture(t, nil)
	callCtx, cancel := context.WithCancel(ctx)
	server.end(mod.Name())
	server.depsOf(mod.Name())
	server.begin(mod.Name(), callCtx)
	ptr, length := writeQuery(t, mod, `{"query":"example.blocking","version":"1.0.0","input":{}}`)
	finished := make(chan int32, 1)
	go func() { finished <- server.open(callCtx, mod, ptr, length) }()
	deadline := time.NewTimer(time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for server.stats().BlockedImports != 1 {
		select {
		case <-tick.C:
		case <-deadline.C:
			cancel()
			t.Fatal("query never entered the blocking import")
		}
	}
	cancel()
	select {
	case got := <-finished:
		if got != -5 {
			t.Fatalf("cancelled import got %d", got)
		}
	case <-time.After(time.Second):
		t.Fatal("cancelled import did not exit")
	}
	server.end(mod.Name())
	server.depsOf(mod.Name())
	if got := server.stats(); got != (queryStats{}) {
		t.Fatalf("resources retained: %+v", got)
	}
}

func TestCumulativeResponseBudgetIncludesClosedHandles(t *testing.T) {
	ctx, server, mod := queryFixture(t, nil)
	ptr, length := writeQuery(t, mod, rowQuery)
	server.mu.Lock()
	server.sessions[mod.Name()].bytes = maxQueryResponseBytes
	server.mu.Unlock()
	if got := server.open(ctx, mod, ptr, length); got != -4 {
		t.Fatalf("response budget got %d", got)
	}
}

func readQueryResult(t *testing.T, ctx context.Context, server *queryServer, mod api.Module, handle int32) []byte {
	t.Helper()
	length := server.length(ctx, mod, handle)
	if length <= 0 {
		t.Fatalf("invalid result handle %d length %d", handle, length)
	}
	const destination = uint32(4096)
	if got := server.read(ctx, mod, handle, destination, uint32(length)); got != length {
		t.Fatalf("read got %d, want %d", got, length)
	}
	body, ok := mod.Memory().Read(destination, uint32(length))
	if !ok {
		t.Fatal("result out of memory bounds")
	}
	return append([]byte(nil), body...)
}

func TestDatabaseFixtureConfigurationDoesNotEchoDSN(t *testing.T) {
	server := newQueryServer()
	err := server.configureDatabase("postgres://reader:do-not-print@[broken")
	if err == nil || strings.Contains(err.Error(), "do-not-print") {
		t.Fatalf("unsafe/missing configuration failure: %v", err)
	}
	if server.databaseConfigured {
		t.Fatal("invalid fixture was marked configured")
	}
}

func TestDatabaseQueryCancellation(t *testing.T) {
	dsn := os.Getenv("F0_PG_DSN")
	if dsn == "" {
		t.Skip("F0_PG_DSN not set: native PostgreSQL wait is not-run")
	}
	ctx, server, mod := queryFixture(t, nil)
	if err := server.configureDatabase(dsn); err != nil {
		t.Fatal(err)
	}
	callCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	server.end(mod.Name())
	server.depsOf(mod.Name())
	server.begin(mod.Name(), callCtx)
	ptr, length := writeQuery(t, mod, `{"query":"example.blocking","version":"1.0.0","input":{}}`)
	finished := make(chan int32, 1)
	go func() { finished <- server.open(callCtx, mod, ptr, length) }()
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for server.stats().BlockedImports != 1 {
		select {
		case <-tick.C:
		case got := <-finished:
			t.Fatalf("database query ended before cancellation: %d", got)
		case <-deadline.C:
			t.Fatal("database query was not observed waiting in PostgreSQL")
		}
	}
	cancel()
	select {
	case got := <-finished:
		if got != -5 {
			t.Fatalf("PostgreSQL cancel transport code: %d", got)
		}
	case <-time.After(1500 * time.Millisecond):
		t.Fatal("PostgreSQL query did not terminate within reclamation budget")
	}
	server.end(mod.Name())
	server.depsOf(mod.Name())
	if got := server.stats(); got != (queryStats{}) {
		t.Fatalf("database cancellation leaked resources: %+v", got)
	}
}
