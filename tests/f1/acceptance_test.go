//go:build linux

// Package f1_test exercises the installed CLI and a real foreground Host. It
// observes SQLite through read-only connections; no test calls Host internals.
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
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"fons.dev/fons/internal/local"
	"fons.dev/fons/internal/storage/sqlite"
	_ "modernc.org/sqlite"
)

const commandID = "example.transform.put"

type envelope struct {
	Protocol  string          `json:"protocol"`
	RequestID string          `json:"request_id"`
	OK        bool            `json:"ok"`
	Result    json.RawMessage `json:"result"`
	Error     *struct {
		Code  string `json:"code"`
		Retry string `json:"retry"`
	} `json:"error"`
}

type cliResult struct {
	response envelope
	code     int
	err      error
	output   string
}

type hostProcess struct {
	cmd    *exec.Cmd
	done   chan struct{}
	err    error
	log    string
	cancel context.CancelFunc
}

type fixture struct {
	t        *testing.T
	binary   string
	dir      string
	config   string
	database string
	sequence int
}

type hostStatus struct {
	State      string `json:"state"`
	Recovery   bool   `json:"recovery"`
	Epoch      string `json:"host_epoch"`
	Generation string `json:"generation"`
	Modules    []struct {
		ID          string `json:"module_id"`
		Desired     string `json:"desired"`
		Revision    string `json:"revision"`
		Observation *struct {
			Epoch      string `json:"host_epoch"`
			Generation string `json:"generation"`
			State      string `json:"state"`
		} `json:"observation"`
	} `json:"modules"`
}

type record struct {
	RecordID string `json:"record_id"`
	Text     string `json:"text"`
	Revision string `json:"revision"`
}

type commandResult struct {
	OperationID string `json:"operation_id"`
	Outcome     string `json:"outcome"`
	Value       record `json:"value"`
}

func TestF1ProcessAcceptance(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(t.TempDir(), "fons")
	buildCtx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	build := exec.CommandContext(buildCtx, filepath.Join(runtime.GOROOT(), "bin", "go"), "build", "-o", binary, "./cmd/fons")
	build.Dir = root
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build CLI: %v\n%s", err, output)
	}
	t.Run("workflow_receipts_conflict_crash_reconcile", func(t *testing.T) { testWorkflow(t, newFixture(t, binary)) })
	t.Run("fixed_slot_exclusion_and_recovery", func(t *testing.T) { testExclusionAndRecovery(t, newFixture(t, binary)) })
	t.Run("module_CAS_desired_observed_and_replay", func(t *testing.T) { testModules(t, newFixture(t, binary)) })
	t.Run("malformed_frames_have_no_effects", func(t *testing.T) { testMalformedFrames(t, newFixture(t, binary)) })
}

func newFixture(t *testing.T, binary string) *fixture {
	t.Helper()
	// Keep the default short enough for the Unix socket. CI may supply a
	// private parent on a separate local volume for the SQLite workload.
	parent := os.Getenv("FONS_F1_DATA_DIR")
	if parent == "" {
		parent = "/tmp"
	}
	if !filepath.IsAbs(parent) {
		t.Fatal("FONS_F1_DATA_DIR must be absolute")
	}
	dir, err := os.MkdirTemp(parent, "f1-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	f := &fixture{t: t, binary: binary, dir: dir, config: filepath.Join(dir, "config.json"), database: filepath.Join(dir, "app.sqlite")}
	f.must(0, "", "init", "--app-id", "test-app", "--database", "sqlite", "--location", f.database)
	return f
}

func (f *fixture) cli(input string, args ...string) cliResult {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	args = append(append([]string{}, args...), "--config", f.config, "--json")
	cmd := exec.CommandContext(ctx, f.binary, args...)
	cmd.Stdin = strings.NewReader(input)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	out := cliResult{output: stdout.String() + stderr.String()}
	if err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			out.err = err
			return out
		}
		out.code = exit.ExitCode()
	}
	decoder := json.NewDecoder(&stdout)
	if err := decoder.Decode(&out.response); err != nil {
		out.err = fmt.Errorf("CLI did not emit a response document: %w", err)
		return out
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		out.err = fmt.Errorf("CLI emitted trailing output: %v", err)
	}
	if out.response.Protocol != "fons-control/v1" || out.response.RequestID == "" || out.response.OK == (out.response.Error != nil) {
		out.err = errors.New("invalid response envelope")
	}
	return out
}

func (f *fixture) must(code int, input string, args ...string) envelope {
	f.t.Helper()
	out := f.cli(input, args...)
	if out.err != nil || out.code != code {
		f.t.Fatalf("CLI %v: exit=%d want=%d err=%v\n%s", args, out.code, code, out.err, out.output)
	}
	return out.response
}

func decode[T any](t *testing.T, raw json.RawMessage) T {
	t.Helper()
	var value T
	if err := json.Unmarshal(raw, &value); err != nil {
		t.Fatalf("decode result %s: %v", raw, err)
	}
	return value
}

func expectCode(t *testing.T, response envelope, code string) {
	t.Helper()
	if response.OK || response.Error == nil || response.Error.Code != code {
		t.Fatalf("response error=%+v ok=%v, want %s", response.Error, response.OK, code)
	}
}

func (f *fixture) start(recovery bool) (*hostProcess, hostStatus) {
	f.t.Helper()
	f.sequence++
	logPath := filepath.Join(f.dir, fmt.Sprintf("host-%d.log", f.sequence))
	log, err := os.Create(logPath)
	if err != nil {
		f.t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	args := []string{"start", "--config", f.config, "--json"}
	if recovery {
		args = append(args, "--recovery")
	}
	cmd := exec.CommandContext(ctx, f.binary, args...)
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Start(); err != nil {
		cancel()
		_ = log.Close()
		f.t.Fatal(err)
	}
	p := &hostProcess{cmd: cmd, done: make(chan struct{}), log: logPath, cancel: cancel}
	go func() { p.err = cmd.Wait(); _ = log.Close(); close(p.done) }()
	f.t.Cleanup(func() {
		cancel()
		_ = cmd.Process.Kill()
		select {
		case <-p.done:
		case <-time.After(5 * time.Second):
			f.t.Errorf("Host pid=%d did not exit during cleanup", cmd.Process.Pid)
		}
	})
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		out := f.cli("", "status")
		if out.err == nil && out.code == 0 && out.response.OK {
			status := decode[hostStatus](f.t, out.response.Result)
			if status.State == "ready" && !recovery || status.State == "recovering" && recovery {
				return p, status
			}
		}
		select {
		case <-p.done:
			data, _ := os.ReadFile(logPath)
			f.t.Fatalf("Host exited before readiness: %v\n%s", p.err, data)
		case <-ctx.Done():
			f.t.Fatalf("Host did not reach readiness: %v", ctx.Err())
		case <-ticker.C:
		}
	}
}

func (f *fixture) stop(p *hostProcess) {
	f.t.Helper()
	r := f.must(0, "", "stop", "--timeout-ms", "3000")
	result := decode[struct {
		State     string `json:"state"`
		Accepted  bool   `json:"accepted"`
		Effective bool   `json:"effective"`
	}](f.t, r.Result)
	if result.State != "stopping" || !result.Accepted || result.Effective {
		f.t.Fatalf("stop must acknowledge acceptance separately: %+v", result)
	}
	select {
	case <-p.done:
		if p.err != nil {
			data, _ := os.ReadFile(p.log)
			f.t.Fatalf("Host failed during shutdown: %v\n%s", p.err, data)
		}
	case <-time.After(5 * time.Second):
		f.t.Fatal("accepted stop did not produce actual process exit")
	}
	p.cancel()
}

func (f *fixture) newID(input string) string {
	f.t.Helper()
	r := f.must(0, input, "command", "new-id", "--command", commandID, "--contract-version", "1.0.0", "--input", "-")
	id := decode[struct {
		OperationID string `json:"operation_id"`
		WindowEpoch string `json:"window_epoch"`
		IssuedAt    string `json:"issued_at"`
	}](f.t, r.Result)
	if len(id.OperationID) != 79 || !strings.HasPrefix(id.OperationID, id.WindowEpoch+"."+id.IssuedAt+".") {
		f.t.Fatalf("invalid explicit operation ID: %+v", id)
	}
	return id.OperationID
}

func invokeArgs(id string) []string {
	return []string{"command", "invoke", "--command", commandID, "--contract-version", "1.0.0", "--operation-id", id, "--input", "-"}
}

func (f *fixture) openReadOnly() *sql.DB {
	f.t.Helper()
	u := sqlite.FileURL(f.database)
	u.RawQuery = "mode=ro&_pragma=busy_timeout(1000)"
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		f.t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	return db
}

func (f *fixture) counts() (facts, receipts int) {
	f.t.Helper()
	db := f.openReadOnly()
	defer db.Close()
	if err := db.QueryRow(`SELECT count(*) FROM example_transform_records`).Scan(&facts); err != nil {
		f.t.Fatal(err)
	}
	if err := db.QueryRow(`SELECT count(*) FROM fons_command_receipts`).Scan(&receipts); err != nil {
		f.t.Fatal(err)
	}
	return
}

func (f *fixture) assertCounts(facts, receipts int) {
	f.t.Helper()
	gotFacts, gotReceipts := f.counts()
	if gotFacts != facts || gotReceipts != receipts {
		f.t.Fatalf("persistent facts=%d receipts=%d, want %d/%d", gotFacts, gotReceipts, facts, receipts)
	}
}

func testWorkflow(t *testing.T, f *fixture) {
	p, first := f.start(false)
	if first.Epoch == "" || first.Generation == "" {
		t.Fatalf("ready Host has no execution identity: %+v", first)
	}
	doctor := f.must(0, "", "doctor")
	if got := decode[map[string]any](t, doctor.Result); got["journal_mode"] != "wal" || got["synchronous"] != "FULL" || got["foreign_keys"] != true {
		t.Fatalf("unexpected durability inventory: %s", doctor.Result)
	}
	input := `{"record_id":"record","expected_revision":"0","text":"  ab中 c  "}`
	window := f.must(0, input, "command", "window", "--command", commandID, "--contract-version", "1.0.0", "--input", "-")
	metadata := decode[map[string]string](t, window.Result)
	if len(metadata["window_epoch"]) != 32 || metadata["contract_version"] != "1.0.0" || metadata["retry_window_ms"] != "86400000" {
		t.Fatalf("invalid retry window: %s", window.Result)
	}
	id := f.newID(input)
	if !strings.HasPrefix(id, metadata["window_epoch"]+".") {
		t.Fatal("new-id did not use the active window epoch")
	}
	created := decode[commandResult](t, f.must(0, input, invokeArgs(id)...).Result)
	if created.OperationID != id || created.Outcome != "succeeded" || created.Value != (record{"record", "AB中 C", "1"}) {
		t.Fatalf("normalization contract mismatch: %+v", created)
	}
	replayed := decode[commandResult](t, f.must(0, input, invokeArgs(id)...).Result)
	if replayed != created {
		t.Fatalf("receipt replay changed result: %+v != %+v", replayed, created)
	}
	f.assertCounts(1, 1)
	expectCode(t, f.must(4, strings.Replace(input, "ab中 c", "different", 1), invokeArgs(id)...), "CONFLICT")
	f.assertCounts(1, 1)

	updates := []string{`{"record_id":"record","expected_revision":"1","text":"first"}`, `{"record_id":"record","expected_revision":"1","text":"second"}`}
	ids := []string{f.newID(updates[0]), f.newID(updates[1])}
	start := make(chan struct{})
	results := make(chan cliResult, 2)
	for i := range updates {
		go func(i int) { <-start; results <- f.cli(updates[i], invokeArgs(ids[i])...) }(i)
	}
	close(start)
	successes, conflicts := 0, 0
	for range updates {
		out := <-results
		if out.err != nil {
			t.Fatal(out.err)
		}
		switch out.code {
		case 0:
			value := decode[commandResult](t, out.response.Result)
			if value.Value.Revision != "2" {
				t.Fatalf("unexpected successful CAS: %s", out.response.Result)
			}
			successes++
		case 4:
			expectCode(t, out.response, "CONFLICT")
			conflicts++
		default:
			t.Fatalf("concurrent update exit=%d: %s", out.code, out.output)
		}
	}
	if successes != 1 || conflicts != 1 {
		t.Fatalf("CAS results success=%d conflict=%d", successes, conflicts)
	}
	f.assertCounts(1, 2)
	target := `{"record_id":"record"}`
	original := decode[commandResult](t, f.must(0, target, "command", "result", "--command", commandID, "--operation-id", id, "--input", "-").Result)
	if original != created {
		t.Fatal("receipt query returned the updated record instead of original result")
	}
	latest := decode[record](t, f.must(0, target, "query", "invoke", "--query", "example.transform.get", "--contract-version", "1.0.0", "--input", "-").Result)
	if latest.Revision != "2" || latest.Text != "FIRST" && latest.Text != "SECOND" {
		t.Fatalf("query did not observe the unique CAS winner: %+v", latest)
	}

	// The client sends a complete command and loses the response. Wait for its
	// authoritative receipt, then kill the Host without graceful shutdown.
	lostInput := `{"record_id":"lost-response","expected_revision":"0","text":"once"}`
	lostID := f.newID(lostInput)
	f.sendWithoutResponse(lostID, lostInput)
	f.awaitReceipt(lostID)
	f.assertCounts(2, 3)
	if err := p.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-p.done:
		if p.err == nil {
			t.Fatal("SIGKILL unexpectedly reported graceful success")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("killed Host did not exit")
	}
	p.cancel()
	p, restarted := f.start(false)
	if restarted.Epoch == first.Epoch || restarted.Generation == first.Generation {
		t.Fatal("crash recovery reused an epoch or instance generation")
	}
	lostResult := decode[commandResult](t, f.must(0, `{"record_id":"lost-response"}`, "command", "result", "--command", commandID, "--operation-id", lostID, "--input", "-").Result)
	if lostResult.Value != (record{"lost-response", "ONCE", "1"}) {
		t.Fatalf("unknown client outcome did not reconcile to the actual receipt: %+v", lostResult)
	}
	f.must(0, lostInput, invokeArgs(lostID)...)
	f.assertCounts(2, 3)
	db := f.openReadOnly()
	var receiptEpoch string
	err := db.QueryRow(`SELECT host_epoch FROM fons_command_receipts WHERE operation_id=?`, lostID).Scan(&receiptEpoch)
	_ = db.Close()
	if err != nil || receiptEpoch != first.Epoch {
		t.Fatalf("replay replaced original receipt provenance: epoch=%q err=%v", receiptEpoch, err)
	}
	f.stop(p)
	p, afterStop := f.start(false)
	if afterStop.Epoch == restarted.Epoch || afterStop.Generation == restarted.Generation {
		t.Fatal("post-stop takeover reused execution identities")
	}
	f.stop(p)
}

func (f *fixture) awaitReceipt(operationID string) {
	f.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	db := f.openReadOnly()
	defer db.Close()
	for {
		var outcome string
		err := db.QueryRowContext(ctx, `SELECT outcome FROM fons_command_receipts WHERE operation_id=?`, operationID).Scan(&outcome)
		if err == nil {
			if outcome != "succeeded" {
				f.t.Fatalf("lost-response command was not successful: %s", outcome)
			}
			return
		}
		if !errors.Is(err, sql.ErrNoRows) {
			f.t.Fatal(err)
		}
		select {
		case <-ctx.Done():
			f.t.Fatal("lost-response command did not produce an authoritative receipt")
		case <-ticker.C:
		}
	}
}

func (f *fixture) sendWithoutResponse(id, input string) {
	f.t.Helper()
	conn, err := net.DialTimeout("unix", local.Endpoint(f.database), time.Second)
	if err != nil {
		f.t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetWriteDeadline(time.Now().Add(time.Second))
	data := []byte(fmt.Sprintf(`{"protocol":"fons-control/v1","request_id":"lost-response","method":"command.invoke","params":{"command_id":%q,"contract_version":"1.0.0","operation_id":%q,"input":%s}}`, commandID, id, input))
	if _, err := conn.Write(frame(data)); err != nil {
		f.t.Fatal(err)
	}
}

func testExclusionAndRecovery(t *testing.T, f *fixture) {
	p, before := f.start(false)
	input := `{"record_id":"recovery-must-not-write","expected_revision":"0","text":"value"}`
	id := f.newID(input)
	expectCode(t, f.must(5, "", "start"), "NOT_READY")
	expectCode(t, f.must(5, "", "database", "migrate", "--source", "primary", "--owner", "fons.control", "--operation-id", "offline-competing", "--offline"), "NOT_READY")

	alias := filepath.Join(f.dir, "alias.sqlite")
	if err := os.Symlink(f.database, alias); err != nil {
		t.Fatal(err)
	}
	aliasConfig := filepath.Join(f.dir, "alias.json")
	data := []byte(fmt.Sprintf(`{"version":"fons-bootstrap/v1","app_id":"test-app","database":"sqlite","location":%q}`, alias))
	if err := os.WriteFile(aliasConfig, data, 0o600); err != nil {
		t.Fatal(err)
	}
	actualConfig := f.config
	f.config = aliasConfig
	expectCode(t, f.must(5, "", "start"), "NOT_READY")
	f.config = actualConfig
	still := decode[hostStatus](t, f.must(0, "", "status").Result)
	if still.Epoch != before.Epoch || still.State != "ready" {
		t.Fatal("rejected competitor changed current ownership/readiness")
	}
	f.assertCounts(0, 0)
	f.stop(p)
	p, recovery := f.start(true)
	if !recovery.Recovery || recovery.Epoch == before.Epoch || len(recovery.Modules) != 1 || recovery.Modules[0].Observation == nil || recovery.Modules[0].Observation.State == "ready" {
		t.Fatalf("recovery startup restored a historical ready observation: %+v", recovery)
	}
	expectCode(t, f.must(5, input, invokeArgs(id)...), "NOT_READY")
	f.assertCounts(0, 0)
	f.must(0, "", "doctor")
	f.stop(p)
	p, normal := f.start(false)
	if normal.Epoch == recovery.Epoch || normal.Modules[0].Observation.State != "ready" {
		t.Fatalf("normal restart failed to instantiate enabled selection: %+v", normal)
	}
	f.must(0, input, invokeArgs(id)...)
	f.assertCounts(1, 1)
	f.stop(p)
}

func testModules(t *testing.T, f *fixture) {
	p, first := f.start(false)
	input := `{"record_id":"after-enable","expected_revision":"0","text":"enabled"}`
	id := f.newID(input)
	set := func(desired, revision, operation string) []string {
		return []string{"module", "set", "--module", "example.transform", "--desired", desired, "--expected-revision", revision, "--operation-id", operation, "--wait-ms", "1000"}
	}
	checkSelection := func(desired, revision, observed string) hostStatus {
		t.Helper()
		status := decode[hostStatus](t, f.must(0, "", "status", "--module", "example.transform").Result)
		if len(status.Modules) != 1 || status.Modules[0].Desired != desired || status.Modules[0].Revision != revision || status.Modules[0].Observation == nil || status.Modules[0].Observation.State != observed || status.Modules[0].Observation.Epoch != status.Epoch {
			t.Fatalf("desired/observed mismatch: %+v", status)
		}
		return status
	}
	assertOperation := func(response envelope) {
		t.Helper()
		op := decode[struct {
			State     string `json:"state"`
			Effective bool   `json:"effective"`
		}](t, response.Result)
		if op.State != "succeeded" || !op.Effective {
			t.Fatalf("control change not effective: %s", response.Result)
		}
	}
	checkSelection("enabled", "1", "ready")
	assertOperation(f.must(0, "", set("disabled", "1", "disable-1")...))
	checkSelection("disabled", "2", "stopped")
	assertOperation(f.must(0, "", set("disabled", "1", "disable-1")...))
	checkSelection("disabled", "2", "stopped")
	expectCode(t, f.must(5, input, invokeArgs(id)...), "NOT_READY")
	expectCode(t, f.must(4, "", set("enabled", "1", "stale-enable")...), "CONFLICT")
	checkSelection("disabled", "2", "stopped")
	f.assertCounts(0, 0)
	assertOperation(f.must(0, "", set("enabled", "2", "enable-2")...))
	enabled := checkSelection("enabled", "3", "ready")
	if enabled.Modules[0].Observation.Generation == first.Modules[0].Observation.Generation {
		t.Fatal("module reactivation reused a generation")
	}
	// Replay reports the recorded operation; it must not reapply its old intent.
	assertOperation(f.must(0, "", set("disabled", "1", "disable-1")...))
	checkSelection("enabled", "3", "ready")
	f.must(0, input, invokeArgs(id)...)
	f.assertCounts(1, 1)
	assertOperation(f.must(0, "", set("disabled", "3", "disable-3")...))
	f.stop(p)
	p, restarted := f.start(false)
	if restarted.Epoch == enabled.Epoch {
		t.Fatal("restart retained the old ownership epoch")
	}
	checkSelection("disabled", "4", "stopped")
	expectCode(t, f.must(5, input, invokeArgs(id)...), "NOT_READY")
	assertOperation(f.must(0, "", set("enabled", "4", "enable-4")...))
	checkSelection("enabled", "5", "ready")
	f.assertCounts(1, 1)
	f.stop(p)
}

func frame(data []byte) []byte {
	framed := make([]byte, len(data)+4)
	binary.BigEndian.PutUint32(framed[:4], uint32(len(data)))
	copy(framed[4:], data)
	return framed
}

func testMalformedFrames(t *testing.T, f *fixture) {
	p, _ := f.start(false)
	input := `{"record_id":"malformed-must-not-write","expected_revision":"0","text":"value"}`
	id := f.newID(input)
	valid := fmt.Sprintf(`{"protocol":"fons-control/v1","request_id":"frame-check","method":"command.invoke","params":{"command_id":%q,"contract_version":"1.0.0","operation_id":%q,"input":%s}}`, commandID, id, input)
	invalidUTF8 := []byte(strings.Replace(valid, "value", "\xff", 1))
	oversize := make([]byte, 4)
	binary.BigEndian.PutUint32(oversize, 1048577)
	cases := []struct {
		name string
		wire []byte
		code string
	}{
		{"old-protocol", frame([]byte(strings.Replace(valid, "fons-control/v1", "fons-control/v0", 1))), "UNSUPPORTED_VERSION"},
		{"duplicate-envelope-key", frame([]byte(strings.Replace(valid, `"request_id":"frame-check"`, `"request_id":"frame-check","request_id":"second"`, 1))), ""},
		{"duplicate-input-key", frame([]byte(strings.Replace(valid, `"text":"value"`, `"text":"first","text":"value"`, 1))), ""},
		{"invalid-UTF8", frame(invalidUTF8), ""},
		{"second-JSON-value", frame([]byte(valid + `{}`)), ""},
		{"unknown-envelope-field", frame([]byte(strings.TrimSuffix(valid, "}") + `,"authorized":true}`)), ""},
		{"truncated-frame", frame([]byte(valid))[:len(valid)], ""},
		{"zero-length-frame", []byte{0, 0, 0, 0}, ""},
		{"oversize-frame", oversize, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			childFixture := *f
			childFixture.t = t
			conn, err := net.DialTimeout("unix", local.Endpoint(f.database), time.Second)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
			if _, err := conn.Write(tc.wire); err != nil {
				t.Fatal(err)
			}
			if err := conn.(*net.UnixConn).CloseWrite(); err != nil {
				t.Fatal(err)
			}
			var header [4]byte
			_, err = io.ReadFull(conn, header[:])
			if tc.code != "" {
				if err != nil {
					t.Fatalf("expected structured %s response: %v", tc.code, err)
				}
				n := binary.BigEndian.Uint32(header[:])
				if n == 0 || n > 1048576 {
					t.Fatalf("invalid response frame size %d", n)
				}
				data := make([]byte, int(n))
				if _, err := io.ReadFull(conn, data); err != nil {
					t.Fatal(err)
				}
				response := decode[envelope](t, data)
				expectCode(t, response, tc.code)
			} else if err == nil {
				// A parser may return an INVALID_ARGUMENT frame when it can
				// recover request_id. It must never report execution success.
				n := binary.BigEndian.Uint32(header[:])
				if n == 0 || n > 1048576 {
					t.Fatalf("invalid error frame length %d", n)
				}
				data := make([]byte, int(n))
				if _, err := io.ReadFull(conn, data); err != nil {
					t.Fatal(err)
				}
				expectCode(t, decode[envelope](t, data), "INVALID_ARGUMENT")
			} else if timeout, ok := err.(net.Error); ok && timeout.Timeout() {
				t.Fatalf("malformed frame was left hanging rather than rejected: %v", err)
			}
			childFixture.assertCounts(0, 0)
		})
	}
	f.must(0, input, invokeArgs(id)...)
	f.assertCounts(1, 1)
	// Prove the stored revision is a real SQLite integer, not only JSON output.
	db := f.openReadOnly()
	defer db.Close()
	var revision int64
	var kind string
	if err := db.QueryRow(`SELECT revision,typeof(revision) FROM example_transform_records WHERE record_id=?`, "malformed-must-not-write").Scan(&revision, &kind); err != nil || strconv.FormatInt(revision, 10) != "1" || kind != "integer" {
		t.Fatalf("invalid persistent revision: %d %s %v", revision, kind, err)
	}
	f.stop(p)
}
