//go:build wasip1

// Standalone consumer of the processor/v1 compatibility vectors. This
// command is built with only the Go standard library and the public wire
// description. It has no access to the Host's types, policy or repositories.
package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"runtime"
	"unsafe"
)

//go:wasmimport fons_query_v1 query_open
func open(ptr, size uint32) int32

//go:wasmimport fons_query_v1 query_len
func length(handle int32) int32

//go:wasmimport fons_query_v1 query_read
func read(handle int32, ptr, capacity uint32) int32

//go:wasmimport fons_query_v1 query_close
func closeQuery(handle int32) int32

type payload struct {
	Text   string `json:"text"`
	Value  int64  `json:"value,string"`
	Binary []byte `json:"binary"`
}

type request struct {
	ABI        string `json:"abi"`
	Invocation string `json:"invocation_id"`
	Provider   struct {
		ID         string `json:"id"`
		Release    string `json:"release"`
		Generation string `json:"generation"`
	} `json:"provider"`
	Contract struct {
		ID      string `json:"id"`
		Version string `json:"version"`
	} `json:"contract"`
	Binding        int64           `json:"binding_revision,string"`
	ConfigRevision int64           `json:"config_revision,string"`
	Input          payload         `json:"input"`
	Snapshot       json.RawMessage `json:"snapshot"`
	Config         struct{}        `json:"config"`
}

func ptr(data []byte) uint32 { return uint32(uintptr(unsafe.Pointer(&data[0]))) }
func require(ok bool) {
	if !ok {
		os.Exit(2)
	}
}

var invocations int

func main() {
	invocations++
	data, err := io.ReadAll(io.LimitReader(os.Stdin, 65537))
	require(err == nil && len(data) <= 65536 && invocations == 1)
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	var req request
	require(d.Decode(&req) == nil && d.Decode(new(any)) == io.EOF)
	require(req.ABI == "processor/v1" && req.Contract.ID == "compat.echo" && req.Contract.Version == "1.0.0")
	require(req.Binding == 9007199254740993 && req.ConfigRevision == 9223372036854775807 && string(req.Snapshot) == "null")
	require(req.Provider.ID == "compat.guest" && req.Provider.Generation != "" && len(req.Provider.Release) == 71 && req.Invocation != "")
	out := map[string]any{"abi": req.ABI, "invocation_id": req.Invocation, "ok": true}
	if req.Input.Binary == nil || len(req.Input.Binary) > 4 {
		out["ok"] = false
		out["error"] = map[string]any{"code": "rejected", "message": "binary size", "details": map[string]any{}}
	} else {
		q, err := json.Marshal(map[string]any{"query": "compat.read", "version": "1.0.0", "input": req.Input})
		require(err == nil)
		h := open(ptr(q), uint32(len(q)))
		runtime.KeepAlive(q)
		n := length(h)
		require(h > 0 && n > 0 && n <= 65536)
		buf := make([]byte, n)
		require(read(h, ptr(buf), uint32(n)) == n && closeQuery(h) == 0)
		var r struct {
			OK    bool    `json:"ok"`
			Value payload `json:"value"`
		}
		require(json.Unmarshal(buf, &r) == nil && r.OK && r.Value.Value == req.Input.Value &&
			r.Value.Text == req.Input.Text && bytes.Equal(r.Value.Binary, req.Input.Binary))
		out["result"] = r.Value
	}
	_, _ = os.Stderr.WriteString("compatibility probe\n")
	require(json.NewEncoder(os.Stdout).Encode(out) == nil)
}
