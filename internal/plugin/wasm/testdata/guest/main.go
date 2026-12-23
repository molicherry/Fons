//go:build wasip1

// Protocol conformance guest. All failure modes are selected by the test.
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
func open(ptr, length uint32) int32

//go:wasmimport fons_query_v1 query_len
func length(handle int32) int32

//go:wasmimport fons_query_v1 query_read
func read(handle int32, ptr, capacity uint32) int32

//go:wasmimport fons_query_v1 query_close
func closeQuery(handle int32) int32

func ptr(data []byte) uint32 { return uint32(uintptr(unsafe.Pointer(&data[0]))) }

func query() int32 {
	data := []byte(`{"query":"test","version":"1.0.0","input":{}}`)
	h := open(ptr(data), uint32(len(data)))
	runtime.KeepAlive(data)
	return h
}

func check(ok bool) {
	if !ok {
		os.Exit(2)
	}
}

var calls int

func main() {
	calls++
	var req struct {
		InvocationID string `json:"invocation_id"`
		Input        struct {
			Text string `json:"text"`
		} `json:"input"`
	}
	in, err := io.ReadAll(os.Stdin)
	check(calls == 1 && err == nil && json.Unmarshal(in, &req) == nil)
	response := []byte(`{"abi":"processor/v1","invocation_id":"` + req.InvocationID + `","ok":true,"result":{}}`)
	switch req.Input.Text {
	case "empty":
		return
	case "partial":
		response = response[:len(response)-1]
	case "two":
		response = append(response, response...)
	case "wrong-id":
		response = bytes.Replace(response, []byte(req.InvocationID), []byte("other"), 1)
	case "wrong-version":
		response = bytes.Replace(response, []byte("processor/v1"), []byte("processor/v2"), 1)
	case "duplicate":
		response = append(response[:len(response)-1], `,"ok":true}`...)
	case "unsafe-integer":
		response = bytes.Replace(response, []byte("{}"), []byte("9007199254740993"), 1)
	case "invalid-error":
		response = bytes.Replace(response, []byte(`"ok":true,"result":{}`), []byte(`"ok":false,"error":{"code":"committed","message":"untrusted"}`), 1)
	case "oversize-plan":
		response = append(response[:len(response)-1], `,"plan":{"contract":"`...)
		response = append(response, bytes.Repeat([]byte("x"), 256)...)
		response = append(response, `","value":null}}`...)
	case "unknown":
		response = append(response[:len(response)-1], `,"extra":true}`...)
	case "exit":
		_, _ = os.Stdout.Write(response)
		os.Exit(1)
	case "loop":
		for {
		}
	case "stdout-minus", "stdout-limit", "long-stdout":
		size := map[string]int{"stdout-minus": 65535, "stdout-limit": 65536, "long-stdout": 65537}[req.Input.Text]
		response = append(response, bytes.Repeat([]byte(" "), size-len(response))...)
	case "stderr-minus", "stderr-limit", "long-stderr":
		size := map[string]int{"stderr-minus": 8191, "stderr-limit": 8192, "long-stderr": 8193}[req.Input.Text]
		_, _ = os.Stderr.Write(make([]byte, size))
	case "bounds":
		check(open(^uint32(0), 2) == -1)
	case "handles":
		h := query()
		n := length(h)
		check(h > 0 && n > 1 && n <= 65536)
		buf := bytes.Repeat([]byte("!"), int(n))
		check(read(h, ptr(buf), uint32(n-1)) == -2 && bytes.Count(buf, []byte("!")) == int(n))
		check(read(h, ^uint32(0), uint32(n)) == -1)
		check(read(h, ptr(buf), uint32(n)) == n)
		again := make([]byte, n)
		check(read(h, ptr(again), uint32(n)) == n && bytes.Equal(buf, again))
		check(closeQuery(h) == 0 && closeQuery(h) == -3 && length(h) == -3 && read(h, ptr(buf), uint32(n)) == -3)
	case "ignored-denial":
		h := query()
		check(h > 0 && length(h) > 0)
	case "open-limit":
		for range 4 {
			check(query() > 0)
		}
		check(query() == -4)
	case "count-limit":
		for range 8 {
			check(closeQuery(query()) == 0)
		}
		check(query() == -4)
	case "response-limit":
		check(closeQuery(query()) == 0 && query() == -4)
	}
	_, _ = os.Stdout.Write(response)
}
