//go:build fons_web && (linux || windows)

package workspace

import (
	"net"
	"sync"
)

// Bound idle and half-open header readers as well as HTTP and SSE handlers.
// The listener never waits on capacity, so shutdown can always interrupt it.
type limitedListener struct {
	net.Listener
	available chan struct{}
}
type countedConnection struct {
	net.Conn
	release func()
	once    sync.Once
}

func (c *countedConnection) Close() error {
	e := c.Conn.Close()
	c.once.Do(c.release)
	return e
}
func (l *limitedListener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		select {
		case l.available <- struct{}{}:
			return &countedConnection{Conn: c, release: func() { <-l.available }}, nil
		default:
			_ = c.Close()
		}
	}
}
