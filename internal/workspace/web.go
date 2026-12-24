//go:build fons_web && (linux || windows)

package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"path/filepath"
	"time"

	"fons.dev/fons/examples/headless"
	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/modules/webapi"
	"fons.dev/fons/internal/plugin/react"
	"fons.dev/fons/internal/storage"
)

const hasWeb = true

func webMigrations() []storage.Migration { return react.Migrations() }

type webServices struct {
	manager  *react.Manager
	server   *webapi.Server
	http     *http.Server
	listener net.Listener
}

func webProfile() react.Profile {
	version := headless.ContractVersion
	return react.Profile{APIs: map[string]string{queryID: version, headless.CommandID: version}, Slots: map[string]react.Slot{
		"workspace.editor":    {Version: version, APIs: []string{queryID, headless.CommandID}},
		"workspace.inspector": {Version: version, APIs: []string{queryID}},
	}}
}
func (h *Host) startWeb(ctx context.Context, address string, init bool) error {
	v := h.config
	version := headless.ContractVersion
	m, e := react.Open(ctx, h.gate, h.primary, webProfile(), filepath.Join(h.root, "web"), v.RuntimeDir, v.RuntimePin)
	if e != nil {
		return e
	}
	h.web.manager = m
	if v.RecoveryLineage != "" {
		releases, err := m.Status(ctx)
		if err != nil {
			return err
		}
		for _, r := range releases {
			if r.State == "blocked" {
				return unavailable("recovery.artifact")
			}
		}
	}
	if init {
		return nil
	}
	host, _, e := net.SplitHostPort(address)
	if e != nil || host != "127.0.0.1" {
		return invalid("loopback")
	}
	l, e := net.Listen("tcp4", address)
	if e != nil {
		return unavailable("listen")
	}
	h.web.listener = &limitedListener{Listener: l, available: make(chan struct{}, 128)}
	subject := func(u webapi.Subject) actor {
		return actor{u.Name, u.Role == "editor", func() error { return h.web.server.Check(u) }}
	}
	api := webapi.API{
		Command: headless.CommandID, Query: queryID, Version: version, WriteSlot: "workspace.editor",
		ValidateTarget: headless.NewCommand().ValidateTarget,
		Read: func(c context.Context, u webapi.Subject, v json.RawMessage) (json.RawMessage, error) {
			return h.read(c, subject(u), v)
		},
		Window: func(c context.Context, u webapi.Subject) (core.Window, error) { return h.window(c, subject(u)) },
		Invoke: func(c context.Context, u webapi.Subject, op string, v json.RawMessage) (core.Result, error) {
			return h.invoke(c, subject(u), op, v)
		},
		Result: func(c context.Context, u webapi.Subject, op string) (core.Result, error) {
			return h.result(c, subject(u), op)
		},
		SourceRevision: func(c context.Context) (rev int64, err error) {
			err = h.active(c, func(c context.Context, d *core.Domain, revision int64) error { rev = revision; return d.Check(c) })
			return
		},
	}
	h.web.server, e = webapi.New(h.gate, m, api, l.Addr().String())
	if e != nil {
		return e
	}
	h.web.http = &http.Server{Handler: h.web.server, ReadTimeout: 5 * time.Second, ReadHeaderTimeout: 3 * time.Second, MaxHeaderBytes: 16384, IdleTimeout: 30 * time.Second}
	return nil
}
func (h *Host) webAddress() string {
	if h.web.listener == nil {
		return ""
	}
	return "http://" + h.web.listener.Addr().String()
}
func (h *Host) serveWeb(ctx context.Context, done chan<- error) {
	if h.web.http == nil {
		return
	}
	h.web.http.BaseContext = func(net.Listener) context.Context { return ctx }
	go func() {
		err := h.web.http.Serve(drainingListener{h.web.listener, ctx})
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		done <- err
	}()
}
func (h *Host) drainWeb(ctx context.Context) error {
	if h.web.http != nil {
		return h.web.http.Shutdown(ctx)
	}
	return nil
}
func (h *Host) closeWeb() {
	if h.web.http != nil {
		_ = h.web.http.Close()
	}
	if h.web.listener != nil {
		_ = h.web.listener.Close()
	}
}
func (h *Host) committed(target json.RawMessage) {
	if h.web.server != nil {
		h.web.server.Committed(target)
	}
}
func (h *Host) resetStreams() {
	if h.web.server != nil {
		h.web.server.Reset()
	}
}
func (h *Host) bindingsChanged() {
	if h.web.server != nil {
		h.web.server.BindingsChanged()
	}
}
func (h *Host) webCall(ctx context.Context, method string, raw json.RawMessage) (any, error) {
	s := h.web.server
	switch method {
	case "web.issue":
		var v struct {
			Name string `json:"subject"`
			Role string `json:"role"`
		}
		if e := decode(raw, &v); e != nil {
			return nil, e
		}
		return s.Issue(ctx, v.Name, v.Role)
	case "web.revoke":
		var v struct {
			Session string `json:"session_id"`
		}
		if e := decode(raw, &v); e != nil {
			return nil, e
		}
		if e := s.Revoke(ctx, v.Session); e != nil {
			return nil, e
		}
	case "web.change":
		var v react.Change
		if e := decode(raw, &v); e != nil {
			return nil, e
		}
		if v.Action == "activate" {
			if e := h.active(ctx, func(c context.Context, d *core.Domain, revision int64) error { return d.Check(c) }); e != nil {
				return nil, e
			}
		}
		if e := h.web.manager.Apply(ctx, v); e != nil {
			return nil, e
		}
		if v.Action == "activate" || v.Action == "disable" {
			h.bindingsChanged()
		}
	case "web.gc":
		if e := decode(raw, &struct{}{}); e != nil {
			return nil, e
		}
		return h.web.manager.Collect(ctx)
	case "web.status":
		if e := decode(raw, &struct{}{}); e != nil {
			return nil, e
		}
	default:
		return nil, fault.New("NOT_FOUND", "workspace.web")
	}
	entries, e := h.web.manager.Status(ctx)
	a, b := s.Stats()
	return map[string]any{"plugins": entries, "sessions": a, "streams": b}, e
}
