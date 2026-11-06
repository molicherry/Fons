package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"time"
	"unicode/utf8"
)

const channelFrameLimit = 1 << 20
const channelTimeout = 5 * time.Second

type channelRequest struct {
	Protocol  string          `json:"protocol"`
	RequestID string          `json:"request_id"`
	Method    string          `json:"method"`
	Params    json.RawMessage `json:"params"`
}

type channelResponse struct {
	Protocol  string         `json:"protocol"`
	RequestID string         `json:"request_id"`
	OK        bool           `json:"ok"`
	Result    map[string]any `json:"result"`
	Error     *channelError  `json:"error"`
}

type channelError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Retry   string `json:"retry"`
}

func channelProbe(out map[string]any) error {
	request := []byte(`{"protocol":"fons-control/v1","request_id":"p4-status-1","method":"host.status","params":{}}`)
	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), channelTimeout)
	defer cancel()
	raw, err := localChannelRoundTrip(ctx, request)
	if err != nil {
		return err
	}
	var response channelResponse
	if err := decodeChannelJSON(raw, &response); err != nil {
		return err
	}
	if response.Protocol != "fons-control/v1" || response.RequestID != "p4-status-1" || !response.OK ||
		response.Error != nil || response.Result["state"] != "probe-ready" {
		return fmt.Errorf("unexpected local-channel response: %s", raw)
	}
	out["ok"] = true
	out["transport"] = channelTransport()
	out["protocol"] = response.Protocol
	out["request_bytes"] = len(request)
	out["response_bytes"] = len(raw)
	out["identity_boundary"] = channelIdentityBoundary()
	out["deadline_ms"] = channelTimeout.Milliseconds()
	out["elapsed_ms"] = time.Since(start).Milliseconds()
	return nil
}

// channelExchange uses one request/response and closes all resources on every
// error. It is a transport fixture, not an implementation of the F1 Host.
func channelExchange(ctx context.Context, listener net.Listener, dial func(context.Context) (net.Conn, error), checkPeer func(net.Conn) error, request []byte) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, channelTimeout)
	defer cancel()
	defer listener.Close()
	stopListener := context.AfterFunc(ctx, func() { _ = listener.Close() })
	defer stopListener()
	done := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			done <- err
			return
		}
		defer conn.Close()
		stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
		defer stop()
		if deadline, ok := ctx.Deadline(); ok {
			if err := conn.SetDeadline(deadline); err != nil {
				done <- err
				return
			}
		}
		if err := checkPeer(conn); err != nil {
			done <- err
			return
		}
		done <- serveChannelRequest(conn)
	}()

	conn, err := dial(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	stopClient := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stopClient()
	if deadline, ok := ctx.Deadline(); ok {
		if err := conn.SetDeadline(deadline); err != nil {
			return nil, err
		}
	}
	if err := checkPeer(conn); err != nil {
		return nil, err
	}
	if err := writeChannelFrame(conn, request); err != nil {
		return nil, err
	}
	response, err := readChannelFrame(conn)
	if err != nil {
		return nil, err
	}
	select {
	case err := <-done:
		return response, err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func serveChannelRequest(conn io.ReadWriter) error {
	raw, err := readChannelFrame(conn)
	if err != nil {
		return err
	}
	var request channelRequest
	if err := decodeChannelJSON(raw, &request); err != nil {
		return err
	}
	if request.RequestID == "" || request.Method == "" || len(request.Params) == 0 || request.Params[0] != '{' {
		return fmt.Errorf("incomplete management request")
	}
	response := channelResponse{Protocol: "fons-control/v1", RequestID: request.RequestID}
	switch {
	case request.Protocol != "fons-control/v1":
		response.Error = &channelError{Code: "UNSUPPORTED_VERSION", Message: "unsupported local protocol", Retry: "never"}
	case request.Method != "host.status":
		response.Error = &channelError{Code: "INVALID_ARGUMENT", Message: "the probe only supports host.status", Retry: "never"}
	default:
		var params map[string]json.RawMessage
		if err := json.Unmarshal(request.Params, &params); err != nil || len(params) != 0 {
			response.Error = &channelError{Code: "INVALID_ARGUMENT", Message: "host.status probe params must be empty", Retry: "never"}
		} else {
			response.OK = true
			response.Result = map[string]any{"state": "probe-ready"}
		}
	}
	encoded, err := json.Marshal(response)
	if err != nil {
		return err
	}
	return writeChannelFrame(conn, encoded)
}

func readChannelFrame(reader io.Reader) ([]byte, error) {
	var prefix [4]byte
	if _, err := io.ReadFull(reader, prefix[:]); err != nil {
		return nil, fmt.Errorf("read frame length: %w", err)
	}
	length := binary.BigEndian.Uint32(prefix[:])
	if length == 0 || length > channelFrameLimit {
		return nil, fmt.Errorf("invalid management frame length %d", length)
	}
	raw := make([]byte, int(length))
	if _, err := io.ReadFull(reader, raw); err != nil {
		return nil, fmt.Errorf("read frame body: %w", err)
	}
	return raw, nil
}

func writeChannelFrame(writer io.Writer, raw []byte) error {
	if len(raw) == 0 || len(raw) > channelFrameLimit {
		return fmt.Errorf("invalid management frame length %d", len(raw))
	}
	var frame bytes.Buffer
	if err := binary.Write(&frame, binary.BigEndian, uint32(len(raw))); err != nil {
		return err
	}
	frame.Write(raw)
	_, err := io.Copy(writer, &frame)
	return err
}

func decodeChannelJSON(raw []byte, destination any) error {
	if !utf8.Valid(raw) {
		return fmt.Errorf("management JSON is not UTF-8")
	}
	scanner := json.NewDecoder(bytes.NewReader(raw))
	if err := scanChannelValue(scanner); err != nil {
		return err
	}
	if _, err := scanner.Token(); err != io.EOF {
		return fmt.Errorf("management JSON has trailing data")
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return fmt.Errorf("management JSON must be an object")
	}
	var names []string
	switch destination.(type) {
	case *channelRequest:
		names = []string{"protocol", "request_id", "method", "params"}
	case *channelResponse:
		names = []string{"protocol", "request_id", "ok", "result", "error"}
	default:
		return fmt.Errorf("unknown management message type")
	}
	if len(fields) != len(names) {
		return fmt.Errorf("management JSON has missing or unknown fields")
	}
	for _, name := range names {
		if _, ok := fields[name]; !ok {
			return fmt.Errorf("management JSON lacks exact field %q", name)
		}
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	return decoder.Decode(destination)
}

func scanChannelValue(decoder *json.Decoder) error {
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	delim, isDelim := token.(json.Delim)
	if !isDelim {
		return nil
	}
	switch delim {
	case '{':
		seen := map[string]bool{}
		for decoder.More() {
			token, err := decoder.Token()
			if err != nil {
				return err
			}
			key, ok := token.(string)
			if !ok || seen[key] {
				return fmt.Errorf("management JSON has invalid or duplicate key %q", key)
			}
			seen[key] = true
			if err := scanChannelValue(decoder); err != nil {
				return err
			}
		}
	case '[':
		for decoder.More() {
			if err := scanChannelValue(decoder); err != nil {
				return err
			}
		}
	default:
		return fmt.Errorf("unexpected JSON delimiter")
	}
	_, err = decoder.Token()
	return err
}
