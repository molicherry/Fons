//go:build wasip1 && wasm

// Command processor is the F0 Go guest for the documented processor/v1
// envelope. It uses the four read-only query imports from fons_query_v1 and
// emits exactly one JSON document on stdout.
package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"os"
	"runtime"
	"strconv"
	"time"
	"unsafe"
)

//go:wasmimport fons_query_v1 query_open
func queryOpen(reqPtr unsafe.Pointer, reqLen int32) int32

//go:wasmimport fons_query_v1 query_len
func queryLen(handle int32) int32

//go:wasmimport fons_query_v1 query_read
func queryRead(handle int32, dstPtr unsafe.Pointer, dstCapacity int32) int32

//go:wasmimport fons_query_v1 query_close
func queryClose(handle int32) int32

type contractRef struct {
	ID      string `json:"id"`
	Version string `json:"version"`
}

type providerRef struct {
	ID         string `json:"id"`
	Release    string `json:"release"`
	Generation string `json:"generation"`
}

type request struct {
	ABI             string          `json:"abi"`
	InvocationID    string          `json:"invocation_id"`
	Provider        providerRef     `json:"provider"`
	Contract        contractRef     `json:"contract"`
	BindingRevision string          `json:"binding_revision"`
	ConfigRevision  string          `json:"config_revision"`
	Input           json.RawMessage `json:"input"`
	Snapshot        json.RawMessage `json:"snapshot"`
	Config          json.RawMessage `json:"config"`
}

type input struct {
	Value     int64  `json:"value"`
	ValueText string `json:"value_text,omitempty"`
	Fault     string `json:"fault,omitempty"`
	SleepMS   int64  `json:"sleep_ms,omitempty"`
	Handle    int32  `json:"handle,omitempty"`
	Text      string `json:"text,omitempty"`
	Binary    string `json:"binary,omitempty"`
	StateSet  int    `json:"state_set,omitempty"`
}

type result struct {
	ValueText   string `json:"value_text"`
	QueryRows   string `json:"query_rows"`
	Text        string `json:"text"`
	Binary      string `json:"binary"`
	StateBefore int    `json:"state_before"`
	StateAfter  int    `json:"state_after"`
}

// This state is intentionally mutable. A new invocation must get a new Wasm
// instance, rather than a pooled instance whose previous state survives.
var mutableState int
var heldMemory []byte

type successEnvelope struct {
	ABI          string `json:"abi"`
	InvocationID string `json:"invocation_id"`
	OK           bool   `json:"ok"`
	Result       result `json:"result"`
}

type failureEnvelope struct {
	ABI          string      `json:"abi"`
	InvocationID string      `json:"invocation_id"`
	OK           bool        `json:"ok"`
	Error        failureBody `json:"error"`
}

type failureBody struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type queryResponse struct {
	OK    bool `json:"ok"`
	Value struct {
		Rows string `json:"rows"`
	} `json:"value"`
}

func main() {
	raw, err := io.ReadAll(io.LimitReader(os.Stdin, 1<<20))
	if err != nil {
		die("read stdin: %v", err)
	}
	if len(raw) == 0 {
		die("empty request")
	}
	if err := rejectDuplicateKeys(raw); err != nil {
		emitFailure(peekInvocationID(raw), "INVALID_REQUEST", err.Error())
		return
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var req request
	if err := decoder.Decode(&req); err != nil {
		emitFailure("unknown", "INVALID_REQUEST", "decode: "+err.Error())
		return
	}
	if err := validateRequest(req); err != nil {
		emitFailure(req.InvocationID, "INVALID_REQUEST", err.Error())
		return
	}

	var in input
	if err := json.Unmarshal(req.Input, &in); err != nil {
		emitFailure(req.InvocationID, "INVALID_INPUT", err.Error())
		return
	}

	if in.SleepMS > 0 {
		handle := openQuery(`{"query":"example.row_count","version":"1.0.0","input":{}}`)
		if handle < 0 {
			die("sleep readiness query failed: %d", handle)
		}
		time.Sleep(time.Duration(in.SleepMS) * time.Millisecond)
		queryClose(handle)
	}
	if in.Fault == "compute_loop" {
		handle := openQuery(`{"query":"example.row_count","version":"1.0.0","input":{}}`)
		if handle < 0 {
			die("compute readiness query failed: %d", handle)
		}
		for {
			mutableState++
		}
	}
	if in.Fault == "memory_limit" {
		// The Host limit is 128 MiB. Retaining a 256 MiB allocation must fail
		// instead of growing the instance or completing with a success response.
		heldMemory = make([]byte, 256<<20)
		heldMemory[len(heldMemory)-1] = 1
		runtime.KeepAlive(heldMemory)
		emitFailure(req.InvocationID, "LIMIT_NOT_ENFORCED", "allocation exceeded the configured memory limit")
		return
	}
	if in.Fault == "stderr_flood" {
		chunk := bytes.Repeat([]byte("s"), 4096)
		for i := 0; i < 64; i++ {
			os.Stderr.Write(chunk)
		}
	}

	rows, err := queryRows(in)
	if err != nil {
		emitFailure(req.InvocationID, "QUERY_FAILED", err.Error())
		return
	}

	value := in.Value * 2
	valueText := strconv.FormatInt(value, 10)
	if in.ValueText != "" {
		doubled, err := doubleDecimal(in.ValueText)
		if err != nil {
			emitFailure(req.InvocationID, "INVALID_INPUT", err.Error())
			return
		}
		valueText = doubled
	}
	binaryValue, err := base64.StdEncoding.DecodeString(in.Binary)
	if err != nil {
		emitFailure(req.InvocationID, "INVALID_INPUT", "binary is not bounded base64")
		return
	}
	if len(binaryValue) > 4096 {
		emitFailure(req.InvocationID, "INVALID_INPUT", "binary exceeds 4096 bytes")
		return
	}
	before := mutableState
	mutableState = in.StateSet
	res := successEnvelope{
		ABI:          "processor/v1",
		InvocationID: req.InvocationID,
		OK:           true,
		Result: result{
			ValueText:   valueText,
			QueryRows:   rows,
			Text:        in.Text,
			Binary:      base64.StdEncoding.EncodeToString(binaryValue),
			StateBefore: before,
			StateAfter:  mutableState,
		},
	}

	switch in.Fault {
	case "malformed":
		os.Stdout.WriteString("{\"abi\":")
		return
	case "duplicate_response_key":
		os.Stdout.WriteString("{\"abi\":\"processor/v1\",\"invocation_id\":\"" + req.InvocationID + "\",\"ok\":false,\"ok\":true,\"result\":{}}")
		return
	case "failure_with_plan":
		os.Stdout.WriteString("{\"abi\":\"processor/v1\",\"invocation_id\":\"" + req.InvocationID + "\",\"ok\":false,\"error\":{\"code\":\"X\",\"message\":\"y\"},\"plan\":{\"contract\":\"c\",\"value\":1}}")
		return
	case "double":
		encode(res)
		encode(res)
		return
	case "wrong_invocation":
		res.InvocationID = "other-invocation"
		encode(res)
		return
	case "trap_after_write":
		encode(res)
		panic("guest trap after writing a valid response")
	case "oversize":
		big := make([]byte, 70000)
		for i := range big {
			big[i] = 'x'
		}
		encoded, err := json.Marshal(map[string]any{
			"abi":           "processor/v1",
			"invocation_id": req.InvocationID,
			"ok":            true,
			"result": map[string]any{
				"value_text": strconv.FormatInt(value, 10),
				"query_rows": rows,
				"padding":    string(big),
			},
		})
		if err != nil {
			die("encode oversize: %v", err)
		}
		os.Stdout.Write(encoded)
		return
	}
	encode(res)
}

func queryRows(in input) (string, error) {
	fault := in.Fault
	switch fault {
	case "open_leak":
		handle := openQuery(`{"query":"example.row_count","version":"1.0.0","input":{}}`)
		if handle < 0 {
			return "", fmt.Errorf("query_open returned %d", handle)
		}
		return strconv.Itoa(int(handle)), nil
	case "use_handle":
		return strconv.Itoa(int(queryLen(in.Handle))), nil
	case "bad_pointer":
		probe := []byte("{}{}")
		far := unsafe.Add(unsafe.Pointer(unsafe.SliceData(probe)), 1<<30)
		return strconv.Itoa(int(queryOpen(far, 2))), nil
	case "query_budget":
		// Close each handle so the handle limit is never reached; only the
		// per-call query count can stop the loop.
		for i := 0; i < 6; i++ {
			handle := openQuery(`{"query":"example.row_count","version":"1.0.0","input":{}}`)
			if handle < 0 {
				return "", fmt.Errorf("query_open returned %d", handle)
			}
			queryClose(handle)
		}
		return "", fmt.Errorf("query budget was not enforced")
	case "malformed_query_budget":
		// Malformed attempts consume the same query count as valid requests.
		for i := 0; i < 6; i++ {
			code := openQuery(`{"query":`)
			if code == -4 {
				if i != 4 {
					return "", fmt.Errorf("budget exhausted at attempt %d, expected 5", i+1)
				}
				return strconv.Itoa(int(code)), nil
			}
			if code != -1 {
				return "", fmt.Errorf("malformed query returned %d", code)
			}
		}
		return "", fmt.Errorf("malformed attempts bypassed the query budget")
	case "query_after_close":
		handle := openQuery(`{"query":"example.row_count","version":"1.0.0","input":{}}`)
		if handle < 0 {
			return "", fmt.Errorf("query_open returned %d", handle)
		}
		if code := queryClose(handle); code != 0 {
			return "", fmt.Errorf("query_close returned %d", code)
		}
		length := queryLen(handle)
		if length >= 0 {
			return "", fmt.Errorf("query_len after close returned %d", length)
		}
		if length != -3 {
			return "", fmt.Errorf("expected -3 after close, got %d", length)
		}
		return strconv.Itoa(int(length)), nil
	case "query_small_buffer":
		handle := openQuery(`{"query":"example.row_count","version":"1.0.0","input":{}}`)
		if handle < 0 {
			return "", fmt.Errorf("query_open returned %d", handle)
		}
		defer queryClose(handle)
		length := queryLen(handle)
		if length <= 0 {
			return "", fmt.Errorf("query_len returned %d", length)
		}
		buffer := make([]byte, 2)
		if code := queryRead(handle, unsafe.Pointer(&buffer[0]), int32(len(buffer))); code != -2 {
			return "", fmt.Errorf("expected -2 for a small buffer, got %d", code)
		}
		return "", fmt.Errorf("query_read returned -2 for a 2-byte buffer")
	case "blocking_query":
		return queryValue(openQuery(`{"query":"example.blocking","version":"1.0.0","input":{}}`), 0)
	}
	handle := openQuery(`{"query":"example.row_count","version":"1.0.0","input":{}}`)
	if handle < 0 {
		return "", fmt.Errorf("query_open returned %d", handle)
	}
	defer queryClose(handle)
	length := queryLen(handle)
	if length < 0 {
		return "", fmt.Errorf("query_len returned %d", length)
	}
	return queryValue(handle, int(length))
}

// queryValue reads and closes an open handle. length <= 0 means it still has to
// be queried.
func queryValue(handle int32, length int) (string, error) {
	if handle < 0 {
		return "", fmt.Errorf("query_open returned %d", handle)
	}
	defer queryClose(handle)
	if length <= 0 {
		length = int(queryLen(handle))
		if length < 0 {
			return "", fmt.Errorf("query_len returned %d", length)
		}
	}
	buffer := make([]byte, length)
	if code := queryRead(handle, unsafe.Pointer(unsafe.SliceData(buffer)), int32(len(buffer))); code != int32(length) {
		return "", fmt.Errorf("query_read returned %d for %d bytes", code, length)
	}
	var parsed queryResponse
	if err := json.Unmarshal(buffer, &parsed); err != nil {
		return "", fmt.Errorf("decode query response: %w", err)
	}
	if !parsed.OK {
		return "", fmt.Errorf("query was refused")
	}
	return parsed.Value.Rows, nil
}

func openQuery(request string) int32 {
	raw := []byte(request)
	return queryOpen(unsafe.Pointer(unsafe.SliceData(raw)), int32(len(raw)))
}

func validateRequest(req request) error {
	if req.ABI != "processor/v1" {
		return fmt.Errorf("abi must be processor/v1")
	}
	if req.InvocationID == "" {
		return fmt.Errorf("invocation_id is required")
	}
	if req.Provider.ID == "" || req.Provider.Release == "" || req.Provider.Generation == "" {
		return fmt.Errorf("provider fields are required")
	}
	if req.Contract.ID == "" || req.Contract.Version == "" {
		return fmt.Errorf("contract fields are required")
	}
	if req.BindingRevision == "" || req.ConfigRevision == "" {
		return fmt.Errorf("revision fields are required")
	}
	return nil
}

func encode(value any) {
	data, err := json.Marshal(value)
	if err != nil {
		die("encode: %v", err)
	}
	os.Stdout.Write(data)
}

func emitFailure(invocation, code, message string) {
	encode(failureEnvelope{
		ABI:          "processor/v1",
		InvocationID: invocation,
		OK:           false,
		Error:        failureBody{Code: code, Message: message},
	})
}

func doubleDecimal(text string) (string, error) {
	value, ok := new(big.Int).SetString(text, 10)
	if !ok {
		return "", fmt.Errorf("value_text is not a decimal integer")
	}
	return value.Mul(value, big.NewInt(2)).String(), nil
}

func peekInvocationID(data []byte) string {
	var probe struct {
		InvocationID string `json:"invocation_id"`
	}
	_ = json.Unmarshal(data, &probe)
	if probe.InvocationID == "" {
		return "unknown"
	}
	return probe.InvocationID
}

func rejectDuplicateKeys(data []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	return scanValue(decoder)
}

func scanValue(decoder *json.Decoder) error {
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	delim, ok := token.(json.Delim)
	if !ok {
		return nil
	}
	switch delim {
	case '{':
		seen := map[string]bool{}
		for decoder.More() {
			keyToken, err := decoder.Token()
			if err != nil {
				return err
			}
			key, ok := keyToken.(string)
			if !ok {
				return fmt.Errorf("object key is not a string")
			}
			if seen[key] {
				return fmt.Errorf("duplicate key %q", key)
			}
			seen[key] = true
			if err := scanValue(decoder); err != nil {
				return err
			}
		}
		_, err = decoder.Token()
		return err
	case '[':
		for decoder.More() {
			if err := scanValue(decoder); err != nil {
				return err
			}
		}
		_, err = decoder.Token()
		return err
	}
	return nil
}

func die(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "processor: "+format+"\n", args...)
	os.Exit(2)
}
