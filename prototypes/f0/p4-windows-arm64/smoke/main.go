// Command smoke is the Windows arm64 F0 probe: pure-Go SQLite, a real wasip1
// guest through wazero, the four fons_query_v1 imports, and cancellation.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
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
	Experiment         string         `json:"experiment"`
	StartedAt          string         `json:"started_at"`
	FinishedAt         string         `json:"finished_at"`
	OS                 string         `json:"os"`
	Arch               string         `json:"arch"`
	OSDescription      string         `json:"os_description"`
	MinimumOSCandidate string         `json:"minimum_os_candidate"`
	GoVersion          string         `json:"go_version"`
	Build              map[string]any `json:"build"`
	SQLite             map[string]any `json:"sqlite"`
	Wasm               map[string]any `json:"wasm"`
	Cancel             map[string]any `json:"cancel"`
	Publish            map[string]any `json:"publish"`
	Channel            map[string]any `json:"local_channel"`
	Cases              []probeCase    `json:"cases"`
	NativeAcceptance   map[string]any `json:"native_acceptance"`
	Verdict            string         `json:"verdict"`
}

type probeCase struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
}

func main() {
	wasmPath := flag.String("wasm", "p2-processor/processor.wasm", "compiled wasip1 guest")
	out := flag.String("out", "", "optional JSON output path")
	minimumOS := flag.String("minimum-os-candidate", "not-selected", "candidate minimum target OS, not a support claim")
	osDescription := flag.String("os-description", runtime.GOOS, "observed native OS version/description")
	flag.Parse()

	res := result{
		Experiment:         "F0-E04 platform minimum probe",
		StartedAt:          time.Now().UTC().Format(time.RFC3339Nano),
		OS:                 runtime.GOOS,
		Arch:               runtime.GOARCH,
		OSDescription:      *osDescription,
		MinimumOSCandidate: *minimumOS,
		GoVersion:          runtime.Version(),
		Build:              buildProvenance(),
		SQLite:             map[string]any{},
		Wasm:               map[string]any{},
		Cancel:             map[string]any{},
		Publish:            map[string]any{},
		Channel:            map[string]any{},
	}
	res.Verdict = "passed"
	record := func(id string, values map[string]any, err error) {
		entry := probeCase{ID: id, Status: "passed"}
		if err != nil {
			values["ok"] = false
			values["error"] = err.Error()
			entry.Status, entry.Error = "failed", err.Error()
			res.Verdict = "failed"
		}
		res.Cases = append(res.Cases, entry)
	}
	record("F0-E04-SQLITE", res.SQLite, sqliteProbe(res.SQLite))
	record("F0-E04-WASM", res.Wasm, wasmProbe(*wasmPath, res.Wasm, res.Cancel))
	var cancelErr error
	if ok, _ := res.Cancel["ok"].(bool); !ok {
		cancelErr = fmt.Errorf("deadline cancellation did not meet its 1500ms budget: %v", res.Cancel["error"])
	}
	record("F0-E04-CANCEL", res.Cancel, cancelErr)
	record("F0-E04-LOCAL-CHANNEL", res.Channel, channelProbe(res.Channel))
	record("F0-E04-FILE-PUBLICATION", res.Publish, publishProbe(res.Publish))
	res.NativeAcceptance = nativeAcceptance(res.OS, res.Arch, *minimumOS, res.Verdict, res.Publish)
	res.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)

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

func nativeAcceptance(goos, arch, minimumOS, verdict string, publication map[string]any) map[string]any {
	if goos != "windows" || arch != "arm64" {
		return map[string]any{"status": "blocked", "reason": "this run is not native Windows arm64; local probe results do not close F0-E04"}
	}
	if verdict != "passed" {
		return map[string]any{"status": "failed", "reason": "a required native probe failed"}
	}
	if minimumOS == "" || minimumOS == "not-selected" {
		return map[string]any{"status": "blocked", "reason": "the candidate minimum OS has not been recorded"}
	}
	durability, _ := publication["durability"].(map[string]any)
	if durability["status"] != "passed" {
		return map[string]any{"status": "blocked", "reason": "publication API checks passed, but native durable publication evidence remains open"}
	}
	return map[string]any{"status": "passed", "reason": "required probes ran on native Windows arm64 using the recorded candidate combination"}
}

func buildProvenance() map[string]any {
	out := map[string]any{}
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, setting := range info.Settings {
			if strings.HasPrefix(setting.Key, "vcs.") || setting.Key == "GOOS" || setting.Key == "GOARCH" {
				out[setting.Key] = setting.Value
			}
		}
		dependencies := map[string]string{}
		for _, module := range info.Deps {
			dependencies[module.Path] = module.Version
		}
		out["dependencies"] = dependencies
	}
	for _, name := range []string{"go.mod", "go.sum"} {
		if raw, err := os.ReadFile(name); err == nil {
			out[name+"_sha256"] = fmt.Sprintf("%x", sha256.Sum256(raw))
		}
	}
	return out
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
	db.SetMaxOpenConns(1)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	start := time.Now()
	statements := []string{
		"pragma journal_mode = WAL",
		"pragma synchronous = FULL",
		"create table ownership (slot text primary key, host_epoch text not null)",
		"insert into ownership(slot, host_epoch) values ('fons.f0', 'epoch-1')",
	}
	for _, statement := range statements {
		if _, err := db.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("%s: %w", statement, err)
		}
	}
	var epoch string
	if err := db.QueryRowContext(ctx, "select host_epoch from ownership where slot = ?", "fons.f0").Scan(&epoch); err != nil {
		return err
	}
	if epoch != "epoch-1" {
		return fmt.Errorf("unexpected epoch %q", epoch)
	}
	var journal string
	if err := db.QueryRowContext(ctx, "pragma journal_mode").Scan(&journal); err != nil {
		return err
	}

	// A consistent backup must be produced by SQLite itself, not by copying a
	// file that may be mid-WAL.
	backupPath := filepath.Join(dir, "backup.db")
	if _, err := db.ExecContext(ctx, "vacuum into ?", backupPath); err != nil {
		return fmt.Errorf("vacuum into: %w", err)
	}
	backup, err := sql.Open("sqlite", backupPath)
	if err != nil {
		return err
	}
	defer backup.Close()
	var backupRows int
	if err := backup.QueryRowContext(ctx, "select count(*) from ownership").Scan(&backupRows); err != nil {
		return err
	}
	if backupRows != 1 {
		return fmt.Errorf("backup has %d rows", backupRows)
	}
	if _, err := db.ExecContext(ctx, "update ownership set host_epoch = 'epoch-2'"); err != nil {
		return err
	}
	var backupEpoch, integrity string
	if err := backup.QueryRowContext(ctx, "select host_epoch from ownership where slot = ?", "fons.f0").Scan(&backupEpoch); err != nil {
		return err
	}
	if err := backup.QueryRowContext(ctx, "pragma integrity_check").Scan(&integrity); err != nil {
		return err
	}
	if backupEpoch != "epoch-1" || integrity != "ok" {
		return fmt.Errorf("backup did not remain a consistent independent snapshot: epoch=%q integrity=%q", backupEpoch, integrity)
	}

	out["ok"] = true
	out["elapsed_ms"] = time.Since(start).Milliseconds()
	out["journal_mode"] = journal
	out["file"] = "temp"
	out["backup_rows"] = backupRows
	out["backup_epoch_after_source_update"] = backupEpoch
	out["backup_integrity_check"] = integrity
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
	if err := syncDir(staging); err != nil {
		return err
	}

	start := time.Now()
	if err := publishDirectory(staging, final); err != nil {
		return fmt.Errorf("publish rename: %w", err)
	}
	published, err := os.ReadFile(filepath.Join(final, "plugin.json"))
	if err != nil {
		return err
	}
	if !bytes.Equal(published, payload) {
		return fmt.Errorf("published bytes differ")
	}
	// A second publication must not replace an existing immutable release.
	second := filepath.Join(root, "second-staging")
	if err := os.Mkdir(second, 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(second, "plugin.json"), []byte("replacement"), 0o600); err != nil {
		return err
	}
	if err := publishDirectory(second, final); err == nil {
		return fmt.Errorf("publication replaced an existing release")
	}
	unchanged, err := os.ReadFile(filepath.Join(final, "plugin.json"))
	if err != nil || !bytes.Equal(unchanged, payload) {
		return fmt.Errorf("failed replacement changed the published release")
	}
	if _, err := os.Stat(second); err != nil {
		return fmt.Errorf("failed replacement lost its staging data: %w", err)
	}
	occupied, err := occupiedPublicationProbe(root)
	if err != nil {
		return err
	}
	out["ok"] = true
	out["elapsed_ms"] = time.Since(start).Milliseconds()
	out["atomic_rename"] = true
	out["bytes"] = len(published)
	out["existing_release_refused"] = true
	out["occupied_file"] = occupied
	out["durability"] = publicationDurability()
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

	info, err := os.Stat(wasmPath)
	if err != nil {
		return err
	}
	if info.Size() > 16<<20 {
		return fmt.Errorf("guest exceeds the 16 MiB probe artifact limit")
	}
	wasmBytes, err := os.ReadFile(wasmPath)
	if err != nil {
		return err
	}
	wasmOut["guest_sha256"] = fmt.Sprintf("%x", sha256.Sum256(wasmBytes))
	wasmOut["guest_bytes"] = len(wasmBytes)
	compiled, err := wasmRuntime.CompileModule(ctx, wasmBytes)
	if err != nil {
		return err
	}

	call := func(request []byte, timeout time.Duration) ([]byte, time.Duration, error) {
		stdout := probeBuffer{limit: 64 << 10}
		stderr := probeBuffer{limit: 8 << 10}
		mu.Lock()
		clear(handles)
		mu.Unlock()
		defer func() {
			mu.Lock()
			clear(handles)
			mu.Unlock()
		}()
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
		if stdout.exceeded || stderr.exceeded {
			return nil, elapsed, fmt.Errorf("probe guest exceeded stdout/stderr byte budget")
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
		ABI          string `json:"abi"`
		InvocationID string `json:"invocation_id"`
		OK           bool   `json:"ok"`
		Result       struct {
			ValueText string `json:"value_text"`
			QueryRows string `json:"query_rows"`
		} `json:"result"`
	}
	if err := json.Unmarshal(response, &parsed); err != nil {
		return err
	}
	wasmOut["ok"] = parsed.OK && parsed.ABI == "processor/v1" && parsed.InvocationID == "arm64-ok" &&
		parsed.Result.ValueText == "42" && parsed.Result.QueryRows == "42"
	wasmOut["value_text"] = parsed.Result.ValueText
	wasmOut["elapsed_ms"] = elapsed.Milliseconds()
	if !wasmOut["ok"].(bool) {
		return fmt.Errorf("unexpected guest result: %s", string(response))
	}

	slowRequest := []byte(`{"abi":"processor/v1","invocation_id":"arm64-cancel","provider":{"id":"example.normalizer","release":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","generation":"gen-1"},"contract":{"id":"example.normalize","version":"1.0.0"},"binding_revision":"7","config_revision":"3","input":{"value":1,"fault":"blocking_query"},"snapshot":{"document_revision":"12"},"config":{}}`)
	_, elapsed, err = call(slowRequest, 250*time.Millisecond)
	mu.Lock()
	remainingHandles := len(handles)
	mu.Unlock()
	cancelOut["ok"] = isDeadline(err) && elapsed >= 150*time.Millisecond && elapsed < 1500*time.Millisecond && remainingHandles == 0
	cancelOut["elapsed_ms"] = elapsed.Milliseconds()
	cancelOut["remaining_handles"] = remainingHandles
	cancelOut["budget_ms"] = 1500
	if err != nil {
		cancelOut["error"] = err.Error()
	} else {
		cancelOut["error"] = "guest call completed instead of being cancelled"
	}
	return nil
}

type probeBuffer struct {
	buffer   bytes.Buffer
	limit    int
	exceeded bool
}

func (buffer *probeBuffer) Len() int       { return buffer.buffer.Len() }
func (buffer *probeBuffer) Bytes() []byte  { return buffer.buffer.Bytes() }
func (buffer *probeBuffer) String() string { return buffer.buffer.String() }

func (buffer *probeBuffer) Write(data []byte) (int, error) {
	if buffer.exceeded || len(data) > buffer.limit-buffer.Len() {
		buffer.exceeded = true
		return 0, fmt.Errorf("probe buffer limit exceeded")
	}
	return buffer.buffer.Write(data)
}

func isDeadline(err error) bool {
	if err == nil {
		return false
	}
	return errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "context deadline exceeded")
}
