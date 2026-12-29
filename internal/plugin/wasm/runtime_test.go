//go:build fons_wasm

package wasm

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"fons.dev/fons/internal/fault"
)

// Direct instantiation probes have no Host cache.
func instanceContext(ctx context.Context) context.Context {
	return (&invocationMemory{}).context(ctx)
}

func buildGuest(t *testing.T, op string) []byte {
	t.Helper()
	return buildGuestAt(t, "../../../examples/processors", "-s -w -X main.operation="+op)
}
func buildGuestAt(t *testing.T, path, flags string) []byte {
	t.Helper()
	out := filepath.Join(t.TempDir(), "guest.wasm")
	cmd := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), "build", "-trimpath", "-buildvcs=false", "-ldflags", flags, "-o", out, ".")
	cmd.Dir = path
	cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm", "CGO_ENABLED=0", "GOTOOLCHAIN=local")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("guest build: %v\n%s", err, b)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func request() Request {
	return Request{ABI: ABI, InvocationID: "host-generated", Provider: Provider{"demo.lookup", "sha256:" + strings.Repeat("0", 64), "g1"},
		Contract: Contract{"example.transform.normalize", "1.0.0"}, BindingRevision: 1, ConfigRevision: 1,
		Input: json.RawMessage(`{"text":"中"}`), Snapshot: json.RawMessage(`{"record_id":"A","revision":"9007199254740993"}`), Config: json.RawMessage(`{}`)}
}
func allow(context.Context) error { return nil }

func TestGoGuestQueriesAndReclamation(t *testing.T) {
	ctx := context.Background()
	host := NewHost()
	p, err := host.Compile(ctx, buildGuest(t, "lookup"))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Retire()
	calls := 0
	query := func(ctx context.Context, q, v string, raw json.RawMessage) (json.RawMessage, error) {
		calls++
		if q != "example.transform.get" || v != "1.0.0" || string(raw) != `{"record_id":"A"}` {
			t.Fatalf("bad import %v %v %s", q, v, raw)
		}
		return json.RawMessage(`{"text":"old"}`), nil
	}
	for range 2 {
		result, err := p.Invoke(ctx, request(), allow, query)
		if err != nil || string(result.Result) != `{"text":"old中"}` {
			t.Fatalf("got %s, %v", result.Result, err)
		}
	}
	if calls != 2 {
		t.Fatalf("query executed %d times", calls)
	}
	_, err = p.Invoke(ctx, request(), allow, nil)
	if fault.Public(err).Code != "FORBIDDEN" {
		t.Fatalf("guest used denied query: %v", err)
	}
	entered := make(chan struct{})
	canceled, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := p.Invoke(canceled, request(), allow, func(ctx context.Context, _, _ string, _ json.RawMessage) (json.RawMessage, error) {
			close(entered)
			<-ctx.Done()
			return nil, ctx.Err()
		})
		done <- err
	}()
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("never entered query")
	}
	if len(host.buffers) != 0 {
		t.Fatal("active query returned its memory")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("canceled guest did not release the blocked query")
	}
	if len(host.buffers) != 1 {
		t.Fatal("canceled guest did not return its startup memory")
	}
	<-p.Retire()
	if len(host.buffers)+len(host.programs)+len(host.running)+len(host.queued)+len(p.local) != 0 {
		t.Fatal("retained resources")
	}
	if _, err = p.Invoke(ctx, request(), allow, query); fault.Public(err).Code != "STALE_PLAN" {
		t.Fatal(err)
	}
}

func TestResponseMustHaveExactlyOneDirection(t *testing.T) {
	for _, tail := range []string{
		`"ok":true}`, `"ok":true,"result":{},"error":null}`,
		`"ok":true,"result":{},"plan":null}`, `"ok":true,"result":{},"result":{}}`,
		`"ok":true,"result":{}}{}`, `"ok":false,"error":{"code":"rejected"}}`,
		`"ok":false,"error":{"code":"rejected","message":"secret"},"plan":{}}`,
		`"ok":true,"result":{},"invocation_id":"other"}`, `"OK":true,"result":{}}`,
		`"ok":false,"error":{"code":"rejected","message":null}}`,
		`"ok":false,"error":{"code":"rejected","message":"x","details":null}}`,
		`"ok":false,"error":{"code":"rejected","message":"x","details":{"token":"secret"}}}`,
		`"ok":true,"result":{},"grant":true}`, `"ok":true,"result":{},`,
	} {
		_, err := decodeResponse([]byte(`{"abi":"processor/v1","invocation_id":"id",`+tail), "id")
		if fault.Public(err).Reason != "plugin.protocol-invalid" {
			t.Errorf("accepted %q: %v", tail, err)
		}
	}
}
func TestBoundedScheduler(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := NewHost()
		program := func() *Program { return &Program{host: h, local: make(chan struct{}, maxPerProvider)} }
		a, b, c := program(), program(), program()
		occupy := func(p *Program) {
			t.Helper()
			for range maxPerProvider {
				if err := p.acquire(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
		}
		occupy(a)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		waiters := make(chan error, maxQueued)
		for range maxQueued {
			go func() { waiters <- a.acquire(ctx) }()
		}
		synctest.Wait()
		if len(h.queued) != maxQueued || len(h.running) != maxPerProvider {
			t.Fatal("queued work occupied execution slots")
		}
		if err := a.acquire(t.Context()); fault.Public(err).Code != "RESOURCE_EXHAUSTED" {
			t.Fatal(err)
		}
		occupy(b)
		if len(h.running) != maxRunning {
			t.Fatal("global capacity unavailable")
		}
		if err := c.acquire(t.Context()); fault.Public(err).Code != "RESOURCE_EXHAUSTED" {
			t.Fatal(err)
		}
		cancel()
		for range maxQueued {
			if err := <-waiters; !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
		}
		// Exercise cancellation while holding a local slot and waiting globally.
		timeout, stop := context.WithTimeout(t.Context(), time.Second)
		defer stop()
		if err := c.acquire(timeout); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
		for range maxPerProvider {
			a.release()
			b.release()
		}
		if len(h.running)+len(h.queued)+len(a.local)+len(b.local)+len(c.local) != 0 {
			t.Fatal("slot leak")
		}
	})
}

func TestBoundedIO(t *testing.T) {
	for _, size := range []int{maxLog, maxIO} {
		for _, delta := range []int{-1, 0, 1} {
			w := output{remaining: size, discard: size == maxLog}
			_, err := w.Write(make([]byte, size+delta))
			if (err != nil) != (delta > 0) || w.overflow != (delta > 0) || (w.discard && w.Len() != 0) {
				t.Fatalf("%d %+d", size, delta)
			}
		}
	}
}
