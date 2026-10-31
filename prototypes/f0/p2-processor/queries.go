package main

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
)

const (
	maxQueriesPerCall      = 4
	maxOpenQueryHandles    = 2
	maxQueryResponseBytes  = 4096
	maxQueryRequestBytes   = 4096
	blockingQueryGiveUp    = 5 * time.Second
)

// queryServer implements the four read-only imports from fons_query_v1.
// Handles belong to one module instance and are released when it exits.
type queryServer struct {
	mu        sync.Mutex
	sessions  map[string]*querySession
	completed map[string][]string
}

type querySession struct {
	ctx          context.Context
	queries      int
	nextHandle   int32
	handles      map[int32][]byte
	bytes        int
	dependencies []string
}

func newQueryServer() *queryServer {
	return &queryServer{sessions: map[string]*querySession{}, completed: map[string][]string{}}
}

func (s *queryServer) begin(name string, ctx context.Context) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessions[name] = &querySession{ctx: ctx, handles: map[int32][]byte{}}
}

func (s *queryServer) end(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if session, ok := s.sessions[name]; ok {
		s.completed[name] = append([]string(nil), session.dependencies...)
	}
	delete(s.sessions, name)
}

func (s *queryServer) depsOf(name string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.completed[name]...)
}

func (s *queryServer) session(name string) *querySession {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sessions[name]
}

func (s *queryServer) register(ctx context.Context, rt wazero.Runtime) error {
	_, err := rt.NewHostModuleBuilder("fons_query_v1").
		NewFunctionBuilder().WithFunc(s.open).Export("query_open").
		NewFunctionBuilder().WithFunc(s.length).Export("query_len").
		NewFunctionBuilder().WithFunc(s.read).Export("query_read").
		NewFunctionBuilder().WithFunc(s.closeHandle).Export("query_close").
		Instantiate(ctx)
	return err
}

type queryRequest struct {
	Query   string          `json:"query"`
	Version string          `json:"version"`
	Input   json.RawMessage `json:"input"`
}

func (s *queryServer) open(ctx context.Context, mod api.Module, ptr, length uint32) int32 {
	sess := s.session(mod.Name())
	if sess == nil {
		return -6
	}
	if ctx.Err() != nil || sess.ctx.Err() != nil {
		return -5
	}
	if length == 0 || length > maxQueryRequestBytes {
		return -1
	}
	raw, ok := mod.Memory().Read(ptr, length)
	if !ok {
		return -1
	}
	var req queryRequest
	if err := decodeStrict(raw, &req); err != nil {
		return -1
	}
	if req.Query == "" || req.Version == "" || req.Input == nil {
		return -1
	}

	s.mu.Lock()
	sess.queries++
	count := sess.queries
	s.mu.Unlock()
	if count > maxQueriesPerCall {
		return -4
	}

	if req.Query == "example.blocking" {
		select {
		case <-sess.ctx.Done():
			return -5
		case <-time.After(blockingQueryGiveUp):
			return -6
		}
	}
	if req.Query != "example.row_count" {
		return -6
	}

	payload := []byte(`{"ok":true,"value":{"rows":"42"}}`)

	s.mu.Lock()
	defer s.mu.Unlock()
	if len(sess.handles) >= maxOpenQueryHandles {
		return -4
	}
	if sess.bytes+len(payload) > maxQueryResponseBytes {
		return -4
	}
	sess.bytes += len(payload)
	sess.dependencies = append(sess.dependencies, req.Query+"@"+req.Version)
	sess.nextHandle++
	handle := sess.nextHandle
	sess.handles[handle] = payload
	return handle
}

func (s *queryServer) length(ctx context.Context, mod api.Module, handle int32) int32 {
	sess := s.session(mod.Name())
	if sess == nil {
		return -6
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	payload, ok := sess.handles[handle]
	if !ok {
		return -3
	}
	return int32(len(payload))
}

func (s *queryServer) read(ctx context.Context, mod api.Module, handle int32, dst, capacity uint32) int32 {
	sess := s.session(mod.Name())
	if sess == nil {
		return -6
	}
	s.mu.Lock()
	payload, ok := sess.handles[handle]
	s.mu.Unlock()
	if !ok {
		return -3
	}
	if int(capacity) < len(payload) {
		return -2
	}
	if !mod.Memory().Write(dst, payload) {
		return -1
	}
	return int32(len(payload))
}

func (s *queryServer) closeHandle(ctx context.Context, mod api.Module, handle int32) int32 {
	sess := s.session(mod.Name())
	if sess == nil {
		return -6
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := sess.handles[handle]; !ok {
		return -3
	}
	delete(sess.handles, handle)
	return 0
}
