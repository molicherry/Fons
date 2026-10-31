//go:build wasip1 && wasm

// Command processor is the F0 Go guest used to prove the processor/v1 transport:
// one bounded JSON request on stdin, one JSON response on stdout, logs on stderr,
// and one read-only host import.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"time"
)

//go:wasmimport fons count_rows
func countRows() int64

type request struct {
	ContractVersion string `json:"contract_version"`
	InvocationID    string `json:"invocation_id"`
	Input           struct {
		Value       int64 `json:"value"`
		SleepMS     int64 `json:"sleep_ms,omitempty"`
		OutputBytes int   `json:"output_bytes,omitempty"`
		Malformed   bool  `json:"malformed,omitempty"`
	} `json:"input"`
}

type response struct {
	ContractVersion string `json:"contract_version"`
	InvocationID    string `json:"invocation_id"`
	Result          struct {
		Value    int64  `json:"value"`
		RowCount string `json:"row_count"`
	} `json:"result"`
}

func main() {
	raw, err := io.ReadAll(os.Stdin)
	if err != nil {
		die("read stdin: %v", err)
	}
	if len(raw) == 0 {
		die("empty request")
	}

	var req request
	if err := json.Unmarshal(raw, &req); err != nil {
		die("decode request: %v", err)
	}
	if req.ContractVersion != "processor/v1" {
		die("unsupported contract_version %q", req.ContractVersion)
	}

	fmt.Fprintf(os.Stderr, "processor: invocation %s start\n", req.InvocationID)

	if req.Input.SleepMS > 0 {
		time.Sleep(time.Duration(req.Input.SleepMS) * time.Millisecond)
	}
	if req.Input.OutputBytes > 0 {
		chunk := make([]byte, 4096)
		for i := range chunk {
			chunk[i] = 'x'
		}
		for written := 0; written < req.Input.OutputBytes; {
			n := req.Input.OutputBytes - written
			if n > len(chunk) {
				n = len(chunk)
			}
			if _, err := os.Stdout.Write(chunk[:n]); err != nil {
				die("write stdout: %v", err)
			}
			written += n
		}
		return
	}
	if req.Input.Malformed {
		os.Stdout.WriteString("{\"contract_version\":")
		return
	}

	var resp response
	resp.ContractVersion = "processor/v1"
	resp.InvocationID = req.InvocationID
	resp.Result.Value = req.Input.Value * 2
	resp.Result.RowCount = strconv.FormatInt(countRows(), 10)

	enc, err := json.Marshal(resp)
	if err != nil {
		die("encode response: %v", err)
	}
	if _, err := os.Stdout.Write(enc); err != nil {
		die("write stdout: %v", err)
	}
}

func die(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "processor: "+format+"\n", args...)
	os.Exit(2)
}
