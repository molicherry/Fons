// Package controlwire implements the bounded, one-request fons-control/v1 frame.
package controlwire

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/jsonwire"
)

const Protocol = "fons-control/v1"
const MaxFrame = 1048576
const ReadTimeout = 5 * time.Second

type Request struct {
	Protocol  string          `json:"protocol"`
	RequestID string          `json:"request_id"`
	Method    string          `json:"method"`
	Params    json.RawMessage `json:"params"`
}
type Response struct {
	Protocol  string          `json:"protocol"`
	RequestID string          `json:"request_id"`
	OK        bool            `json:"ok"`
	Result    json.RawMessage `json:"result"`
	Error     *fault.Error    `json:"error"`
}
type Handler func(context.Context, Request) (any, error)

func ID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b[:])
}
func Reply(id string, result any, err error) Response {
	r := Response{Protocol: Protocol, RequestID: id, Result: json.RawMessage("null")}
	if err != nil {
		r.Error = fault.Public(err)
		r.Error.RequestID = id
		return r
	}
	data, e := json.Marshal(result)
	if e != nil {
		return Reply(id, nil, e)
	}
	r.OK = true
	r.Result = data
	return r
}
func ReadFrame(r io.Reader) ([]byte, error) {
	var header [4]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(header[:])
	if n == 0 || n > MaxFrame {
		return nil, fault.New("INVALID_ARGUMENT", "frame.length")
	}
	data := make([]byte, int(n))
	_, err := io.ReadFull(r, data)
	return data, err
}
func WriteFrame(w io.Writer, data []byte) error {
	if len(data) == 0 || len(data) > MaxFrame {
		return fault.New("RESOURCE_EXHAUSTED", "frame.length")
	}
	var h [4]byte
	binary.BigEndian.PutUint32(h[:], uint32(len(data)))
	if err := writeAll(w, h[:]); err != nil {
		return err
	}
	return writeAll(w, data)
}
func writeAll(w io.Writer, data []byte) error {
	for len(data) > 0 {
		n, err := w.Write(data)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		data = data[n:]
	}
	return nil
}

// Server bounds connections as well as payloads. It owns accepted connections,
// and Close waits for handlers before the caller closes storage or its lock.
type Server struct {
	Listener    net.Listener
	Handler     Handler
	limit       chan struct{}
	mu          sync.Mutex
	connections map[net.Conn]bool // true while delivering the final reply
	wg          sync.WaitGroup
	closing     bool
}

func NewServer(l net.Listener, h Handler) *Server {
	return &Server{Listener: l, Handler: h, limit: make(chan struct{}, 32), connections: map[net.Conn]bool{}}
}
func (s *Server) Serve(ctx context.Context) error {
	for {
		c, err := s.Listener.Accept()
		if err != nil {
			s.mu.Lock()
			closing := s.closing
			s.mu.Unlock()
			if closing || ctx.Err() != nil {
				return nil
			}
			return err
		}
		if !s.admit(ctx, c) {
			c.Close()
			continue
		}
		go func() {
			defer func() {
				s.mu.Lock()
				delete(s.connections, c)
				<-s.limit
				s.mu.Unlock()
				c.Close()
				s.wg.Done()
			}()
			s.serveOne(ctx, c)
		}()
	}
}

// A client may consume a complete reply and reconnect before the server's
// Write returns. Only the accept loop waits, and only for an outgoing reply.
// Never start a 33rd handler or queue a goroutine per pending connection.
func (s *Server) admit(ctx context.Context, c net.Conn) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing || ctx.Err() != nil {
		return false
	}
	select {
	case s.limit <- struct{}{}:
	default:
		replying := false
		for _, sending := range s.connections {
			if sending {
				replying = true
				break
			}
		}
		if !replying {
			return false
		}
		s.mu.Unlock()
		acquired := false
		select {
		case s.limit <- struct{}{}:
			acquired = true
		case <-ctx.Done():
		case <-time.After(25 * time.Millisecond):
		}
		s.mu.Lock()
		if !acquired {
			return false
		}
		if s.closing || ctx.Err() != nil {
			<-s.limit
			return false
		}
	}
	s.connections[c] = false
	s.wg.Add(1)
	return true
}

func (s *Server) serveOne(ctx context.Context, c net.Conn) {
	_ = c.SetReadDeadline(time.Now().Add(ReadTimeout))
	data, err := ReadFrame(c)
	if err != nil {
		return
	}
	var request Request
	if err = jsonwire.StrictDecode(data, &request); err != nil {
		if id := identifyRequestID(data); id != "" {
			s.writeReply(c, Reply(id, nil, fault.New("INVALID_ARGUMENT", "control.envelope")))
		}
		return
	}
	var fields map[string]json.RawMessage
	if err = json.Unmarshal(data, &fields); err != nil {
		return
	}
	if len(fields) != 4 || !validID(request.RequestID) || !validID(request.Method) || len(request.Params) == 0 || request.Params[0] != '{' {
		if validID(request.RequestID) {
			s.writeReply(c, Reply(request.RequestID, nil, fault.New("INVALID_ARGUMENT", "control.envelope")))
		}
		return
	}
	var result any
	if request.Protocol != Protocol {
		err = fault.New("UNSUPPORTED_VERSION", "control.protocol")
	} else {
		callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		result, err = s.Handler(callCtx, request)
		cancel()
	}
	response := Reply(request.RequestID, result, err)
	s.writeReply(c, response)
}

// Select only an outer request_id that appears exactly once. Other fields are
// left as raw JSON: an invalid nested payload may still identify its request,
// but neither a duplicate ID nor malformed/invalid-UTF8 JSON selects an ID.
func identifyRequestID(data []byte) string {
	if !utf8.Valid(data) || !json.Valid(data) {
		return ""
	}
	d := json.NewDecoder(bytes.NewReader(data))
	first, err := d.Token()
	if err != nil || first != json.Delim('{') {
		return ""
	}
	id := ""
	seen := false
	for d.More() {
		key, err := d.Token()
		if err != nil {
			return ""
		}
		var raw json.RawMessage
		if err = d.Decode(&raw); err != nil {
			return ""
		}
		if key == "request_id" {
			if seen {
				return ""
			}
			seen = true
			if jsonwire.StrictDecode(raw, &id) != nil {
				return ""
			}
		}
	}
	if !validID(id) {
		return ""
	}
	return id
}
func (s *Server) writeReply(c net.Conn, response Response) {
	encoded, e := json.Marshal(response)
	if e != nil {
		return
	}
	_ = c.SetWriteDeadline(time.Now().Add(ReadTimeout))
	s.mu.Lock()
	if _, tracked := s.connections[c]; tracked {
		s.connections[c] = true
	}
	s.mu.Unlock()
	_ = WriteFrame(c, encoded)
}
func validID(id string) bool {
	return len(id) > 0 && len(id) <= 128 && utf8.ValidString(id) && !strings.ContainsRune(id, 0)
}
func (s *Server) Close(ctx context.Context) error {
	s.mu.Lock()
	s.closing = true
	s.mu.Unlock()
	_ = s.Listener.Close()
	done := make(chan struct{})
	go func() { s.wg.Wait(); close(done) }()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		s.mu.Lock()
		for c := range s.connections {
			_ = c.Close()
		}
		s.mu.Unlock()
		return ctx.Err()
	}
}

func Call(ctx context.Context, conn net.Conn, method string, params any) (Response, error) {
	defer conn.Close()
	var response Response
	p, err := json.Marshal(params)
	if err != nil {
		return response, err
	}
	req := Request{Protocol: Protocol, RequestID: ID(), Method: method, Params: p}
	data, err := json.Marshal(req)
	if err != nil {
		return response, err
	}
	deadline := time.Now().Add(10 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = conn.SetDeadline(deadline)
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if err = WriteFrame(conn, data); err != nil {
		return response, err
	}
	data, err = ReadFrame(conn)
	if err != nil {
		return response, err
	}
	if err = jsonwire.StrictDecode(data, &response); err != nil {
		return response, err
	}
	var fields map[string]json.RawMessage
	if err = json.Unmarshal(data, &fields); err != nil {
		return response, err
	}
	if len(fields) != 5 || response.Protocol != Protocol || response.RequestID != req.RequestID || response.OK == (response.Error != nil) || (!response.OK && !bytes.Equal(bytes.TrimSpace(response.Result), []byte("null"))) || (response.Error != nil && response.Error.RequestID != req.RequestID) {
		return response, errors.New("invalid response envelope")
	}
	return response, nil
}
