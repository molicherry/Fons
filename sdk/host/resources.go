package host

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"unicode/utf8"

	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/lifecycle"
)

// Every preview module is required. A worker can fail after Start returns.
// Admission stops on this Host only. Close still owns the actual drain.
type moduleHealth struct {
	failed    atomic.Bool
	interrupt context.CancelFunc // immutable after startup, nil for headless
}

func (h *Host) check(ctx context.Context) error {
	if err := h.store.check(ctx); err != nil {
		return err
	}
	if h.health.failed.Load() {
		return fault.New("NOT_READY", "assembly.worker")
	}
	return nil
}

// Keep the generation's actual Scope (including Close) private. Limit
// simultaneous work separately from callbacks retained until shutdown.
type resources struct {
	scope   *lifecycle.Scope
	health  *moduleHealth
	ctx     context.Context
	workers atomic.Int32
	closers atomic.Int32
}

func (s *resources) reserve(name string, valid bool, count *atomic.Int32, limit int32) error {
	if !valid || name == "" || len(name) > 127 || !utf8.ValidString(name) || strings.ContainsRune(name, 0) {
		return public(fault.New("INVALID_ARGUMENT", "assembly.resource"), "")
	}
	if s.ctx.Err() != nil {
		return scopeClosed()
	}
	for {
		n := count.Load()
		if n >= limit {
			return public(fault.New("RESOURCE_EXHAUSTED", "assembly.resources"), "")
		}
		if count.CompareAndSwap(n, n+1) {
			return nil
		}
	}
}

func scopeClosed() error { return public(fault.New("NOT_READY", "assembly.scope"), "") }

func (s *resources) Go(name string, run func(context.Context) error) error {
	if err := s.reserve(name, run != nil, &s.workers, 32); err != nil {
		return err
	}
	if !s.health.failed.Load() {
		err := s.scope.Go(name, func(ctx context.Context) error {
			defer s.workers.Add(-1)
			if err := run(ctx); err != nil {
				if ctx.Err() != nil && errors.Is(err, context.Canceled) {
					return nil
				}
				if s.health.failed.CompareAndSwap(false, true) && s.health.interrupt != nil {
					s.health.interrupt()
				}
				// Do not retain arbitrary errors or turn an unrelated Canceled
				// into a successful drain.
				return errors.New("module worker failed")
			}
			return nil
		})
		if err == nil {
			return nil
		}
	}
	s.workers.Add(-1)
	return scopeClosed()
}

func (s *resources) OnClose(name string, close func(context.Context) error) error {
	if err := s.reserve(name, close != nil, &s.closers, 128); err != nil {
		return err
	}
	if err := s.scope.OnClose(name, close); err != nil {
		s.closers.Add(-1)
		return scopeClosed()
	}
	return nil
}
