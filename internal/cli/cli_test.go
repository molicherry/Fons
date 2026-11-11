package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fons.dev/fons/internal/app"
	"fons.dev/fons/internal/control"
	"fons.dev/fons/internal/controlwire"
	"fons.dev/fons/internal/fault"
)

func response(t *testing.T, out *bytes.Buffer) controlwire.Response {
	t.Helper()
	var r controlwire.Response
	d := json.NewDecoder(out)
	if err := d.Decode(&r); err != nil {
		t.Fatalf("response: %v; output=%q", err, out.String())
	}
	var extra any
	if err := d.Decode(&extra); err != io.EOF {
		t.Fatalf("stdout contains another JSON value: %v", err)
	}
	if r.Protocol != "fons-control/v1" || r.RequestID == "" {
		t.Fatalf("invalid envelope: %+v", r)
	}
	if r.OK && (r.Error != nil || len(r.Result) == 0) {
		t.Fatalf("success invariant: %+v", r)
	}
	if !r.OK && (r.Error == nil || string(r.Result) != "null") {
		t.Fatalf("error invariant: %+v", r)
	}
	return r
}

func TestUsageErrorsCannotTouchBackend(t *testing.T) {
	cases := [][]string{
		{}, {"unknown"}, {"status", "extra"}, {"status", "--module"},
		{"status", "--module", "x", "--module", "x"}, {"status", "--config", "a", "--config", "b"},
		{"status", "--json", "--json"}, {"status", "--json=true"}, {"doctor", "--module", "x"},
		{"start", "--recovery=true"}, {"start", "--offline"}, {"init", "--app-id", "app", "--database", "sqlite"},
		{"init", "--app-id", "app", "--database", "pg", "--location", "a"},
		{"stop", "--timeout-ms", "0"}, {"stop", "--timeout-ms", "01"}, {"stop", "--timeout-ms", "60001"},
		{"stop", "--timeout-ms", "-1"}, {"stop", "--timeout-ms", "1.0"}, {"stop", "--timeout-ms", "+2"},
		{"module", "preview", "--module", "x", "--desired", "enabled"},
		{"module", "set", "--module", "x", "--desired", "disabled", "--expected-revision", "1"},
		{"module", "set", "--module", "x", "--desired", "disabled", "--expected-revision", "0", "--operation-id", "op"},
		{"command", "invoke", "--command", "x", "--contract-version", "1.0.0", "--input", "-"},
		{"command", "result", "--command", "x", "--operation-id", "op", "--input", "-", "--contract-version", "1.0.0"},
		{"status", "--module", "x\x00y"},
		{"database", "backup", "--out", "backup"},
		{"database", "backup", "--out", "backup", "--operation-id", "op", "--offline"},
		{"database", "restore", "--bundle", "backup"},
	}
	for _, args := range cases {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			calls := 0
			b := backend{
				initialize: func(context.Context, string, app.Config) error { calls++; return nil },
				run:        func(context.Context, string, bool) error { calls++; return nil },
				request: func(context.Context, string, string, any) (controlwire.Response, error) {
					calls++
					return success(nil), nil
				},
				migrateOffline: func(context.Context, string, string, string, string) (control.Operation, error) {
					calls++
					return control.Operation{}, nil
				},
			}
			var out, diag bytes.Buffer
			args = append(append([]string{}, args...), "--json")
			if code := run(context.Background(), args, strings.NewReader(`{"record_id":"r"}`), &out, &diag, b); code != 2 {
				t.Fatalf("exit %d, out=%s err=%s", code, &out, &diag)
			}
			if calls != 0 {
				t.Fatalf("invalid usage reached backend %d times", calls)
			}
			if got := response(t, &out); got.Error.Code != "INVALID_ARGUMENT" {
				t.Fatalf("error: %+v", got.Error)
			}
		})
	}
}

func TestInputRejectsAmbiguityBeforeRPC(t *testing.T) {
	inputs := []string{`{"record_id":"r","record_id":"other"}`, `{"a":{"text":"x","text":"y"}}`,
		`{"text":"\ud800"}`, `{"text":"\udfff"}`, `{"count":9007199254740992}`, `{"count":1.0}`,
		`{"text":"` + string([]byte{0xff}) + `"}`, `{}`, `null`, `[]`, `{} {}`,
		`{"text":"` + strings.Repeat("a", maxInput) + `"}`,
	}
	for i, input := range inputs {
		if input == `{}` {
			continue
		} // Structural command validation belongs to its owner.
		t.Run(string(rune('A'+i)), func(t *testing.T) {
			calls := 0
			b := backend{request: func(context.Context, string, string, any) (controlwire.Response, error) {
				calls++
				return success(nil), nil
			}}
			var out, diag bytes.Buffer
			code := run(context.Background(), []string{"command", "window", "--command", "example.transform.put", "--contract-version", "1.0.0", "--input", "-", "--json"}, strings.NewReader(input), &out, &diag, b)
			if code != 2 || calls != 0 {
				t.Fatalf("exit=%d calls=%d stdout=%s", code, calls, &out)
			}
			response(t, &out)
		})
	}
}

func TestCLICommandMappingAndInputSources(t *testing.T) {
	dir := t.TempDir()
	inputPath := filepath.Join(dir, "input.json")
	if err := os.WriteFile(inputPath, []byte(" {\n\"record_id\":\"r-1\"} \n"), 0600); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		args   []string
		method string
		want   map[string]any
	}{
		{[]string{"status", "--module", "example.transform"}, "host.status", map[string]any{"module_id": "example.transform"}},
		{[]string{"doctor"}, "host.doctor", map[string]any{}},
		{[]string{"stop", "--timeout-ms", "5000"}, "host.stop", map[string]any{"timeout_ms": "5000"}},
		{[]string{"module", "preview", "--module", "example.transform", "--desired", "disabled"}, "module.preview", map[string]any{"module_id": "example.transform", "desired": "disabled"}},
		{[]string{"module", "set", "--module", "example.transform", "--desired", "enabled", "--expected-revision", "1", "--operation-id", "management-1"}, "module.set", map[string]any{"module_id": "example.transform", "desired": "enabled", "expected_revision": "1", "operation_id": "management-1"}},
		{[]string{"operation", "get", "--operation-id", "management-1"}, "operation.get", map[string]any{"operation_id": "management-1"}},
		{[]string{"command", "window", "--command", "example.transform.put", "--contract-version", "1.0.0", "--input", inputPath}, "command.window", map[string]any{"command_id": "example.transform.put", "contract_version": "1.0.0", "input": map[string]any{"record_id": "r-1"}}},
		{[]string{"command", "invoke", "--command", "example.transform.put", "--contract-version", "1.0.0", "--operation-id", "op", "--input", "-"}, "command.invoke", map[string]any{"command_id": "example.transform.put", "contract_version": "1.0.0", "operation_id": "op", "input": map[string]any{"record_id": "r-1"}}},
		{[]string{"command", "result", "--command", "example.transform.put", "--operation-id", "op", "--input", inputPath}, "command.result", map[string]any{"command_id": "example.transform.put", "operation_id": "op", "target": map[string]any{"record_id": "r-1"}}},
		{[]string{"query", "invoke", "--query", "example.transform.get", "--contract-version", "1.0.0", "--input", "-"}, "query.invoke", map[string]any{"query_id": "example.transform.get", "contract_version": "1.0.0", "input": map[string]any{"record_id": "r-1"}}},
		{[]string{"database", "migrate", "--source", "primary", "--owner", "example.transform", "--operation-id", "migrate-1"}, "database.migrate", map[string]any{"source_id": "primary", "owner": "example.transform", "operation_id": "migrate-1"}},
	}
	for _, tc := range cases {
		t.Run(tc.method, func(t *testing.T) {
			calls := 0
			b := backend{request: func(_ context.Context, config, method string, params any) (controlwire.Response, error) {
				calls++
				if config != "chosen.json" || method != tc.method {
					t.Fatalf("config=%q method=%q", config, method)
				}
				got, _ := json.Marshal(params)
				want, _ := json.Marshal(tc.want)
				if string(got) != string(want) {
					t.Fatalf("params %s want %s", got, want)
				}
				return success(map[string]any{"state": "succeeded"}), nil
			}}
			args := append([]string{"--config", "chosen.json"}, tc.args...)
			args = append(args, "--json")
			var out, diag bytes.Buffer
			if code := run(context.Background(), args, strings.NewReader(`{"record_id":"r-1"}`), &out, &diag, b); code != 0 {
				t.Fatalf("exit=%d stdout=%s stderr=%s", code, &out, &diag)
			}
			if calls != 1 {
				t.Fatalf("calls=%d", calls)
			}
			response(t, &out)
		})
	}
}

func TestBootstrapAndOfflineActions(t *testing.T) {
	var gotConfig app.Config
	var gotRecovery bool
	var gotMigration []string
	var gotBackup []string
	var gotRestore []string
	var chosen string
	b := backend{
		initialize: func(_ context.Context, path string, config app.Config) error {
			chosen = path
			gotConfig = config
			return nil
		},
		run: func(_ context.Context, path string, recovery bool) error {
			chosen = path
			gotRecovery = recovery
			return nil
		},
		migrateOffline: func(_ context.Context, path, source, owner, id string) (control.Operation, error) {
			chosen = path
			gotMigration = []string{source, owner, id}
			return control.Operation{OperationID: id, State: "succeeded", Effective: true}, nil
		},
		backupOffline: func(_ context.Context, path, out, id string) error {
			chosen = path
			gotBackup = []string{out, id}
			return nil
		},
		restore: func(_ context.Context, bundle, path, location string) error {
			chosen = path
			gotRestore = []string{bundle, location}
			return nil
		},
	}
	for _, args := range [][]string{
		{"init", "--app-id", "my-app", "--database", "sqlite", "--location", "data.db"},
		{"start", "--recovery"},
		{"database", "migrate", "--source", "primary", "--owner", "example.transform", "--operation-id", "m1", "--offline"},
		{"database", "backup", "--out", "backup-dir", "--operation-id", "backup-1"},
		{"database", "restore", "--bundle", "backup-dir", "--location", "restored.db"},
	} {
		var out, diag bytes.Buffer
		args = append(args, "--config=choice.json", "--json")
		if code := run(context.Background(), args, strings.NewReader(""), &out, &diag, b); code != 0 {
			t.Fatalf("exit=%d stdout=%s stderr=%s", code, &out, &diag)
		}
		response(t, &out)
	}
	if chosen != "choice.json" || gotConfig.AppID != "my-app" || gotConfig.Version != "fons-bootstrap/v1" || gotConfig.Location != "data.db" || !gotRecovery {
		t.Fatalf("chosen=%q config=%+v recovery=%v", chosen, gotConfig, gotRecovery)
	}
	if strings.Join(gotMigration, ",") != "primary,example.transform,m1" {
		t.Fatalf("migration=%v", gotMigration)
	}
	if strings.Join(gotBackup, ",") != "backup-dir,backup-1" || strings.Join(gotRestore, ",") != "backup-dir,restored.db" {
		t.Fatalf("backup=%v restore=%v", gotBackup, gotRestore)
	}
}

func TestNewIDIsExplicitAndNeverInvokesBusiness(t *testing.T) {
	var ids []string
	for range 2 {
		calls := 0
		b := backend{request: func(_ context.Context, _ string, method string, _ any) (controlwire.Response, error) {
			calls++
			if method != "command.window" {
				t.Fatalf("unexpected effect method %q", method)
			}
			return success(map[string]any{"window_epoch": "0123456789abcdef0123456789abcdef", "now_ms": "1793966400000"}), nil
		}}
		var out, diag bytes.Buffer
		args := []string{"command", "new-id", "--command", "example.transform.put", "--contract-version", "1.0.0", "--input", "-", "--json"}
		if code := run(context.Background(), args, strings.NewReader(`{"record_id":"r-1"}`), &out, &diag, b); code != 0 {
			t.Fatalf("exit=%d stdout=%s", code, &out)
		}
		if calls != 1 {
			t.Fatalf("calls=%d", calls)
		}
		r := response(t, &out)
		var result struct {
			ID string `json:"operation_id"`
		}
		if err := json.Unmarshal(r.Result, &result); err != nil {
			t.Fatal(err)
		}
		if len(result.ID) != 79 || !strings.HasPrefix(result.ID, "0123456789abcdef0123456789abcdef.1793966400000.") {
			t.Fatalf("invalid operation ID %q", result.ID)
		}
		ids = append(ids, result.ID)
	}
	if ids[0] == ids[1] {
		t.Fatal("explicit new operations reused a nonce")
	}
}

func TestPublicExitCodesAndRedaction(t *testing.T) {
	cases := map[string]int{"INVALID_ARGUMENT": 2, "UNSUPPORTED_VERSION": 2, "FORBIDDEN": 3, "UNAUTHENTICATED": 3, "CONFLICT": 4, "STALE_PLAN": 4, "NOT_READY": 5, "OWNERSHIP_LOST": 5, "DEPENDENCY_BLOCKED": 5, "COMMIT_UNKNOWN": 6, "INTERNAL": 1}
	for code, want := range cases {
		t.Run(code, func(t *testing.T) {
			b := backend{request: func(context.Context, string, string, any) (controlwire.Response, error) {
				return controlwire.Response{Protocol: "fons-control/v1", RequestID: "server-request", Error: fault.New(code, "test")}, nil
			}}
			var out, diag bytes.Buffer
			if exit := run(context.Background(), []string{"status", "--json"}, nil, &out, &diag, b); exit != want {
				t.Fatalf("exit=%d want=%d", exit, want)
			}
			response(t, &out)
		})
	}
	secret := "PASSWORD_MUST_NOT_APPEAR"
	b := backend{request: func(context.Context, string, string, any) (controlwire.Response, error) {
		return controlwire.Response{}, errors.New(secret)
	}}
	var out, diag bytes.Buffer
	if code := run(context.Background(), []string{"status", "--json"}, nil, &out, &diag, b); code != 1 {
		t.Fatalf("exit %d", code)
	}
	if strings.Contains(out.String()+diag.String(), secret) {
		t.Fatal("raw local error leaked")
	}
	response(t, &out)
}

func TestWaitTimeoutPreservesAcceptedOperation(t *testing.T) {
	calls := 0
	b := backend{request: func(_ context.Context, _ string, _ string, _ any) (controlwire.Response, error) {
		calls++
		return success(map[string]any{"operation_id": "management-1", "state": "running", "effective": false}), nil
	}}
	var out, diag bytes.Buffer
	args := []string{"module", "set", "--module", "example.transform", "--desired", "disabled", "--expected-revision", "1", "--operation-id", "management-1", "--wait-ms", "1", "--json"}
	if code := run(context.Background(), args, nil, &out, &diag, b); code != 6 {
		t.Fatalf("exit=%d stdout=%s", code, &out)
	}
	r := response(t, &out)
	if !r.OK || !bytes.Contains(r.Result, []byte(`"state":"running"`)) {
		t.Fatalf("wait fabricated outcome %+v", r)
	}
	if calls != 1 {
		t.Fatalf("wait created more operations: %d", calls)
	}
}

func TestWaitQueriesOriginalOperationWithoutExtendingDeadline(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	deadline, _ := ctx.Deadline()
	polls := 0
	b := backend{request: func(callCtx context.Context, _ string, method string, params any) (controlwire.Response, error) {
		if method == "module.set" {
			return success(map[string]any{"state": "running"}), nil
		}
		if method != "operation.get" {
			t.Fatalf("unexpected request %s", method)
		}
		if params.(map[string]any)["operation_id"] != "management-1" {
			t.Fatal("wait changed operation ID")
		}
		gotDeadline, ok := callCtx.Deadline()
		if !ok || gotDeadline.After(deadline) {
			t.Fatal("wait extended upstream deadline")
		}
		polls++
		return success(map[string]any{"state": "succeeded", "effective": true}), nil
	}}
	var out, diag bytes.Buffer
	args := []string{"module", "set", "--module", "example.transform", "--desired", "disabled", "--expected-revision", "1", "--operation-id", "management-1", "--wait-ms", "500", "--json"}
	if code := run(ctx, args, nil, &out, &diag, b); code != 0 {
		t.Fatalf("exit=%d stdout=%s", code, &out)
	}
	if polls != 1 {
		t.Fatalf("polls=%d", polls)
	}
	response(t, &out)
}

func TestWaitSocketDeadlineDoesNotImplyOperationFailure(t *testing.T) {
	b := backend{request: func(ctx context.Context, _ string, method string, _ any) (controlwire.Response, error) {
		if method == "module.set" {
			return success(map[string]any{"state": "running", "operation_id": "management-1"}), nil
		}
		<-ctx.Done()
		// A socket deadline commonly returns os.ErrDeadlineExceeded rather than
		// wrapping context.DeadlineExceeded.
		return controlwire.Response{}, os.ErrDeadlineExceeded
	}}
	var out, diag bytes.Buffer
	args := []string{"module", "set", "--module", "example.transform", "--desired", "disabled", "--expected-revision", "1", "--operation-id", "management-1", "--wait-ms", "40", "--json"}
	if code := run(context.Background(), args, nil, &out, &diag, b); code != 6 {
		t.Fatalf("exit=%d stdout=%s", code, &out)
	}
	r := response(t, &out)
	if !r.OK || !bytes.Contains(r.Result, []byte(`"state":"running"`)) {
		t.Fatalf("poll timeout fabricated failure: %+v", r)
	}
}
