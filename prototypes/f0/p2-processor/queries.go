package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
)

const (
	maxQueriesPerCall     = 4
	maxOpenQueryHandles   = 2
	maxQueryResponseBytes = 4096
	maxQueryRequestBytes  = 4096
	blockingQueryGiveUp   = 5 * time.Second
)

// queryGrant is a deliberately small, trusted Host fixture, not guest input.
// Keys include the exact registered operation version. An explicit empty grant
// denies all queries; the default fixture grants only the two read-only probes.
type queryGrant struct {
	Principal      string
	AllowedQueries map[string]bool
}

type queryGrantKey struct{}

func withQueryGrant(ctx context.Context, grant queryGrant) context.Context {
	return context.WithValue(ctx, queryGrantKey{}, grant)
}

func defaultQueryGrant() queryGrant {
	return queryGrant{Principal: "fixture-reader", AllowedQueries: map[string]bool{
		"example.row_count@1.0.0": true,
		"example.blocking@1.0.0":  true,
	}}
}

// queryServer implements the four read-only imports from fons_query_v1.
// Handles belong to one module instance and are released when it exits.
type queryServer struct {
	mu                  sync.Mutex
	sessions            map[string]*querySession
	completed           map[string][]string
	databaseConfigured  bool
	databaseConfig      *pgx.ConnConfig
	databaseConnections int
}

type querySession struct {
	ctx          context.Context
	grant        queryGrant
	queries      int
	waiting      int
	nextHandle   int32
	handles      map[int32][]byte
	bytes        int
	dependencies []string
}

type queryStats struct {
	Sessions            int
	Handles             int
	Completed           int
	BlockedImports      int
	DatabaseConnections int
}

func newQueryServer() *queryServer {
	return &queryServer{sessions: map[string]*querySession{}, completed: map[string][]string{}}
}

func (s *queryServer) begin(name string, ctx context.Context) {
	grant, present := ctx.Value(queryGrantKey{}).(queryGrant)
	if !present {
		grant = defaultQueryGrant()
	}
	// Copy the grant so later mutation outside the invocation cannot silently
	// expand this instance's authorization.
	allowed := make(map[string]bool, len(grant.AllowedQueries))
	for key, value := range grant.AllowedQueries {
		allowed[key] = value
	}
	grant.AllowedQueries = allowed
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.completed, name)
	s.sessions[name] = &querySession{ctx: ctx, grant: grant, handles: map[int32][]byte{}}
}

func (s *queryServer) end(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if session, ok := s.sessions[name]; ok {
		s.completed[name] = append([]string(nil), session.dependencies...)
	}
	delete(s.sessions, name)
}

// depsOf transfers the completed dependency set to the caller. Keeping a copy
// for every old invocation would make the supposedly reclaimed runner grow.
func (s *queryServer) depsOf(name string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	dependencies := s.completed[name]
	delete(s.completed, name)
	return append([]string(nil), dependencies...)
}

func (s *queryServer) stats() queryStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	result := queryStats{Sessions: len(s.sessions), Completed: len(s.completed), DatabaseConnections: s.databaseConnections}
	for _, session := range s.sessions {
		result.Handles += len(session.handles)
		result.BlockedImports += session.waiting
	}
	return result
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
	// Every attempt counts, including malformed memory, encoding and structure.
	// This check must precede all guest-controlled decoding work.
	s.mu.Lock()
	sess.queries++
	count := sess.queries
	s.mu.Unlock()
	if ctx.Err() != nil || sess.ctx.Err() != nil {
		return -5
	}
	if count > maxQueriesPerCall {
		return -4
	}
	if length == 0 || length > maxQueryRequestBytes || mod.Memory() == nil {
		return -1
	}
	raw, ok := mod.Memory().Read(ptr, length)
	if !ok {
		return -1
	}
	raw = append([]byte(nil), raw...)
	if !utf8.Valid(raw) {
		return -1
	}
	var fields map[string]json.RawMessage
	if err := decodeStrict(raw, &fields); err != nil || len(fields) != 3 {
		return -1
	}
	for _, required := range []string{"query", "version", "input"} {
		if _, present := fields[required]; !present {
			return -1
		}
	}
	var req queryRequest
	if err := decodeStrict(raw, &req); err != nil {
		return -1
	}
	if req.Query == "" || req.Version == "" || req.Input == nil {
		return -1
	}

	operation := req.Query + "@" + req.Version
	var payload []byte
	dependency := ""
	if sess.grant.Principal == "" || !sess.grant.AllowedQueries[operation] {
		payload = queryFailure("FORBIDDEN", "query is not available to this invocation")
	} else if req.Version != "1.0.0" {
		payload = queryFailure("UNSUPPORTED_VERSION", "query contract version is not registered")
	} else if req.Query == "example.blocking" {
		if code := s.blockingQuery(ctx, sess); code != 0 {
			return code
		}
		payload = []byte(`{"ok":true,"value":{"rows":"0"}}`)
		dependency = operation
	} else if req.Query == "example.row_count" {
		payload = []byte(`{"ok":true,"value":{"rows":"42"}}`)
		dependency = operation
	} else {
		payload = queryFailure("NOT_FOUND", "query is not registered")
	}
	if ctx.Err() != nil || sess.ctx.Err() != nil {
		return -5
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sessions[mod.Name()] != sess {
		return -5
	}
	if len(sess.handles) >= maxOpenQueryHandles || sess.bytes+len(payload) > maxQueryResponseBytes {
		return -4
	}
	sess.bytes += len(payload)
	if dependency != "" {
		sess.dependencies = append(sess.dependencies, dependency)
	}
	sess.nextHandle++
	handle := sess.nextHandle
	sess.handles[handle] = payload
	return handle
}

// configureDatabase selects the real PostgreSQL wait fixture. A missing DSN
// leaves the controlled timer fixture available for unit tests only; the parent
// experiment must not count that mode as the A06-04 database-waiting case.
func (s *queryServer) configureDatabase(dsn string) error {
	config, err := pgx.ParseConfig(dsn)
	if err != nil {
		return fmt.Errorf("invalid PostgreSQL fixture configuration")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	connection, err := pgx.ConnectConfig(ctx, config.Copy())
	if err != nil {
		return fmt.Errorf("PostgreSQL fixture unavailable (connection check failed)")
	}
	defer closeQueryConnection(connection)
	var probe int
	if err := connection.QueryRow(ctx, "select 1").Scan(&probe); err != nil || probe != 1 {
		return fmt.Errorf("PostgreSQL fixture unavailable (read check failed)")
	}
	s.mu.Lock()
	s.databaseConfig = config.Copy()
	s.databaseConfigured = true
	s.mu.Unlock()
	return nil
}

func (s *queryServer) databaseMode() map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.databaseConfig == nil {
		return map[string]any{"mode": "controlled-timer", "a06_04_database_wait": "blocked"}
	}
	return map[string]any{"mode": "postgresql", "host": s.databaseConfig.Host, "port": s.databaseConfig.Port}
}

func queryMetadata() map[string]string {
	return map[string]string{
		"source_id":           "f0.fixed-row-count",
		"generation":          "fixture-generation-1",
		"collection_revision": "1",
		"consistency":         "immutable fixture of 42 rows",
	}
}

func closeQueryConnection(connection *pgx.Conn) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = connection.Close(ctx)
}

func (s *queryServer) blockingQuery(ctx context.Context, sess *querySession) int32 {
	s.mu.Lock()
	config := s.databaseConfig
	if config != nil {
		config = config.Copy()
	}
	s.mu.Unlock()
	callCtx, cancel := context.WithCancel(sess.ctx)
	stop := context.AfterFunc(ctx, cancel)
	defer func() { stop(); cancel() }()
	if config == nil {
		s.mu.Lock()
		sess.waiting++
		s.mu.Unlock()
		defer func() { s.mu.Lock(); sess.waiting--; s.mu.Unlock() }()
		timer := time.NewTimer(blockingQueryGiveUp)
		defer timer.Stop()
		select {
		case <-callCtx.Done():
			return -5
		case <-timer.C:
			return -6
		}
	}
	connection, err := pgx.ConnectConfig(callCtx, config)
	if err != nil {
		if callCtx.Err() != nil {
			return -5
		}
		return -6
	}
	s.mu.Lock()
	s.databaseConnections++
	s.mu.Unlock()
	defer func() {
		closeQueryConnection(connection)
		s.mu.Lock()
		s.databaseConnections--
		s.mu.Unlock()
	}()
	observer, err := pgx.ConnectConfig(callCtx, config.Copy())
	if err != nil {
		if callCtx.Err() != nil {
			return -5
		}
		return -6
	}
	s.mu.Lock()
	s.databaseConnections++
	s.mu.Unlock()
	watchCtx, stopWatch := context.WithCancel(callCtx)
	defer stopWatch()
	watchDone := make(chan struct{})
	go func() {
		defer close(watchDone)
		defer func() {
			closeQueryConnection(observer)
			s.mu.Lock()
			s.databaseConnections--
			s.mu.Unlock()
		}()
		tick := time.NewTicker(time.Millisecond)
		defer tick.Stop()
		for {
			var waiting bool
			observeErr := observer.QueryRow(watchCtx,
				"select state = 'active' and wait_event = 'PgSleep' from pg_stat_activity where pid = $1",
				int32(connection.PgConn().PID())).Scan(&waiting)
			if observeErr != nil {
				return
			}
			if waiting {
				// Only a server-observed PgSleep wait counts as ready. A
				// successful connection or a locally started goroutine does not.
				s.mu.Lock()
				sess.waiting++
				s.mu.Unlock()
				defer func() { s.mu.Lock(); sess.waiting--; s.mu.Unlock() }()
				<-watchCtx.Done()
				return
			}
			select {
			case <-watchCtx.Done():
				return
			case <-tick.C:
			}
		}
	}()
	_, err = connection.Exec(callCtx, "select pg_sleep(10)")
	stopWatch()
	select {
	case <-watchDone:
	case <-time.After(time.Second):
		return -6
	}
	if callCtx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return -5
	}
	if err != nil {
		return -6
	}
	return 0
}

func queryFailure(code, message string) []byte {
	encoded, _ := json.Marshal(struct {
		OK    bool `json:"ok"`
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}{Error: struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}{Code: code, Message: message}})
	return encoded
}

func (s *queryServer) length(ctx context.Context, mod api.Module, handle int32) int32 {
	sess := s.session(mod.Name())
	if sess == nil {
		return -6
	}
	if ctx.Err() != nil || sess.ctx.Err() != nil {
		return -5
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
	if ctx.Err() != nil || sess.ctx.Err() != nil {
		return -5
	}
	s.mu.Lock()
	payload, ok := sess.handles[handle]
	s.mu.Unlock()
	if !ok {
		return -3
	}
	if capacity < uint32(len(payload)) {
		return -2
	}
	if mod.Memory() == nil {
		return -1
	}
	// Validate the complete advertised buffer using unsigned wasm32 bounds.
	if _, ok := mod.Memory().Read(dst, capacity); !ok {
		return -1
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
	if ctx.Err() != nil || sess.ctx.Err() != nil {
		return -5
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := sess.handles[handle]; !ok {
		return -3
	}
	delete(sess.handles, handle)
	return 0
}
