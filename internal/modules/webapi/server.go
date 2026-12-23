//go:build fons_web && (linux || windows)

package webapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"regexp"
	"strings"
	"time"

	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/jsonwire"
	"fons.dev/fons/internal/plugin/react"
)

const prefix = "/api/fons/v1/"

type API struct {
	Command, Query, Version, WriteSlot string
	ValidateTarget                     func(json.RawMessage) (json.RawMessage, error)
	Read                               func(context.Context, Subject, json.RawMessage) (json.RawMessage, error)
	Window                             func(context.Context, Subject) (core.Window, error)
	Invoke                             func(context.Context, Subject, string, json.RawMessage) (core.Result, error)
	Result                             func(context.Context, Subject, string) (core.Result, error)
	SourceRevision                     func(context.Context) (int64, error)
}

func (a API) compatible(v string) error {
	if v != a.Version {
		return fault.New("UNSUPPORTED_VERSION", "web.contract")
	}
	return nil
}

type Server struct {
	gate            *core.Admission
	ui              *react.Manager
	api             API
	auth            sessions
	hub             hub
	address, cookie string
	slots, streams  chan struct{}
}

func New(gate *core.Admission, ui *react.Manager, api API, addr string) (*Server, error) {
	host, port, e := net.SplitHostPort(addr)
	if e != nil || host != "127.0.0.1" || port == "" || gate == nil || ui == nil || api.Command == "" || api.Query == "" || api.Version == "" || api.WriteSlot == "" || api.ValidateTarget == nil || api.Read == nil || api.Window == nil || api.Invoke == nil || api.Result == nil || api.SourceRevision == nil {
		return nil, invalid("configuration")
	}
	return &Server{gate: gate, ui: ui, api: api, auth: sessions{issued: map[string]record{}}, address: addr, cookie: "fons_" + port, slots: make(chan struct{}, 64), streams: make(chan struct{}, 64)}, nil
}

var status = map[string]int{"INVALID_ARGUMENT": 400, "UNAUTHENTICATED": 401, "FORBIDDEN": 403, "NOT_FOUND": 404, "CONFLICT": 409, "STALE_PLAN": 409, "UNSUPPORTED_VERSION": 409, "RESOURCE_EXHAUSTED": 429, "NOT_READY": 503, "DEPENDENCY_BLOCKED": 503, "OWNERSHIP_LOST": 503, "DEADLINE_EXCEEDED": 504, "COMMIT_UNKNOWN": 503, "INTERNAL": 500}
var keyFormat = regexp.MustCompile(`^[a-f0-9]{32}$`)
var opFormat = regexp.MustCompile(`^[a-f0-9]{32}\.[0-9]{13}\.[a-f0-9]{32}$`)

func invalid(reason string) error { return fault.New("INVALID_ARGUMENT", "web."+reason) }
func (s *Server) failure(w http.ResponseWriter, rid, op string, e error) {
	f := fault.Public(e)
	action := "none"
	switch f.Code {
	case "UNAUTHENTICATED":
		action = "authenticate"
	case "STALE_PLAN", "UNSUPPORTED_VERSION":
		action = "refresh"
	case "CONFLICT":
		action = "requery"
	default:
		if f.Retry == "reconcile" {
			action = "reconcile"
		} else if f.Retry == "same-operation" {
			action = "retry_same_operation"
		}
	}
	value := map[string]any{"request_id": rid, "error": map[string]any{"code": f.Code, "message": f.Message, "retry": f.Retry, "retryable": f.Retry == "same-operation", "action": action}}
	if opFormat.MatchString(op) {
		value["operation_id"] = op
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status[f.Code])
	_ = json.NewEncoder(w).Encode(value)
}
func jsonBody(r *http.Request) ([]byte, error) {
	typ, p, e := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if e != nil || typ != "application/json" || len(p) > 1 || len(p) == 1 && !strings.EqualFold(p["charset"], "utf-8") || r.Header.Get("Content-Encoding") != "" {
		return nil, invalid("content")
	}
	b, e := io.ReadAll(io.LimitReader(r.Body, 65537))
	if e != nil || len(b) == 0 {
		return nil, invalid("body")
	}
	if len(b) > 65536 {
		return nil, fault.New("RESOURCE_EXHAUSTED", "web.request")
	}
	if jsonwire.Validate(b) != nil {
		return nil, invalid("json")
	}
	return b, nil
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	id := core.Identity()
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Request-ID", id)
	origin := r.Header.Get("Origin")
	if r.Host != s.address || origin != "" && origin != "http://"+s.address || len(r.Header.Values("Origin")) > 1 ||
		r.Method != "GET" && origin == "" || r.URL.RawQuery != "" || r.URL.RawPath != "" || strings.Contains(r.URL.Path, "%") ||
		r.Header.Get("Sec-Fetch-Site") == "cross-site" || len(r.Header.Values("Authorization")) > 1 || len(r.Header.Values("X-Fons-Session")) > 1 || len(r.Header.Values("X-Fons-Reservation")) > 1 {
		s.failure(w, id, "", fault.New("FORBIDDEN", "web.origin"))
		return
	}
	path := r.URL.Path
	sessionsPath := prefix + "query-sessions/"
	slot := s.slots
	if strings.HasPrefix(path, sessionsPath) && strings.HasSuffix(path, "/events") {
		slot = s.streams
	}
	select {
	case slot <- struct{}{}:
		defer func() { <-slot }()
	default:
		s.failure(w, id, "", fault.New("RESOURCE_EXHAUSTED", "web.connections"))
		return
	}
	if slot == s.streams && r.Method == "GET" {
		key := strings.TrimSuffix(strings.TrimPrefix(path, sessionsPath), "/events")
		if len(key) != 32 {
			s.failure(w, id, "", invalid("session"))
			return
		}
		s.stream(w, r, key, id)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(5 * time.Second))
	r = r.WithContext(ctx)
	switch {
	case path == "/" && r.Method == "GET":
		s.shell(w)
		return
	case strings.HasPrefix(path, "/assets/plugins/") && r.Method == "GET":
		release, name, ok := strings.Cut(strings.TrimPrefix(path, "/assets/plugins/"), "/")
		if !ok {
			s.failure(w, id, "", invalid("asset"))
			return
		}
		data, e := s.ui.Asset(ctx, release, name)
		if e != nil {
			s.failure(w, id, "", e)
			return
		}
		typ := "text/javascript; charset=utf-8"
		if strings.HasSuffix(name, ".css") {
			typ = "text/css; charset=utf-8"
		}
		w.Header().Set("Content-Type", typ)
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		_, _ = w.Write(data)
		return
	case path == prefix+"session":
		s.session(w, r, id)
		return
	}
	var raw []byte
	if r.Method == "POST" {
		var e error
		raw, e = jsonBody(r)
		if e != nil {
			s.failure(w, id, "", e)
			return
		}
	}
	var op string
	err := s.gate.Shared(ctx, func(c context.Context) error {
		user, e := s.authenticate(r)
		if e != nil {
			return e
		}
		if path == prefix+"query-sessions" {
			key := r.Header.Get("X-Fons-Reservation")
			if (key != "" || r.Method == "DELETE") && !keyFormat.MatchString(key) {
				return invalid("reservation")
			}
			if r.Method == "DELETE" {
				s.hub.cancel(user.Session, key)
				w.WriteHeader(http.StatusNoContent)
				return nil
			}
		}
		if r.Method == "DELETE" && strings.HasPrefix(path, sessionsPath) {
			key := strings.TrimPrefix(path, sessionsPath)
			if len(key) != 32 {
				return invalid("session")
			}
			s.hub.drop(user.Session, key, "session_expired")
			w.WriteHeader(http.StatusNoContent)
			return nil
		}
		var value any
		if r.Method == "GET" && path == prefix+"ui/manifest" {
			manifest, e := s.manifest(c, user)
			if e != nil {
				return e
			}
			tag := `"` + manifest.Revision + `"`
			w.Header().Set("Cache-Control", "private, no-cache")
			w.Header().Set("Vary", "Cookie, Authorization")
			w.Header().Set("ETag", tag)
			w.Header().Set("X-Fons-Session", user.Session)
			w.Header().Set("X-Fons-Role", user.Role)
			w.Header().Set("X-Fons-Subject", user.Name)
			if tag == r.Header.Get("If-None-Match") {
				w.WriteHeader(http.StatusNotModified)
				return nil
			}
			value = manifest
		} else {
			out, e := s.business(c, user, r.Method, path, r.Header.Get("X-Fons-Reservation"), raw, &op)
			if e != nil {
				return e
			}
			out["request_id"] = id
			value = out
		}
		if _, e = s.auth.resolve(user.Session, time.Now()); e != nil {
			return e
		}
		b, e := json.Marshal(value)
		if e != nil {
			return errors.New("invalid response")
		}
		if len(b) > 262144 {
			return fault.New("RESOURCE_EXHAUSTED", "web.response")
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_, _ = w.Write(b)
		return nil
	})
	if err != nil {
		s.failure(w, id, op, err)
	}
}
func (s *Server) manifest(c context.Context, u Subject) (react.Manifest, error) {
	revision, e := s.api.SourceRevision(c)
	if e != nil {
		return react.Manifest{}, e
	}
	v, e := s.ui.Manifest(c, u.Session, revision)
	if e != nil {
		return react.Manifest{}, e
	}
	if u.Role == "reader" {
		visible := []react.Plugin{}
		for _, p := range v.Plugins {
			items := []react.Contribution{}
			for _, item := range p.Contributions {
				if item.Binding != s.api.WriteSlot {
					items = append(items, item)
				}
			}
			if len(items) > 0 {
				p.Contributions = items
				visible = append(visible, p)
			}
		}
		v.Plugins = visible
		v.Revision = ""
		v.Revision, e = jsonwire.Digest([]any{u.Session, v})
	}
	return v, e
}
func (s *Server) business(c context.Context, u Subject, method, path, reservation string, raw []byte, op *string) (map[string]any, error) {
	command := prefix + "commands/" + s.api.Command
	switch {
	case method == "POST" && path == prefix+"query-sessions":
		return s.snapshot(c, u, reservation, raw)
	case method == "POST" && path == prefix+"queries/"+s.api.Query:
		var v struct {
			Version string          `json:"contract_version"`
			Input   json.RawMessage `json:"input"`
		}
		if jsonwire.StrictDecode(raw, &v) != nil || len(v.Input) == 0 {
			return nil, invalid("query")
		}
		if e := s.api.compatible(v.Version); e != nil {
			return nil, e
		}
		target, e := s.api.ValidateTarget(v.Input)
		if e != nil {
			return nil, e
		}
		data, e := s.api.Read(c, u, target)
		return map[string]any{"contract_version": v.Version, "data": data}, e
	case method == "GET" && path == command+"/idempotency-window":
		if u.Role != "editor" {
			return nil, fault.New("FORBIDDEN", "web.read-only")
		}
		v, e := s.api.Window(c, u)
		if e != nil {
			return nil, e
		}
		encoded, _ := json.Marshal(v)
		var values map[string]any
		return valuesFrom(encoded, &values)
	case method == "GET" && strings.HasPrefix(path, command+"/operations/"):
		*op = strings.TrimPrefix(path, command+"/operations/")
		if !opFormat.MatchString(*op) {
			return nil, invalid("operation")
		}
		result, e := s.api.Result(c, u, *op)
		return reply(result, e)
	case method == "POST" && path == command:
		var v struct {
			Operation string            `json:"operation_id"`
			Version   string            `json:"contract_version"`
			Bindings  map[string]string `json:"expected_bindings"`
			Input     json.RawMessage   `json:"input"`
		}
		if jsonwire.StrictDecode(raw, &v) != nil || !opFormat.MatchString(v.Operation) || len(v.Input) == 0 {
			return nil, invalid("command")
		}
		*op = v.Operation
		if u.Role != "editor" {
			return nil, fault.New("FORBIDDEN", "web.read-only")
		}
		if e := s.api.compatible(v.Version); e != nil {
			return nil, e
		}
		manifest, e := s.manifest(c, u)
		if e != nil {
			return nil, e
		}
		if e = manifest.Expect(s.api.WriteSlot, v.Bindings); e != nil {
			return nil, e
		}
		return reply(s.api.Invoke(c, u, v.Operation, v.Input))
	}
	return nil, fault.New("NOT_FOUND", "web.endpoint")
}
func valuesFrom(data []byte, v *map[string]any) (map[string]any, error) {
	e := json.Unmarshal(data, v)
	return *v, e
}
func reply(r core.Result, e error) (map[string]any, error) {
	if e != nil {
		return nil, e
	}
	if r.Outcome != "succeeded" {
		return nil, fault.New("COMMIT_UNKNOWN", "web.receipt")
	}
	return map[string]any{"operation_id": r.OperationID, "status": "succeeded", "result": r.Value}, nil
}
