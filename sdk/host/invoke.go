package host

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"time"

	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/fault"
	fons "fons.dev/fons/sdk/go"
)

var operationID = regexp.MustCompile(`^[a-f0-9]{32}\.[0-9]{13}\.[a-f0-9]{32}$`)

type invocationKey struct{}
type invocation struct {
	host         *Host
	target       json.RawMessage
	principal    fons.Principal
	authenticate func(context.Context) (fons.Principal, error)
}

func (h *Host) enter(ctx context.Context, slots chan struct{}) (context.Context, func(), error) {
	if ctx.Value(invocationKey{}) != nil || ctx.Value(writing{}) != nil {
		return nil, nil, fault.New("INVALID_ARGUMENT", "assembly.nested")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closing {
		return nil, nil, fault.New("NOT_READY", "assembly.closing")
	}
	if err := h.store.check(ctx); err != nil {
		return nil, nil, err
	}
	select {
	case slots <- struct{}{}:
	default:
		return nil, nil, fault.New("RESOURCE_EXHAUSTED", "assembly.admission")
	}
	h.active.Add(1)
	c, cancel := context.WithTimeout(ctx, 3*time.Second)
	return c, func() { cancel(); <-slots; h.active.Done() }, nil
}

func (h *Host) call(ctx context.Context, auth func(context.Context) (fons.Principal, error), fn func(context.Context) error) error {
	c, done, err := h.enter(ctx, h.slots)
	if err != nil {
		return err
	}
	defer done()
	if err = h.store.gate.RLock(c); err != nil {
		return err
	}
	p, err := func() (fons.Principal, error) {
		defer h.store.gate.RUnlock()
		return auth(c)
	}()
	if err != nil || p.Name == "" || len(p.Name) > 255 || len(p.Role) > 127 {
		return fault.New("UNAUTHENTICATED", "assembly.identity")
	}
	if err = c.Err(); err != nil {
		return err
	}
	err = fn(context.WithValue(c, invocationKey{}, &invocation{host: h, principal: p, authenticate: auth}))
	if h.store.blocked.Load() && h.reset != nil {
		h.reset()
	}
	return err
}

func (h *Host) policy(command string) core.Policy {
	return func(ctx context.Context, kind string, target json.RawMessage) error {
		if ctx.Value(writing{}) != h.store {
			if err := h.store.gate.RLock(ctx); err != nil {
				return err
			}
			defer h.store.gate.RUnlock()
		}
		if err := h.store.check(ctx); err != nil {
			return err
		}
		v, ok := ctx.Value(invocationKey{}).(*invocation)
		if !ok || v.host != h {
			return fault.New("UNAUTHENTICATED", "assembly.context")
		}
		p, err := v.authenticate(ctx)
		if err != nil || p != v.principal {
			return fault.New("UNAUTHENTICATED", "assembly.identity")
		}
		if h.authorize(ctx, p, fons.Action{Command: command, Kind: kind, Target: bytes.Clone(target)}) != nil {
			return fault.New("FORBIDDEN", "assembly.access")
		}
		if h.committed != nil && kind == "command" && ctx.Value(writing{}) == h.store {
			v.target = target
		}
		return ctx.Err()
	}
}

// ChangeAccess installs a local policy update in order with commits. The
// callback must be short, non-blocking and must not call back into this Host.
func (h *Host) ChangeAccess(ctx context.Context, apply func()) error {
	if apply == nil {
		return public(fault.New("INVALID_ARGUMENT", "assembly.access"), "")
	}
	c, done, err := h.enter(ctx, h.management)
	if err != nil {
		return public(err, "")
	}
	defer done()
	if err = h.store.gate.Lock(c); err != nil {
		return public(err, "")
	}
	defer h.store.gate.Unlock()
	if err = h.store.check(c); err != nil {
		return public(err, "")
	}
	apply()
	if h.reset != nil {
		h.reset()
	}
	return nil
}

func (h *Host) command(ctx context.Context, name string, fn func(context.Context, *core.Engine) error) error {
	return h.call(ctx, h.authenticate, func(c context.Context) error {
		e := h.commands[name]
		if e == nil {
			return fault.New("NOT_FOUND", "assembly.command")
		}
		return fn(c, e)
	})
}

// NewOperation allocates an ID in the command's current window. Keep the same
// ID and normalized input across retries, including after a lost response.
func (h *Host) NewOperation(ctx context.Context, name string, input json.RawMessage) (string, error) {
	var w core.Window
	err := h.command(ctx, name, func(c context.Context, e *core.Engine) error {
		var err error
		w, err = e.Window(c, input)
		return err
	})
	if err != nil {
		return "", public(err, "")
	}
	return fmt.Sprintf("%s.%013d.%s", w.WindowEpoch, w.NowMS, id()), nil
}

func (h *Host) Invoke(ctx context.Context, name, op string, input json.RawMessage) (fons.Result, error) {
	var r core.Result
	err := h.command(ctx, name, func(c context.Context, e *core.Engine) error {
		var err error
		r, err = e.Invoke(c, op, input)
		return err
	})
	if err != nil {
		return fons.Result{}, public(err, op)
	}
	return fons.Result(r), nil
}

// Result rechecks the current permission on both the requested and stored
// targets. Operation IDs alone never grant access to receipts.
func (h *Host) Result(ctx context.Context, name, op string, target json.RawMessage) (fons.Result, error) {
	var r core.Result
	err := h.command(ctx, name, func(c context.Context, e *core.Engine) error {
		var err error
		r, err = e.Result(c, op, target)
		return err
	})
	if err != nil {
		return fons.Result{}, public(err, op)
	}
	return fons.Result(r), nil
}

func (h *Host) Query(ctx context.Context, name string, target json.RawMessage) (json.RawMessage, error) {
	var value json.RawMessage
	err := h.call(ctx, h.authenticate, func(c context.Context) error {
		e := h.queries[name]
		if e == nil {
			return fault.New("NOT_FOUND", "assembly.query")
		}
		var err error
		value, err = e.Query(c, target)
		return err
	})
	if err != nil {
		return nil, public(err, "")
	}
	return value, nil
}
