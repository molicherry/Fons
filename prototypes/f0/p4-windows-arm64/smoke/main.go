// Command smoke is the Windows arm64 F0 probe: pure-Go SQLite, a real wasip1
// guest through wazero, the four fons_query_v1 imports, and cancellation.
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
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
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
	Publish   map[string]any `json:"publish"`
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
		Publish:   map[string]any{},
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
	if err := publishProbe(res.Publish); err != nil {
		res.Publish["ok"] = false
		res.Publish["error"] = err.Error()
		res.Verdict = "failed"
	}

	encoded, _ := json.MarshalIndent(res, "", "  ")
	fmt.Println(string(encoded))
	if *out != "" {
		if dir := filepath.Dir(*out); dir != "." {
			_ = os.MkdirAll(dir, 0o755)
		}
		if err := os.WriteFile(*out, append(encoded, '\n'), 0o644); err != nil {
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

	// A consistent backup must be produced by SQLite itself, not by copying a
	// file that may be mid-WAL.
	backupPath := filepath.Join(dir, "backup.db")
	if _, err := db.Exec("vacuum into ?", backupPath); err != nil {
		return fmt.Errorf("vacuum into: %w", err)
	}
	backup, err := sql.Open("sqlite", backupPath)
	if err != nil {
		return err
	}
	defer backup.Close()
	var backupRows int
	if err := backup.QueryRow("select count(*) from ownership").Scan(&backupRows); err != nil {
		return err
	}
	if backupRows != 1 {
		return fmt.Errorf("backup has %d rows", backupRows)
	}

	out["ok"] = true
	out["elapsed_ms"] = time.Since(start).Milliseconds()
	out["journal_mode"] = journal
	out["file"] = "temp"
	out["backup_rows"] = backupRows
	return nil
}

// publishProbe writes to a private staging directory, fsyncs, and renames it
// into an immutable release path inside the same filesystem.
func publishProbe(out map[string]any) error {
	root, err := os.MkdirTemp("", "fons-publish-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(root)

	staging := filepath.Join(root, "staging")
	releases := filepath.Join(root, "releases")
	final := filepath.Join(releases, "sha256-aaaaaaaa")
	if err := os.MkdirAll(staging, 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(releases, 0o755); err != nil {
		return err
	}

	payload := []byte(`{"schema":"fons.plugin/v1","id":"probe"}`)
	file := filepath.Join(staging, "plugin.json")
	handle, err := os.OpenFile(file, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if _, err := handle.Write(payload); err != nil {
		handle.Close()
		return err
	}
	if err := handle.Sync(); err != nil {
		handle.Close()
		return err
	}
	if err := handle.Close(); err != nil {
		return err
	}
	dirHandle, err := os.Open(staging)
	if err != nil {
		return err
	}
	if err := dirHandle.Sync(); err != nil {
		dirHandle.Close()
		return err
	}
	dirHandle.Close()

	start := time.Now()
	if err := os.Rename(staging, final); err != nil {
		return fmt.Errorf("publish rename: %w", err)
	}
	published, err := os.ReadFile(filepath.Join(final, "plugin.json"))
	if err != nil {
		return err
	}
	if !bytes.Equal(published, payload) {
		return fmt.Errorf("published bytes differ")
	}
	out["ok"] = true
	out["elapsed_ms"] = time.Since(start).Milliseconds()
	out["atomic_rename"] = true
	out["bytes"] = len(published)
	return nil
}

func wasmProbe(wasmPath string, wasmOut, cancelOut map[string]any) error {
	ctx := context.Background()
	wasmRuntime := wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfigCompiler().
		WithCloseOnContextDone(true).
		WithMemoryLimitPages(2048))
	defer wasmRuntime.Close(ctx)
	if _, err := wasi_snapshot_preview1.Instantiate(ctx, wasmRuntime); err != nil {
		return err
	}

	payload := []byte(`{"ok":true,"value":{"rows":"42"}}`)
	var mu sync.Mutex
	handles := map[int32][]byte{}
	var nextHandle int32
	_, err := wasmRuntime.NewHostModuleBuilder("fons_query_v1").
		NewFunctionBuilder().WithFunc(func(callCtx context.Context, mod api.Module, ptr, length uint32) int32 {
			if length == 0 || length > 4096 {
				return -1
			}
			raw, ok := mod.Memory().Read(ptr, length)
			if !ok {
				return -1
			}
			var request struct {
				Query   string          `json:"query"`
				Version string          `json:"version"`
				Input   json.RawMessage `json:"input"`
			}
			if err := json.Unmarshal(raw, &request); err != nil || request.Query == "" || request.Input == nil {
				return -1
			}
			if request.Query == "example.blocking" {
				select {
				case <-callCtx.Done():
					return -5
				case <-time.After(5 * time.Second):
					return -6
				}
			}
			mu.Lock()
			defer mu.Unlock()
			nextHandle++
			handles[nextHandle] = payload
			return nextHandle
		}).Export("query_open").
		NewFunctionBuilder().WithFunc(func(callCtx context.Context, mod api.Module, handle int32) int32 {
			mu.Lock()
			defer mu.Unlock()
			body, ok := handles[handle]
			if !ok {
				return -3
			}
			return int32(len(body))
		}).Export("query_len").
		NewFunctionBuilder().WithFunc(func(callCtx context.Context, mod api.Module, handle int32, dst, capacity uint32) int32 {
			mu.Lock()
			defer mu.Unlock()
			body, ok := handles[handle]
			if !ok {
				return -3
			}
			if int(capacity) < len(body) {
				return -2
			}
			if !mod.Memory().Write(dst, body) {
				return -1
			}
			return int32(len(body))
		}).Export("query_read").
		NewFunctionBuilder().WithFunc(func(callCtx context.Context, mod api.Module, handle int32) int32 {
			mu.Lock()
			defer mu.Unlock()
			if _, ok := handles[handle]; !ok {
				return -3
			}
			delete(handles, handle)
			return 0
		}).Export("query_close").
		Instantiate(ctx)
	if err != nil {
		return err
	}

	wasmBytes, err := os.ReadFile(wasmPath)
	if err != nil {
		return err
	}
	compiled, err := wasmRuntime.CompileModule(ctx, wasmBytes)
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
			WithName("arm64-probe").
			WithArgs("processor")
		callCtx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		start := time.Now()
		mod, err := wasmRuntime.InstantiateModule(callCtx, compiled, cfg)
		elapsed := time.Since(start)
		if mod != nil {
			defer mod.Close(ctx)
		}
		if err != nil {
			var exitErr *sys.ExitError
			if !errors.As(err, &exitErr) || exitErr.ExitCode() != 0 {
				return nil, elapsed, fmt.Errorf("%w (stderr: %s)", err, stderr.String())
			}
		}
		return stdout.Bytes(), elapsed, nil
	}

	okRequest := []byte(`{"abi":"processor/v1","invocation_id":"arm64-ok","provider":{"id":"example.normalizer","release":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","generation":"gen-1"},"contract":{"id":"example.normalize","version":"1.0.0"},"binding_revision":"7","config_revision":"3","input":{"value":21},"snapshot":{"document_revision":"12"},"config":{}}`)
	response, elapsed, err := call(okRequest, 5*time.Second)
	if err != nil {
		return err
	}
	var parsed struct {
		OK     bool `json:"ok"`
		Result struct {
			ValueText string `json:"value_text"`
			QueryRows string `json:"query_rows"`
		} `json:"result"`
	}
	if err := json.Unmarshal(response, &parsed); err != nil {
		return err
	}
	wasmOut["ok"] = parsed.OK && parsed.Result.ValueText == "42" && parsed.Result.QueryRows == "42"
	wasmOut["value_text"] = parsed.Result.ValueText
	wasmOut["elapsed_ms"] = elapsed.Milliseconds()
	if !wasmOut["ok"].(bool) {
		return fmt.Errorf("unexpected guest result: %s", string(response))
	}

	slowRequest := []byte(`{"abi":"processor/v1","invocation_id":"arm64-cancel","provider":{"id":"example.normalizer","release":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","generation":"gen-1"},"contract":{"id":"example.normalize","version":"1.0.0"},"binding_revision":"7","config_revision":"3","input":{"value":1,"fault":"blocking_query"},"snapshot":{"document_revision":"12"},"config":{}}`)
	_, elapsed, err = call(slowRequest, 250*time.Millisecond)
	cancelOut["ok"] = isDeadline(err) && elapsed < 1500*time.Millisecond
	cancelOut["elapsed_ms"] = elapsed.Milliseconds()
	if err != nil {
		cancelOut["error"] = err.Error()
	} else {
		cancelOut["error"] = "guest call completed instead of being cancelled"
	}
	return nil
}

func isDeadline(err error) bool {
	if err == nil {
		return false
	}
	return errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "context deadline exceeded")
}
