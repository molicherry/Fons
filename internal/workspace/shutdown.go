//go:build fons_web || fons_data

package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"time"

	"fons.dev/fons/internal/controlwire"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/local"
	"fons.dev/fons/internal/storage"
)

const diagnosticName = "shutdown.pending.json"

// A partial frame should not consume an entire shutdown budget. Unblock
// reads only. An accepted local stop request must still receive its reply.
type drainingListener struct {
	net.Listener
	ctx context.Context
}

func (l drainingListener) Accept() (net.Conn, error) {
	c, e := l.Listener.Accept()
	if e != nil {
		return nil, e
	}
	return untilStop(c, l.ctx), nil
}

type drainingConn struct {
	net.Conn
	ctx  context.Context
	stop func() bool
}

func untilStop(c net.Conn, ctx context.Context) net.Conn {
	return &drainingConn{Conn: c, ctx: ctx, stop: context.AfterFunc(ctx, func() { _ = c.SetReadDeadline(time.Now()) })}
}

// A transport can set or clear the read deadline immediately after the
// cancellation callback has run. Check after setting it to close that race.
func (c *drainingConn) SetReadDeadline(at time.Time) error {
	if e := c.Conn.SetReadDeadline(at); e != nil {
		return e
	}
	if c.ctx.Err() != nil {
		return c.Conn.SetReadDeadline(time.Now())
	}
	return nil
}

func (c *drainingConn) Close() error { c.stop(); return c.Conn.Close() }

func (h *Host) checkPrimary(ctx context.Context) error {
	if h.primary.Pending() {
		return storage.ErrCommitUnknown
	}
	if p, ok := h.raw.(interface{ Verify(context.Context) error }); ok {
		if e := p.Verify(ctx); e != nil {
			return e
		}
	}
	want := h.raw.Ownership()
	return h.raw.Read(ctx, func(c context.Context, tx storage.Tx) error {
		var got storage.Ownership
		if e := tx.QueryRow(c, `SELECT app_id,storage_identity,owner_lineage,owner_term,host_epoch FROM fons_ownership WHERE slot=1`).Scan(&got.AppID, &got.StorageIdentity, &got.OwnerLineage, &got.OwnerTerm, &got.HostEpoch); e != nil {
			return e
		}
		if got != want {
			return storage.ErrOwnershipLost
		}
		return nil
	})
}

func (h *Host) drain(ctx context.Context, control *controlwire.Server, workers <-chan struct{}) error {
	controls := make(chan error, 1)
	go func() {
		e := control.Close(ctx)
		if e != nil {
			_ = control.Close(context.Background())
		}
		controls <- e
	}()
	web := h.drainWeb(ctx)
	if web != nil {
		h.closeWeb()
	}
	localErr := <-controls
	<-workers
	// A cancelled handler may still be returning from an in-flight driver
	// call. Keep the instance slot until the last admitted callback ends.
	h.gate.WaitStopped()
	check := h.checkPrimary(ctx)
	h.closeWeb()
	h.closeData()
	return errors.Join(localErr, web, check, h.raw.Close())
}

func (h *Host) diagnostic(code string) error {
	// One bounded notice survives subsequent restarts. Preserve the first
	// unresolved epoch until the operator has investigated and archived it.
	data, _ := json.Marshal(map[string]any{
		"schema_version": "workspace-stop/v1", "reason": code, "host_epoch": h.raw.Ownership().HostEpoch,
		"time": time.Now().UTC().Format(time.RFC3339Nano), "primary_commit_confirmed": false,
	})
	e := local.PublishFile(filepath.Join(h.root, diagnosticName), append(data, '\n'), 0600)
	if e != nil && !errors.Is(e, os.ErrExist) {
		return fault.New("NOT_READY", "shutdown.diagnostic")
	}
	return fault.New("NOT_READY", code)
}

func (h *Host) shutdown(control *controlwire.Server, workers <-chan struct{}, limit time.Duration) error {
	h.gate.Block()
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- h.drain(ctx, control, workers) }()
	select {
	case e := <-done:
		if ctx.Err() != nil {
			e = h.diagnostic("shutdown.timeout")
		} else if e != nil {
			e = h.diagnostic("shutdown.unconfirmed")
		}
		return errors.Join(e, h.lock.Close())
	case <-ctx.Done():
		e := h.diagnostic("shutdown.timeout")
		go func() { <-done; _ = h.lock.Close() }()
		return e
	}
}
