package controlwire

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"fons.dev/fons/internal/fault"
)

func testFrame(body []byte) []byte {
	out := make([]byte, 4+len(body))
	binary.BigEndian.PutUint32(out[:4], uint32(len(body)))
	copy(out[4:], body)
	return out
}

func TestReadFrameLengthAndTruncationBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name  string
		data  []byte
		valid bool
	}{
		{"one-byte", testFrame([]byte("x")), true},
		{"exact-maximum", testFrame(bytes.Repeat([]byte("x"), MaxFrame)), true},
		{"zero-length", []byte{0, 0, 0, 0}, false},
		{"oversized-declaration", []byte{0, 16, 0, 1}, false},
		{"empty-header", nil, false},
		{"truncated-header", []byte{0, 0, 1}, false},
		{"truncated-body", []byte{0, 0, 0, 4, 'a', 'b'}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body, err := ReadFrame(bytes.NewReader(tc.data))
			if tc.valid {
				if err != nil || !bytes.Equal(body, tc.data[4:]) {
					t.Fatalf("valid frame: length=%d error=%v", len(body), err)
				}
			} else if err == nil {
				t.Fatalf("invalid frame accepted: length=%d", len(body))
			}
		})
	}
}

type shortFrameWriter struct {
	bytes.Buffer
	max  int
	zero bool
	err  error
}

func (w *shortFrameWriter) Write(p []byte) (int, error) {
	if w.err != nil {
		return 0, w.err
	}
	if w.zero {
		return 0, nil
	}
	if len(p) > w.max {
		p = p[:w.max]
	}
	return w.Buffer.Write(p)
}

func TestWriteFrameHandlesShortWritesAndBounds(t *testing.T) {
	w := &shortFrameWriter{max: 2}
	payload := []byte("a fragmented payload")
	if err := WriteFrame(w, payload); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(w.Bytes(), testFrame(payload)) {
		t.Fatal("short writes lost frame bytes")
	}
	if err := WriteFrame(&shortFrameWriter{zero: true}, payload); !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("zero progress: %v", err)
	}
	sentinel := errors.New("write failed")
	if err := WriteFrame(&shortFrameWriter{err: sentinel}, payload); !errors.Is(err, sentinel) {
		t.Fatalf("write cause lost: %v", err)
	}
	for _, payload := range [][]byte{nil, bytes.Repeat([]byte("x"), MaxFrame+1)} {
		var out bytes.Buffer
		if err := WriteFrame(&out, payload); err == nil || out.Len() != 0 {
			t.Fatalf("invalid length wrote %d bytes: %v", out.Len(), err)
		}
	}
}

func servePayload(t *testing.T, payload []byte) (Response, error, int32) {
	t.Helper()
	server, client := net.Pipe()
	defer client.Close()
	if err := client.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	done := make(chan struct{})
	s := NewServer(nil, func(context.Context, Request) (any, error) {
		calls.Add(1)
		return map[string]bool{"handled": true}, nil
	})
	go func() { defer close(done); defer server.Close(); s.serveOne(context.Background(), server) }()
	defer func() {
		client.Close()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Error("server did not finish")
		}
	}()
	if _, err := client.Write(testFrame(payload)); err != nil {
		t.Fatalf("request write: %v", err)
	}
	body, err := ReadFrame(client)
	var response Response
	if err == nil {
		err = json.Unmarshal(body, &response)
	}
	return response, err, calls.Load()
}

func TestServerRejectsInvalidEnvelopesWithoutExecution(t *testing.T) {
	for _, tc := range []struct {
		name, body, code string
		closed           bool
	}{
		{"unsupported-protocol", `{"protocol":"fons-control/v2","request_id":"request-1","method":"host.status","params":{}}`, "UNSUPPORTED_VERSION", false},
		{"unknown-field", `{"protocol":"fons-control/v1","request_id":"request-1","method":"host.status","params":{},"identity":"administrator"}`, "INVALID_ARGUMENT", false},
		{"missing-params", `{"protocol":"fons-control/v1","request_id":"request-1","method":"host.status"}`, "INVALID_ARGUMENT", false},
		{"array-params", `{"protocol":"fons-control/v1","request_id":"request-1","method":"host.status","params":[]}`, "INVALID_ARGUMENT", false},
		{"null-params", `{"protocol":"fons-control/v1","request_id":"request-1","method":"host.status","params":null}`, "INVALID_ARGUMENT", false},
		{"null-protocol", `{"protocol":null,"request_id":"request-1","method":"host.status","params":{}}`, "INVALID_ARGUMENT", false},
		{"duplicate-field", `{"protocol":"fons-control/v1","request_id":"request-1","request_id":"request-2","method":"host.status","params":{}}`, "", true},
		{"duplicate-nested-field", `{"protocol":"fons-control/v1","request_id":"request-1","method":"host.status","params":{"x":1,"x":2}}`, "INVALID_ARGUMENT", false},
		{"invalid-UTF8", string(append([]byte(`{"protocol":"fons-control/v1","request_id":"request-1","method":"host.status","params":{"x":"`), append([]byte{0xff}, []byte(`"}}`)...)...)), "", true},
		{"unpaired-surrogate", `{"protocol":"fons-control/v1","request_id":"request-1","method":"host.status","params":{"x":"\ud800"}}`, "INVALID_ARGUMENT", false},
		{"trailing-value", `{"protocol":"fons-control/v1","request_id":"request-1","method":"host.status","params":{}} {}`, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response, err, calls := servePayload(t, []byte(tc.body))
			if calls != 0 {
				t.Fatalf("malformed frame invoked handler %d times", calls)
			}
			if tc.closed {
				if err == nil {
					t.Fatalf("ambiguous input received response: %+v", response)
				}
				return
			}
			if err != nil || response.OK || response.Error == nil || response.Error.Code != tc.code || response.RequestID != "request-1" || response.Error.RequestID != "request-1" || string(response.Result) != "null" {
				t.Fatalf("rejection: %+v %v", response, err)
			}
			if strings.Contains(response.Error.Message, "administrator") {
				t.Fatal("request secret echoed in public error")
			}
		})
	}
}

func TestServerAcceptsExactlyMaximumPayload(t *testing.T) {
	prefix := `{"protocol":"fons-control/v1","request_id":"request-max","method":"host.status","params":{"padding":"`
	suffix := `"}}`
	payload := []byte(prefix + strings.Repeat("x", MaxFrame-len(prefix)-len(suffix)) + suffix)
	response, err, calls := servePayload(t, payload)
	if len(payload) != MaxFrame || err != nil || calls != 1 || !response.OK || response.RequestID != "request-max" {
		t.Fatalf("maximum valid frame: bytes=%d calls=%d response=%+v error=%v", len(payload), calls, response, err)
	}
}

func TestServerMalformedFrameNeverInvokesHandler(t *testing.T) {
	for _, tc := range []struct {
		name string
		data []byte
	}{
		{"truncated-header", []byte{0, 0}},
		{"truncated-body", []byte{0, 0, 0, 8, '{', '}'}},
		{"zero", []byte{0, 0, 0, 0}},
		{"oversized", []byte{0, 16, 0, 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, client := net.Pipe()
			var calls atomic.Int32
			done := make(chan struct{})
			client.SetDeadline(time.Now().Add(time.Second))
			s := NewServer(nil, func(context.Context, Request) (any, error) { calls.Add(1); return nil, nil })
			go func() { defer close(done); defer server.Close(); s.serveOne(context.Background(), server) }()
			client.Write(tc.data)
			client.Close()
			select {
			case <-done:
			case <-time.After(2 * time.Second):
				server.Close()
				t.Fatal("truncated frame did not terminate")
			}
			if calls.Load() != 0 {
				t.Fatal("malformed frame executed")
			}
		})
	}
}

// recordingConn makes fragmented delivery deterministic without waiting for a
// real five-second timeout. A fragment must never renew the input deadline.
type recordingConn struct {
	input          *bytes.Reader
	output         bytes.Buffer
	readDeadlines  []time.Time
	writeDeadlines []time.Time
	maxRead        int
}

func (c *recordingConn) Read(p []byte) (int, error) {
	if len(p) > c.maxRead {
		p = p[:c.maxRead]
	}
	return c.input.Read(p)
}
func (c *recordingConn) Write(p []byte) (int, error) { return c.output.Write(p) }
func (c *recordingConn) Close() error                { return nil }
func (c *recordingConn) LocalAddr() net.Addr         { return nil }
func (c *recordingConn) RemoteAddr() net.Addr        { return nil }
func (c *recordingConn) SetDeadline(time.Time) error { return nil }
func (c *recordingConn) SetReadDeadline(d time.Time) error {
	c.readDeadlines = append(c.readDeadlines, d)
	return nil
}
func (c *recordingConn) SetWriteDeadline(d time.Time) error {
	c.writeDeadlines = append(c.writeDeadlines, d)
	return nil
}

func TestServerFragmentsShareOneTotalReadDeadline(t *testing.T) {
	payload := []byte(`{"protocol":"fons-control/v1","request_id":"fragmented","method":"host.status","params":{}}`)
	c := &recordingConn{input: bytes.NewReader(testFrame(payload)), maxRead: 1}
	calls := 0
	s := NewServer(nil, func(context.Context, Request) (any, error) { calls++; return true, nil })
	before := time.Now()
	s.serveOne(context.Background(), c)
	after := time.Now()
	if calls != 1 || len(c.readDeadlines) != 1 || len(c.writeDeadlines) != 1 {
		t.Fatalf("fragmentation renewed deadlines: calls=%d read=%d write=%d", calls, len(c.readDeadlines), len(c.writeDeadlines))
	}
	if d := c.readDeadlines[0]; d.Before(before.Add(ReadTimeout)) || d.After(after.Add(ReadTimeout)) {
		t.Fatalf("input deadline not bounded from initial read: %s", d)
	}
	if _, err := ReadFrame(&c.output); err != nil {
		t.Fatalf("fragmented valid request failed: %v", err)
	}
}

func TestServerProcessesOnlyOneRequestPerConnection(t *testing.T) {
	first := []byte(`{"protocol":"fons-control/v1","request_id":"first","method":"host.status","params":{}}`)
	second := []byte(`{"protocol":"fons-control/v1","request_id":"second","method":"host.stop","params":{}}`)
	c := &recordingConn{input: bytes.NewReader(append(testFrame(first), testFrame(second)...)), maxRead: MaxFrame}
	ids := []string{}
	s := NewServer(nil, func(_ context.Context, r Request) (any, error) { ids = append(ids, r.RequestID); return true, nil })
	s.serveOne(context.Background(), c)
	if len(ids) != 1 || ids[0] != "first" {
		t.Fatalf("connection executed multiple requests: %v", ids)
	}
	body, err := ReadFrame(&c.output)
	if err != nil {
		t.Fatal(err)
	}
	var response Response
	if err = json.Unmarshal(body, &response); err != nil || response.RequestID != "first" {
		t.Fatalf("first reply: %+v %v", response, err)
	}
	if c.output.Len() != 0 {
		t.Fatal("connection emitted more than one response")
	}
}

type queueListener struct {
	input  chan net.Conn
	closed chan struct{}
	once   sync.Once
}

func (l *queueListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.input:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}
func (l *queueListener) Close() error   { l.once.Do(func() { close(l.closed) }); return nil }
func (l *queueListener) Addr() net.Addr { return &net.UnixAddr{Name: "test-control", Net: "unix"} }

type startedReadConn struct {
	net.Conn
	started chan struct{}
	once    sync.Once
}

func (c *startedReadConn) SetReadDeadline(d time.Time) error {
	c.once.Do(func() { close(c.started) })
	return c.Conn.SetReadDeadline(d)
}

func TestServerBoundsOpenConnections(t *testing.T) {
	listener := &queueListener{input: make(chan net.Conn), closed: make(chan struct{})}
	var calls atomic.Int32
	s := NewServer(listener, func(context.Context, Request) (any, error) { calls.Add(1); return nil, nil })
	serveDone := make(chan error, 1)
	go func() { serveDone <- s.Serve(context.Background()) }()
	clients := []net.Conn{}
	defer func() {
		for _, c := range clients {
			c.Close()
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := s.Close(ctx); err != nil {
			t.Errorf("server cleanup: %v", err)
		}
		select {
		case err := <-serveDone:
			if err != nil {
				t.Errorf("serve shutdown: %v", err)
			}
		case <-ctx.Done():
			t.Error("accept loop did not stop")
		}
	}()
	for i := 0; i < 32; i++ {
		server, client := net.Pipe()
		clients = append(clients, client)
		started := make(chan struct{})
		select {
		case listener.input <- &startedReadConn{Conn: server, started: started}:
		case <-time.After(2 * time.Second):
			server.Close()
			t.Fatal("accept loop stalled")
		}
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			server.Close()
			t.Fatalf("connection %d did not reach bounded read", i)
		}
	}
	server, client := net.Pipe()
	clients = append(clients, client)
	client.SetReadDeadline(time.Now().Add(time.Second))
	select {
	case listener.input <- server:
	case <-time.After(2 * time.Second):
		server.Close()
		t.Fatal("overflow accept stalled")
	}
	var b [1]byte
	if _, err := client.Read(b[:]); !errors.Is(err, io.EOF) {
		t.Fatalf("33rd open connection was not rejected immediately: %v", err)
	}
	if calls.Load() != 0 {
		t.Fatalf("partial input invoked handlers %d times", calls.Load())
	}
}

func callWithPeerResponse(t *testing.T, change func(string) map[string]any) (Response, error) {
	t.Helper()
	server, client := net.Pipe()
	done := make(chan struct{})
	peerErr := make(chan error, 1)
	server.SetDeadline(time.Now().Add(2 * time.Second))
	go func() {
		defer close(done)
		defer server.Close()
		data, err := ReadFrame(server)
		if err != nil {
			peerErr <- err
			return
		}
		var req Request
		if err = json.Unmarshal(data, &req); err != nil {
			peerErr <- err
			return
		}
		body, err := json.Marshal(change(req.RequestID))
		if err == nil {
			err = WriteFrame(server, body)
		}
		peerErr <- err
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	response, err := Call(ctx, client, "host.status", map[string]any{})
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		server.Close()
		t.Fatal("fake response peer did not exit")
	}
	if e := <-peerErr; e != nil {
		t.Fatalf("fake response peer: %v", e)
	}
	return response, err
}

func TestCallValidatesResponseEnvelope(t *testing.T) {
	success := func(id string) map[string]any {
		return map[string]any{"protocol": Protocol, "request_id": id, "ok": true, "result": map[string]bool{"ready": true}, "error": nil}
	}
	for _, tc := range []struct {
		name   string
		modify func(map[string]any, string)
		valid  bool
	}{
		{"valid-success", func(map[string]any, string) {}, true},
		{"missing-result", func(m map[string]any, _ string) { delete(m, "result") }, false},
		{"unknown-field", func(m map[string]any, _ string) { m["debug"] = "private" }, false},
		{"wrong-request-id", func(m map[string]any, _ string) { m["request_id"] = "forged" }, false},
		{"wrong-protocol", func(m map[string]any, _ string) { m["protocol"] = "fons-control/v2" }, false},
		{"success-with-error", func(m map[string]any, id string) {
			e := fault.New("NOT_READY", "test")
			e.RequestID = id
			m["error"] = e
		}, false},
		{"failure-with-result", func(m map[string]any, id string) {
			e := fault.New("NOT_READY", "test")
			e.RequestID = id
			m["ok"] = false
			m["error"] = e
		}, false},
		{"failure-without-error", func(m map[string]any, _ string) { m["ok"] = false; m["result"] = nil }, false},
		{"forged-error-request-id", func(m map[string]any, _ string) {
			e := fault.New("NOT_READY", "test")
			e.RequestID = "forged"
			m["ok"] = false
			m["error"] = e
			m["result"] = nil
		}, false},
		{"valid-error", func(m map[string]any, id string) {
			e := fault.New("NOT_READY", "test")
			e.RequestID = id
			m["ok"] = false
			m["error"] = e
			m["result"] = nil
		}, true},
		{"null-ok", func(m map[string]any, id string) {
			e := fault.New("NOT_READY", "test")
			e.RequestID = id
			m["ok"] = nil
			m["error"] = e
			m["result"] = nil
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response, err := callWithPeerResponse(t, func(id string) map[string]any { m := success(id); tc.modify(m, id); return m })
			if tc.valid && err != nil {
				t.Fatalf("valid response rejected: %+v %v", response, err)
			}
			if !tc.valid && err == nil {
				t.Fatalf("invalid response accepted: %+v", response)
			}
		})
	}
}
