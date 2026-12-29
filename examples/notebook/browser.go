//go:build fons_web

package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"sync/atomic"
	"time"

	"fons.dev/fons/sdk/host"
)

func start(ctx context.Context, c host.Config, p *policy) error {
	raw := os.Getenv("NOTEBOOK_WEB")
	if raw == "" {
		return headless(ctx, c)
	}
	var v host.WebOptions
	if err := host.Decode([]byte(raw), &v); err != nil {
		return err
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer listener.Close()
	v.Address = listener.Addr().String()
	v.Command, v.Slot, v.PluginID = put, "workspace.editor", "fons-example.editor"
	h, web, err := host.OpenWeb(ctx, c, v)
	if err != nil {
		return err
	}
	var connections atomic.Int32
	server := &http.Server{
		Handler: web, ReadTimeout: 5 * time.Second, ReadHeaderTimeout: 3 * time.Second,
		IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10,
		ConnState: func(conn net.Conn, state http.ConnState) {
			switch state {
			case http.StateNew:
				if connections.Add(1) > 128 {
					_ = conn.Close()
				}
			case http.StateClosed, http.StateHijacked:
				connections.Add(-1)
			}
		},
	}
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	view := presentation{url: "http://" + v.Address, session: func(ctx context.Context, r request) (any, error) {
		user, err := p.authenticate(ctx)
		if err != nil {
			return nil, err
		}
		if r.Action == "session" {
			return web.Issue(ctx, user.Name, user.Role)
		}
		var v struct {
			ID string `json:"session_id"`
		}
		if user.Role != "editor" || host.Decode(r.Data, &v) != nil || v.ID == "" {
			return nil, invalid()
		}
		return true, web.Revoke(ctx, v.ID)
	}}
	err = serve(ctx, h, os.Stdin, os.Stdout, view)
	closeErr := server.Close()
	serverErr := <-done
	if errors.Is(serverErr, http.ErrServerClosed) {
		serverErr = nil
	}
	return errors.Join(err, serverErr, closeErr, h.Close(context.Background()))
}
