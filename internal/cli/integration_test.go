package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"fons.dev/fons/internal/app"
)

// This exercises the actual CLI, protected local transport and SQLite Host
// together. Parser-only mocks cannot establish their protocol compatibility.
func TestHeadlessCommandLineRoundTripAndRestart(t *testing.T) {
	dir, err := os.MkdirTemp("", "fons-cli-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	config := filepath.Join(dir, "fons.json")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	call := func(input string, args ...string) (int, json.RawMessage) {
		t.Helper()
		var out, diag bytes.Buffer
		args = append(args, "--config", config, "--json")
		code := Run(ctx, args, strings.NewReader(input), &out, &diag)
		r := response(t, &out)
		if !r.OK {
			return code, nil
		}
		return code, r.Result
	}
	code, _ := call("", "init", "--app-id", "cli-example", "--database", "sqlite", "--location", "app.db")
	if code != 0 {
		t.Fatalf("init exit %d", code)
	}
	var activeCancel context.CancelFunc
	var activeDone chan int
	start := func() (string, string) {
		t.Helper()
		startCtx, stop := context.WithCancel(ctx)
		activeCancel = stop
		activeDone = make(chan int, 1)
		go func(done chan int) {
			var out, diag bytes.Buffer
			code := run(startCtx, []string{"start", "--config", config, "--json"}, nil, &out, &diag, backend{run: func(ctx context.Context, path string, recovery bool) error {
				err := app.Run(ctx, path, recovery)
				if err != nil {
					t.Logf("Host returned %v", err)
				}
				return err
			}})
			if code != 0 {
				t.Logf("Host output=%s diagnostics=%s", &out, &diag)
			}
			done <- code
		}(activeDone)
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case code := <-activeDone:
				activeCancel()
				activeDone = nil
				t.Fatalf("Host exited during startup: %d", code)
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-ticker.C:
				code, result := call("", "status")
				if code != 0 {
					continue
				}
				var status struct {
					State      string `json:"state"`
					Epoch      string `json:"host_epoch"`
					Generation string `json:"generation"`
				}
				if err := json.Unmarshal(result, &status); err != nil {
					t.Fatal(err)
				}
				if status.State == "ready" {
					return status.Epoch, status.Generation
				}
			}
		}
	}
	stop := func() {
		t.Helper()
		code, _ := call("", "stop", "--timeout-ms", "5000")
		if code != 0 {
			t.Fatalf("stop exit %d", code)
		}
		select {
		case code := <-activeDone:
			if code != 0 {
				t.Fatalf("foreground start exit %d", code)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		activeCancel()
		activeDone = nil
	}
	defer func() {
		if activeDone != nil {
			activeCancel()
			select {
			case <-activeDone:
			case <-time.After(6 * time.Second):
				t.Error("Host did not exit after cancellation")
			}
		}
	}()
	epoch, generation := start()
	input := `{"record_id":"r-1","expected_revision":"0","text":"  ab中 c  "}`
	code, result := call(input, "command", "new-id", "--command", "example.transform.put", "--contract-version", "1.0.0", "--input", "-")
	if code != 0 {
		t.Fatalf("new-id exit %d", code)
	}
	var id struct {
		OperationID string `json:"operation_id"`
	}
	if err := json.Unmarshal(result, &id); err != nil {
		t.Fatal(err)
	}
	invoke := []string{"command", "invoke", "--command", "example.transform.put", "--contract-version", "1.0.0", "--operation-id", id.OperationID, "--input", "-"}
	code, first := call(input, invoke...)
	if code != 0 {
		t.Fatalf("invoke exit %d", code)
	}
	code, replay := call(` { "text":"  ab中 c  ", "expected_revision":"0", "record_id":"r-1" } `, invoke...)
	if code != 0 || !bytes.Equal(first, replay) {
		t.Fatalf("replay exit=%d first=%s replay=%s", code, first, replay)
	}
	code, _ = call(`{"record_id":"r-1","expected_revision":"0","text":"other"}`, invoke...)
	if code != 4 {
		t.Fatalf("digest conflict exit %d", code)
	}
	query := func() {
		t.Helper()
		code, result := call(`{"record_id":"r-1"}`, "query", "invoke", "--query", "example.transform.get", "--contract-version", "1.0.0", "--input", "-")
		if code != 0 {
			t.Fatalf("query exit %d", code)
		}
		var record struct {
			Text     string `json:"text"`
			Revision string `json:"revision"`
		}
		if err := json.Unmarshal(result, &record); err != nil {
			t.Fatal(err)
		}
		if record.Text != "AB中 C" || record.Revision != "1" {
			t.Fatalf("record=%s", result)
		}
	}
	query()
	code, receipt := call(`{"record_id":"r-1"}`, "command", "result", "--command", "example.transform.put", "--operation-id", id.OperationID, "--input", "-")
	if code != 0 || !bytes.Equal(receipt, first) {
		t.Fatalf("receipt exit=%d result=%s", code, receipt)
	}
	stop()
	epoch2, generation2 := start()
	if epoch2 == epoch || generation2 == generation || epoch2 == "" || generation2 == "" {
		t.Fatal("restart reused epoch or generation")
	}
	query()
	code, replay = call(input, invoke...)
	if code != 0 || !bytes.Equal(first, replay) {
		t.Fatalf("restart replay exit=%d result=%s", code, replay)
	}
	stop()
	// Maintenance commands use the same production CLI without an online Host.
	bundle := filepath.Join(dir, "backup")
	code, _ = call("", "database", "backup", "--out", bundle, "--operation-id", "backup-cli-1")
	if code != 0 {
		t.Fatalf("backup exit %d", code)
	}
	config = filepath.Join(dir, "restored.json")
	code, _ = call("", "database", "restore", "--bundle", bundle, "--location", "restored.db")
	if code != 0 {
		t.Fatalf("restore exit %d", code)
	}
	restoredEpoch, _ := start()
	if restoredEpoch == epoch2 {
		t.Fatal("restoration reused ownership epoch")
	}
	query()
	code, replay = call(input, invoke...)
	if code != 0 || !bytes.Equal(first, replay) {
		t.Fatalf("restored receipt exit=%d result=%s", code, replay)
	}
	stop()
}
