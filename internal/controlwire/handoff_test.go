package controlwire

import (
	"context"
	"net"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// The client has consumed the body, but the OS write hasn't returned to the
// server goroutine yet. The header and body are separate writes in WriteFrame.
type delayedReturn struct {
	net.Conn
	writes            int
	received, release chan struct{}
}

func (c *delayedReturn) Write(b []byte) (int, error) {
	n, err := c.Conn.Write(b)
	c.writes++
	if c.writes == 2 && err == nil {
		close(c.received)
		<-c.release
	}
	return n, err
}

func TestReplyHandoffAtCapacity(t *testing.T) {
	for _, scenario := range []string{"complete", "timeout", "cancel", "shutdown"} {
		t.Run(scenario, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				listener := &queueListener{input: make(chan net.Conn), closed: make(chan struct{})}
				var calls atomic.Int32
				s := NewServer(listener, func(context.Context, Request) (any, error) {
					calls.Add(1)
					return "ok", nil
				})
				// One slot makes the schedule deterministic. The existing full
				// capacity test covers 32 simultaneous incomplete frames.
				s.limit = make(chan struct{}, 1)
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				serverDone := make(chan error, 1)
				go func() { serverDone <- s.Serve(ctx) }()
				server, client := net.Pipe()
				first := &delayedReturn{Conn: server, received: make(chan struct{}), release: make(chan struct{})}
				defer func() {
					select {
					case <-first.release:
					default:
						close(first.release)
					}
					if err := s.Close(t.Context()); err != nil {
						t.Error(err)
					}
					if err := <-serverDone; err != nil {
						t.Error(err)
					}
				}()
				listener.input <- first
				call := func(c net.Conn) error {
					_, err := Call(t.Context(), c, "host.status", map[string]any{})
					return err
				}
				if err := call(client); err != nil {
					t.Fatal(err)
				}
				<-first.received
				replacement, peer := net.Pipe()
				start := time.Now()
				listener.input <- replacement
				reply := make(chan error, 1)
				go func() { reply <- call(peer) }()
				synctest.Wait()
				select {
				case e := <-reply:
					t.Fatalf("replacement completed before slot handoff: %v", e)
				default:
				}
				if calls.Load() != 1 {
					t.Fatal("admitted beyond limit")
				}
				switch scenario {
				case "complete":
					close(first.release)
					if err := <-reply; err != nil || calls.Load() != 2 {
						t.Fatalf("replacement failed: %v, calls %d", err, calls.Load())
					}
					return
				case "cancel":
					cancel()
				case "shutdown":
					closed := make(chan error, 1)
					go func() { closed <- s.Close(t.Context()) }()
					synctest.Wait()
					close(first.release)
					if err := <-closed; err != nil {
						t.Fatal(err)
					}
				}
				if err := <-reply; err == nil || calls.Load() != 1 {
					t.Fatalf("unexpected admission: %v, calls %d", err, calls.Load())
				}
				elapsed := time.Since(start)
				if scenario == "timeout" && elapsed != 25*time.Millisecond || scenario != "timeout" && elapsed != 0 {
					t.Fatalf("waited %s", elapsed)
				}
			})
		})
	}
}
