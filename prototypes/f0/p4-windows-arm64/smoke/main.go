// Command smoke is the Windows arm64 F0 probe: it exercises a pure-Go SQLite
// database, a real wasip1 guest through wazero, and context cancellation.
package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"

	_ "modernc.org/sqlite"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
	"github.com/tetratelabs/wazero/sys"
)

type result struct {
	OS        string         `json:"os"`
	Arch      string         `json:"arch"`
	GoVersion string         `json:"go_version"`
	SQLite    map[string]any `json:"sqlite"`
	Wasm      map[string]any `json:"wasm"`
	Cancel    map[string]any `json:"cancel"`
	Verdict   string         `json:"verdict"`
}

func main() {
	wasmPath := flag.String("wasm", "p2-processor/processor.wasm", "compiled wasip1 guest")
	out := flag.String("out", "", "optional JSON output path")
	flag.Parse()

	res := result{
		OS:        runtime.GOOS,
		Arch:      runtime.GOARCH,
		GoVersion: runtime.Version(),
		SQLite:    map[string]any{},
		Wasm:      map[string]any{},
		Cancel:    map[string]any{},
	}
	res.Verdict = "passed"

	if err := sqliteProbe(res.SQLite); err != nil {
		res.SQLite["ok"] = false
		res.SQLite["error"] = err.Error()
		res.Verdict = "failed"
	}
	if err := wasmProbe(*wasmPath, res.Wasm, res.Cancel); err != nil {
		res.Wasm["ok"] = false
		res.Wasm["error"] = err.Error()
		res.Verdict = "failed"
	}
	if ok, _ := res.Cancel["ok"].(bool); !ok {
		res.Verdict = "failed"
	}

	b, _ := json.MarshalIndent(res, "", "  ")
	fmt.Println(string(b))
	if *out != "" {
		if dir := filepath.Dir(*out); dir != "." {
			_ = os.MkdirAll(dir, 0o755)
		}
		if err := os.WriteFile(*out, append(b, '\n'), 0o644); err != nil {
			fmt.Fprintln(os.Stderr, "write evidence:", err)
			os.Exit(1)
		}
	}
	if res.Verdict != "passed" {
		os.Exit(1)
	}
}

func sqliteProbe(out map[string]any) error {
	dir, err := os.MkdirTemp("", "fons-f0-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "probe.db")

	db, err := sql.Open("sqlite", path)
	if err != nil {
		return err
	}
	defer db.Close()

	start := time.Now()
	statements := []string{
		"create table ownership (slot text primary key, host_epoch text not null)",
		"insert into ownership(slot, host_epoch) values ('fons.f0', 'epoch-1')",
	}
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			return fmt.Errorf("%s: %w", statement, err)
		}
	}
	var epoch string
	if err := db.QueryRow("select host_epoch from ownership where slot = ?", "fons.f0").Scan(&epoch); err != nil {
		return err
	}
	if epoch != "epoch-1" {
		return fmt.Errorf("unexpected epoch %q", epoch)
	}
	var journal string
	if err := db.QueryRow("pragma journal_mode").Scan(&journal); err != nil {
		return err
	}
	out["ok"] = true
	out["elapsed_ms"] = time.Since(start).Milliseconds()
	out["journal_mode"] = journal
	out["file"] = "temp"
	return nil
}

func wasmProbe(wasmPath string, wasmOut, cancelOut map[string]any) error {
	ctx := context.Background()
	runtime := wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfigCompiler().
		WithCloseOnContextDone(true).
		WithMemoryLimitPages(2048))
	defer runtime.Close(ctx)
	if _, err := wasi_snapshot_preview1.Instantiate(ctx, runtime); err != nil {
		return err
	}
	if _, err := runtime.NewHostModuleBuilder("fons").
		NewFunctionBuilder().WithFunc(func() int64 { return 42 }).Export("count_rows").
		Instantiate(ctx); err != nil {
		return err
	}
	wasmBytes, err := os.ReadFile(wasmPath)
	if err != nil {
		return err
	}
	compiled, err := runtime.CompileModule(ctx, wasmBytes)
	if err != nil {
		return err
	}

	call := func(request []byte, timeout time.Duration) ([]byte, time.Duration, error) {
		var stdout, stderr bytes.Buffer
		cfg := wazero.NewModuleConfig().
			WithStdin(bytes.NewReader(request)).
			WithStdout(&stdout).
			WithStderr(&stderr).
			WithSysNanotime().
			WithSysWalltime().
			WithArgs("processor")
		callCtx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		start := time.Now()
		_, err := runtime.InstantiateModule(callCtx, compiled, cfg)
		elapsed := time.Since(start)
		if err != nil {
			var exitErr *sys.ExitError
			if !errors.As(err, &exitErr) || exitErr.ExitCode() != 0 {
				return nil, elapsed, fmt.Errorf("%w (stderr: %s)", err, stderr.String())
			}
		}
		return stdout.Bytes(), elapsed, nil
	}

	okRequest := []byte(`{"contract_version":"processor/v1","invocation_id":"arm64-ok","input":{"value":21}}`)
	response, elapsed, err := call(okRequest, 5*time.Second)
	if err != nil {
		return err
	}
	var parsed struct {
		Result struct {
			Value    int64  `json:"value"`
			RowCount string `json:"row_count"`
		} `json:"result"`
	}
	if err := json.Unmarshal(response, &parsed); err != nil {
		return err
	}
	wasmOut["ok"] = parsed.Result.Value == 42 && parsed.Result.RowCount == "42"
	wasmOut["value"] = parsed.Result.Value
	wasmOut["elapsed_ms"] = elapsed.Milliseconds()
	if !wasmOut["ok"].(bool) {
		return fmt.Errorf("unexpected guest result: %s", string(response))
	}

	slowRequest := []byte(`{"contract_version":"processor/v1","invocation_id":"arm64-cancel","input":{"value":1,"sleep_ms":2000}}`)
	_, elapsed, err = call(slowRequest, 250*time.Millisecond)
	cancelOut["ok"] = err != nil && elapsed < 1500*time.Millisecond
	cancelOut["elapsed_ms"] = elapsed.Milliseconds()
	if err != nil {
		cancelOut["error"] = err.Error()
	} else {
		cancelOut["error"] = "guest call completed instead of being cancelled"
	}
	return nil
}
