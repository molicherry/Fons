package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestResponseShapeAndStrictJSON(t *testing.T) {
	valid := `{"abi":"processor/v1","invocation_id":"unit","ok":true,"result":null}`
	if _, err := validateResponse([]byte(valid), "unit"); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{
		`{"abi":"processor/v1","invocation_id":"unit","ok":true,"result":{},"error":null}`,
		`{"abi":"processor/v1","invocation_id":"unit","ok":false,"OK":true,"result":{}}`,
		`{"abi":"processor/v1","invocation_id":"unit","ok":false,"ok":true,"result":{}}`,
		`{"abi":"processor/v1","invocation_id":"unit","ok":false,"error":{"code":"X","message":"y"},"plan":{"contract":"c","value":1}}`,
		`{"abi":"processor/v1","invocation_id":"unit","ok":false,"error":{"CODE":"X","message":"y"}}`,
		`{"abi":"processor/v1","invocation_id":"unit","ok":false,"error":{"code":"X","message":null}}`,
		`{"abi":"processor/v1","invocation_id":"unit","ok":false,"error":{"code":"X","message":"y","details":null}}`,
		`{"abi":"processor/v1","invocation_id":"unit","ok":true,"result":{},"plan":null}`,
		valid + valid,
	} {
		if _, err := validateResponse([]byte(raw), "unit"); err == nil {
			t.Errorf("accepted invalid response: %s", raw)
		}
	}
	badUTF8 := append([]byte(`{"abi":"processor/v1","invocation_id":"unit","ok":true,"result":"`), 0xff)
	badUTF8 = append(badUTF8, []byte(`"}`)...)
	if _, err := validateResponse(badUTF8, "unit"); err == nil {
		t.Error("accepted invalid UTF-8")
	}
}

func TestOutputBudgetRemainsFailedAfterIgnoredWriteError(t *testing.T) {
	b := &limitedBuffer{limit: 8}
	if _, err := b.Write([]byte("{}")); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Write(bytes.Repeat([]byte("x"), 9)); err == nil {
		t.Fatal("expected overflow")
	}
	if _, err := b.Write([]byte(" ")); err == nil {
		t.Fatal("overflow marker was lost")
	}
	if !b.exceeded || b.String() != "{}" {
		t.Fatalf("buffer did not fail closed: %+v", b)
	}
}

func TestPercentilesUseNearestRank(t *testing.T) {
	values := []time.Duration{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}
	if got := percentile(values, .99); got != 10 {
		t.Fatalf("p99=%v, want maximum for ten samples", got)
	}
	if got := percentile(values, .5); got != 5 {
		t.Fatalf("p50=%v", got)
	}
}

func TestActualGoGuestAcceptanceAndCleanup(t *testing.T) {
	// Build a real Go guest so protocol tests cannot silently switch to a mock
	// module or hand-written Wasm. Native go test is already a Go prerequisite.
	dir := t.TempDir()
	guest := filepath.Join(dir, "processor.wasm")
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	goTool := filepath.Join(runtime.GOROOT(), "bin", "go")
	if runtime.GOOS == "windows" {
		goTool += ".exe"
	}
	cmd := exec.CommandContext(ctx, goTool, "build", "-o", guest, "./guest")
	cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm", "GOTOOLCHAIN=local")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build actual Go guest: %v\n%s", err, output)
	}
	r, _, err := newRunner(ctx, guest, filepath.Join(dir, "envelopes"))
	if err != nil {
		t.Fatal(err)
	}
	defer r.rt.Close(context.Background())
	if dsn := os.Getenv("F0_PG_DSN"); dsn != "" {
		if err := r.queries.configureDatabase(dsn); err != nil {
			t.Fatal(err)
		}
		r.databaseConfigured = true
	}
	for _, s := range acceptanceCases(ctx, r) {
		if s.CaseID == "A06-04/cost-native-single-three" {
			continue
		} // benchmark thresholds are judged by the experiment command, not a unit-test runner's load.
		if s.Status == "blocked" {
			t.Logf("BLOCKED %s: %s", s.CaseID, s.Error)
			continue
		}
		if !s.OK {
			t.Errorf("%s: %s %s", s.CaseID, s.Detail, s.Error)
		}
	}
	for _, req := range []request{
		newRequest("success-again", map[string]any{"value": 21}),
		newRequest("trap", map[string]any{"fault": "trap_after_write"}),
	} {
		out, err := r.invoke(ctx, req, time.Second)
		if strings.Contains(req.InvocationID, "success") && err != nil {
			t.Fatal(err)
		}
		if !out.reclaimed {
			t.Errorf("instance survived: %s", out.instance)
		}
	}
	stats := r.queries.stats()
	if r.active.Load() != 0 || stats.Sessions != 0 || stats.Handles != 0 || stats.Completed != 0 || stats.DatabaseConnections != 0 {
		t.Fatalf("retained resources: active=%d stats=%+v", r.active.Load(), stats)
	}
}
