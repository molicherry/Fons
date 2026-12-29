// Package lifecycle coordinates trusted built-in modules and their resources.
package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"sync"
)

var ErrScopeClosed = errors.New("resource scope is closed")

type closer struct {
	name  string
	close func(context.Context) error
}

// Scope owns only one module generation's resources. Shared resources belong to
// their provider module, whose lifetime is controlled by the dependency graph.
type Scope struct {
	mu           sync.Mutex
	ctx          context.Context
	cancel       context.CancelFunc
	closed       bool
	closers      []closer
	workers      sync.WaitGroup
	workerErrors []error
	closeOnce    sync.Once
	closeDone    chan struct{}
	closeErr     error
}

func newScope(parent context.Context) *Scope {
	ctx, cancel := context.WithCancel(parent)
	return &Scope{ctx: ctx, cancel: cancel, closeDone: make(chan struct{})}
}

func (s *Scope) cancelWork() {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	s.cancel()
}

// Go starts tracked work. Cancellation requests exit; Close also waits for the
// work to actually return before reporting successful reclamation.
func (s *Scope) Go(name string, run func(context.Context) error) error {
	if name == "" || run == nil {
		return errors.New("resource work requires a name and function")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrScopeClosed
	}
	s.workers.Add(1)
	go func() {
		defer s.workers.Done()
		if err := run(s.ctx); err != nil && !errors.Is(err, context.Canceled) {
			s.mu.Lock()
			s.workerErrors = append(s.workerErrors, fmt.Errorf("%s: %w", name, err))
			s.mu.Unlock()
		}
	}()
	return nil
}

// OnClose registers a resource in acquisition order. Close runs callbacks in
// reverse order exactly once, including after a partial module startup.
func (s *Scope) OnClose(name string, close func(context.Context) error) error {
	if name == "" || close == nil {
		return errors.New("resource cleanup requires a name and function")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrScopeClosed
	}
	s.closers = append(s.closers, closer{name, close})
	return nil
}

// Close closes registration and cancels workers before invoking cleanup.
// A timeout never reports that work or resources have been reclaimed. Repeated
// calls wait for the same cleanup and never invoke a callback twice.
func (s *Scope) Close(ctx context.Context) error {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.closed = true
		callbacks := append([]closer(nil), s.closers...)
		s.mu.Unlock()
		s.cancel()
		go func() {
			var failures []error
			for i := len(callbacks) - 1; i >= 0; i-- {
				if err := callbacks[i].close(ctx); err != nil {
					failures = append(failures, fmt.Errorf("%s: %w", callbacks[i].name, err))
				}
			}
			s.workers.Wait()
			s.mu.Lock()
			failures = append(failures, s.workerErrors...)
			s.closeErr = errors.Join(failures...)
			s.mu.Unlock()
			close(s.closeDone)
		}()
	})
	select {
	case <-s.closeDone:
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.closeErr
	case <-ctx.Done():
		return ctx.Err()
	}
}
