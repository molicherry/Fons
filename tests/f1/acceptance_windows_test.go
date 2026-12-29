//go:build windows

package f1_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"fons.dev/fons/internal/controlwire"
	"fons.dev/fons/internal/local"
	"fons.dev/fons/internal/storage/sqlite"
	_ "modernc.org/sqlite"
)

// These are native Windows acceptance cases, not a cross-compilation proxy.
// The Linux performance workload remains a separate scope and artifact.
func TestF1WindowsNativeAcceptance(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(t.TempDir(), "fons.exe")
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	build := exec.CommandContext(ctx, filepath.Join(runtime.GOROOT(), "bin", "go.exe"), "build", "-o", binary, "./cmd/fons")
	build.Dir = root
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build native CLI: %v\n%s", err, output)
	}
	t.Run("workflow_restart_exclusion_and_stop", func(t *testing.T) { winWorkflow(t, newWinFixture(t, binary)) })
	t.Run("pipe_frame_boundaries_have_no_effects", func(t *testing.T) { winFrames(t, newWinFixture(t, binary)) })
}

type winFixture struct {
	t                        *testing.T
	binary, config, database string
}

type winHost struct {
	cmd  *exec.Cmd
	done chan error
	log  string
}

type winStatus struct {
	State      string `json:"state"`
	HostEpoch  string `json:"host_epoch"`
	Generation string `json:"generation"`
}

func newWinFixture(t *testing.T, binary string) *winFixture {
	t.Helper()
	dir := t.TempDir()
	f := &winFixture{t: t, binary: binary, config: filepath.Join(dir, "fons.json"), database: filepath.Join(dir, "app.sqlite")}
	f.must(0, "", "init", "--app-id", "windows-acceptance", "--database", "sqlite", "--location", f.database)
	return f
}

func (f *winFixture) cli(input string, args ...string) (controlwire.Response, int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	args = append(append([]string{}, args...), "--config", f.config, "--json")
	cmd := exec.CommandContext(ctx, f.binary, args...)
	cmd.Stdin = strings.NewReader(input)
	var out, diag bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &diag
	err := cmd.Run()
	code := 0
	if err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			return controlwire.Response{}, -1, err
		}
		code = exit.ExitCode()
	}
	var response controlwire.Response
	d := json.NewDecoder(&out)
	if err := d.Decode(&response); err != nil {
		return response, code, fmt.Errorf("invalid CLI response: %w; stderr=%s", err, &diag)
	}
	var extra any
	if err := d.Decode(&extra); err != io.EOF {
		return response, code, fmt.Errorf("trailing CLI output: %v", err)
	}
	if response.Protocol != controlwire.Protocol || response.RequestID == "" || response.OK == (response.Error != nil) {
		return response, code, errors.New("invalid CLI envelope")
	}
	return response, code, nil
}

func (f *winFixture) must(want int, input string, args ...string) controlwire.Response {
	f.t.Helper()
	r, code, err := f.cli(input, args...)
	if err != nil || code != want {
		f.t.Fatalf("CLI %v: exit=%d want=%d err=%v response=%+v", args, code, want, err, r)
	}
	return r
}

func winDecode[T any](t *testing.T, raw json.RawMessage) T {
	t.Helper()
	var value T
	if err := json.Unmarshal(raw, &value); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
	return value
}

func (f *winFixture) start() (*winHost, winStatus) {
	f.t.Helper()
	logFile, err := os.CreateTemp(filepath.Dir(f.config), "host-*.log")
	if err != nil {
		f.t.Fatal(err)
	}
	cmd := exec.Command(f.binary, "start", "--config", f.config, "--json")
	cmd.Stdout, cmd.Stderr = logFile, logFile
	if err := cmd.Start(); err != nil {
		_ = logFile.Close()
		f.t.Fatal(err)
	}
	h := &winHost{cmd: cmd, done: make(chan error, 1), log: logFile.Name()}
	go func() { err := cmd.Wait(); _ = logFile.Close(); h.done <- err; close(h.done) }()
	f.t.Cleanup(func() {
		_ = cmd.Process.Kill()
		select {
		case <-h.done:
		case <-time.After(5 * time.Second):
			f.t.Errorf("Windows Host did not exit during cleanup")
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		r, code, err := f.cli("", "status")
		if err == nil && code == 0 && r.OK {
			s := winDecode[winStatus](f.t, r.Result)
			if s.State == "ready" {
				return h, s
			}
		}
		select {
		case err := <-h.done:
			data, _ := os.ReadFile(h.log)
			f.t.Fatalf("Windows Host exited before readiness: %v\n%s", err, data)
		case <-ctx.Done():
			f.t.Fatal("Windows Host never reached ready")
		case <-ticker.C:
		}
	}
}

func (f *winFixture) stop(h *winHost) {
	f.t.Helper()
	r := f.must(0, "", "stop", "--timeout-ms", "3000")
	ack := winDecode[struct {
		Accepted  bool   `json:"accepted"`
		Effective bool   `json:"effective"`
		State     string `json:"state"`
	}](f.t, r.Result)
	if !ack.Accepted || ack.Effective || ack.State != "stopping" {
		f.t.Fatalf("incorrect stop acknowledgement: %+v", ack)
	}
	select {
	case err := <-h.done:
		if err != nil {
			data, _ := os.ReadFile(h.log)
			f.t.Fatalf("Windows Host stop failed: %v\n%s", err, data)
		}
	case <-time.After(8 * time.Second):
		f.t.Fatal("stop accepted but Windows Host did not exit")
	}
	lock, err := local.Acquire(f.database)
	if err != nil {
		f.t.Fatalf("stopped Windows Host retained instance lock: %v", err)
	}
	if err := lock.Close(); err != nil {
		f.t.Fatal(err)
	}
}

func (f *winFixture) counts() (records, receipts int, selection int64) {
	f.t.Helper()
	u := sqlite.FileURL(f.database)
	u.RawQuery = "mode=ro&_pragma=busy_timeout(1000)"
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		f.t.Fatal(err)
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	for query, destination := range map[string]*int{
		"SELECT count(*) FROM example_transform_records": &records,
		"SELECT count(*) FROM fons_command_receipts":     &receipts,
	} {
		if err := db.QueryRowContext(ctx, query).Scan(destination); err != nil {
			f.t.Fatal(err)
		}
	}
	if err := db.QueryRowContext(ctx, "SELECT revision FROM module_selections WHERE module_id='example.transform'").Scan(&selection); err != nil {
		f.t.Fatal(err)
	}
	return
}

func winWorkflow(t *testing.T, f *winFixture) {
	h, first := f.start()
	for _, args := range [][]string{
		{"start"},
		{"database", "migrate", "--source", "primary", "--owner", "example.transform", "--operation-id", "offline-owned", "--offline"},
	} {
		r := f.must(5, "", args...)
		if r.OK || r.Error == nil || r.Error.Code != "NOT_READY" {
			t.Fatalf("owned store accepted second writer: %+v", r)
		}
	}
	const input = `{"record_id":"r-1","expected_revision":"0","text":"  ab中 c  "}`
	idResult := f.must(0, input, "command", "new-id", "--command", "example.transform.put", "--contract-version", "1.0.0", "--input", "-")
	id := winDecode[struct {
		OperationID string `json:"operation_id"`
	}](t, idResult.Result).OperationID
	if len(id) != 79 {
		t.Fatalf("invalid operation ID: %q", id)
	}
	args := []string{"command", "invoke", "--command", "example.transform.put", "--contract-version", "1.0.0", "--operation-id", id, "--input", "-"}
	for i := 0; i < 2; i++ {
		r := f.must(0, input, args...)
		result := winDecode[struct {
			Outcome string `json:"outcome"`
			Value   struct {
				Text     string `json:"text"`
				Revision string `json:"revision"`
			} `json:"value"`
		}](t, r.Result)
		if result.Outcome != "succeeded" || result.Value.Text != "AB中 C" || result.Value.Revision != "1" {
			t.Fatalf("incorrect native result/replay: %+v", result)
		}
	}
	if r, receipts, _ := f.counts(); r != 1 || receipts != 1 {
		t.Fatalf("native replay duplicated effects: %d/%d", r, receipts)
	}
	f.stop(h)
	h, second := f.start()
	if second.HostEpoch == first.HostEpoch || second.Generation == first.Generation || second.HostEpoch == "" || second.Generation == "" {
		t.Fatalf("restart reused ownership/runtime identity: first=%+v second=%+v", first, second)
	}
	query := f.must(0, `{"record_id":"r-1"}`, "query", "invoke", "--query", "example.transform.get", "--contract-version", "1.0.0", "--input", "-")
	row := winDecode[struct {
		Text     string `json:"text"`
		Revision string `json:"revision"`
	}](t, query.Result)
	if row.Text != "AB中 C" || row.Revision != "1" {
		t.Fatalf("restart lost committed fact: %+v", row)
	}
	f.must(0, `{"record_id":"r-1"}`, "command", "result", "--command", "example.transform.put", "--operation-id", id, "--input", "-")
	f.stop(h)
}

func winFrames(t *testing.T, f *winFixture) {
	h, _ := f.start()
	defer f.stop(h)
	valid := []byte(`{"protocol":"fons-control/v1","request_id":"native-frame","method":"host.status","params":{}}`)
	callFrame := func(body []byte) (controlwire.Response, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		conn, err := local.Dial(ctx, f.database)
		if err != nil {
			return controlwire.Response{}, err
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(8 * time.Second))
		if err := controlwire.WriteFrame(conn, body); err != nil {
			return controlwire.Response{}, err
		}
		data, err := controlwire.ReadFrame(conn)
		if err != nil {
			return controlwire.Response{}, err
		}
		var response controlwire.Response
		if err := json.Unmarshal(data, &response); err != nil {
			return response, err
		}
		// A response terminates the connection; no second request/session exists.
		var extra [1]byte
		if n, err := conn.Read(extra[:]); n != 0 || err == nil {
			return response, errors.New("pipe did not close after one response")
		}
		return response, nil
	}
	t.Run("exact_1_MiB_positive_control", func(t *testing.T) {
		body := append(bytes.Clone(valid), bytes.Repeat([]byte{' '}, controlwire.MaxFrame-len(valid))...)
		if len(body) != controlwire.MaxFrame {
			t.Fatal("incorrect positive boundary")
		}
		response, err := callFrame(body)
		if err != nil || !response.OK {
			t.Fatalf("exact-boundary valid pipe request rejected: %+v %v", response, err)
		}
	})
	for _, tc := range []struct{ name, body, code string }{
		{"incompatible_version", `{"protocol":"fons-control/v0","request_id":"bad-version","method":"host.status","params":{}}`, "UNSUPPORTED_VERSION"},
		{"duplicate_key", `{"protocol":"fons-control/v1","request_id":"bad-duplicate","method":"host.status","method":"module.set","params":{"module_id":"example.transform","desired":"disabled","expected_revision":"1","operation_id":"malformed-disable"}}`, "INVALID_ARGUMENT"},
		{"invalid_utf8", string(append(bytes.Clone(valid[:len(valid)-1]), 0xff, '}')), ""},
		{"trailing_json", string(valid) + `{}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response, err := callFrame([]byte(tc.body))
			if tc.code != "" {
				if err != nil || response.OK || response.Error == nil || response.Error.Code != tc.code {
					t.Fatalf("malformed request response=%+v err=%v want=%s", response, err, tc.code)
				}
			} else if err == nil && response.OK {
				t.Fatalf("malformed request executed: %+v", response)
			}
		})
	}
	for _, tc := range []struct {
		name string
		data []byte
	}{
		{"truncated_header", []byte{0, 0}},
		{"truncated_body", []byte{0, 0, 0, 100, '{'}},
		{"zero_length", []byte{0, 0, 0, 0}},
		{"oversized_length", binary.BigEndian.AppendUint32(nil, controlwire.MaxFrame+1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			conn, err := local.Dial(ctx, f.database)
			if err != nil {
				t.Fatal(err)
			}
			_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
			if _, err := conn.Write(tc.data); err != nil {
				_ = conn.Close()
				t.Fatal(err)
			}
			// Byte pipes do not offer half-close. Closing after the incomplete
			// bytes gives the server real EOF without an artificial sleep.
			if err := conn.Close(); err != nil {
				t.Fatal(err)
			}
		})
	}
	if records, receipts, revision := f.counts(); records != 0 || receipts != 0 || revision != 1 {
		t.Fatalf("malformed frames changed durable state: records=%d receipts=%d revision=%d", records, receipts, revision)
	}
	response, err := callFrame(valid)
	if err != nil || !response.OK {
		t.Fatalf("pipe did not recover after rejected frames: %+v %v", response, err)
	}
}
