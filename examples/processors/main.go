//go:build wasip1

// Independent processor/v1 command. Only the standard library is linked.
package main

import (
	"encoding/json"
	"io"
	"os"
	"runtime"
	"strings"
	"unsafe"
)

// Set by the example build, never taken from the caller.
var operation = "trim"

//go:wasmimport fons_query_v1 query_open
func queryOpen(ptr, length uint32) int32

//go:wasmimport fons_query_v1 query_len
func queryLen(handle int32) int32

//go:wasmimport fons_query_v1 query_read
func queryRead(handle int32, ptr, capacity uint32) int32

//go:wasmimport fons_query_v1 query_close
func queryClose(handle int32) int32

type input struct {
	Text string `json:"text"`
}

type request struct {
	ABI        string `json:"abi"`
	Invocation string `json:"invocation_id"`
	Input      input  `json:"input"`
	Snapshot   struct {
		Record   string `json:"record_id"`
		Revision string `json:"revision"`
	} `json:"snapshot"`
	Config struct {
		Value string `json:"value"`
	} `json:"config"`
}

func ptr(buf []byte) uint32 { return uint32(uintptr(unsafe.Pointer(&buf[0]))) }

func lookup(record string) (string, bool) {
	raw, _ := json.Marshal(map[string]any{"query": "example.transform.get", "version": "1.0.0", "input": map[string]string{"record_id": record}})
	h := queryOpen(ptr(raw), uint32(len(raw)))
	runtime.KeepAlive(raw)
	if h <= 0 {
		return "", false
	}
	defer queryClose(h)
	n := queryLen(h)
	if n <= 0 || n > 65536 {
		return "", false
	}
	buf := make([]byte, n)
	if queryRead(h, ptr(buf), uint32(n)) != n {
		return "", false
	}
	var response struct {
		OK    bool  `json:"ok"`
		Value input `json:"value"`
	}
	if json.Unmarshal(buf, &response) != nil || !response.OK {
		return "", false
	}
	return response.Value.Text, true
}

func main() {
	data, err := io.ReadAll(io.LimitReader(os.Stdin, 65537))
	var r request
	if err != nil || len(data) > 65536 || json.Unmarshal(data, &r) != nil || r.ABI != "processor/v1" {
		os.Exit(2)
	}
	out := map[string]any{"abi": r.ABI, "invocation_id": r.Invocation, "ok": true}
	text := r.Input.Text
	switch operation {
	case "trim":
		text = strings.Trim(text, " ")
	case "lower":
		text = strings.ToLower(text)
	case "wrap":
		text = "[" + text + "]"
	case "prefix":
		text = r.Config.Value + text
	case "lookup":
		id := r.Config.Value
		if id == "" {
			id = r.Snapshot.Record
		}
		v, ok := lookup(id)
		if !ok {
			out["ok"] = false
			out["error"] = map[string]string{"code": "rejected", "message": "query unavailable"}
			_ = json.NewEncoder(os.Stdout).Encode(out)
			return
		}
		text = v + text
	case "final":
		text = strings.ToUpper(text)
		out["plan"] = map[string]any{"contract": "example.transform-plan/v1", "value": map[string]string{
			"record_id": r.Snapshot.Record, "expected_revision": r.Snapshot.Revision, "text": text}}
	default:
		os.Exit(2)
	}
	out["result"] = input{Text: text}
	if json.NewEncoder(os.Stdout).Encode(out) != nil {
		os.Exit(2)
	}
}
