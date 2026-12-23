//go:build fons_web && (linux || windows)

// Package webapi adapts Host commands and authorized projections to the
// versioned loopback API. It owns no business tables or plugin authority.
package webapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/jsonwire"
)

const (
	history     = 32
	maxSessions = 64
	perIdentity = 8
	idle        = time.Minute
	lifetime    = 10 * time.Minute
)

type invalidation struct {
	seq    int64
	reason string
}
type subscription struct {
	id, stream, identity, query, target string
	expires, lastSeen                   time.Time
	reservation                         string
	ready, connected, seen              bool
	sequence                            int64
	events                              []invalidation
	wake                                chan struct{}
	terminal                            string
}
type hub struct {
	mu       sync.Mutex
	sessions map[string]*subscription
}

func (h *hub) reserve(user, query, target, reservation string, now time.Time) (*subscription, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	count := 0
	if h.sessions == nil {
		h.sessions = map[string]*subscription{}
	}
	for _, s := range h.sessions {
		if !s.connected && s.expired(now) {
			h.end(s, "session_expired")
			continue
		}
		if s.identity == user {
			if reservation != "" && s.reservation == reservation {
				return nil, fault.New("CONFLICT", "query.reservation")
			}
			count++
		}
	}
	if count >= perIdentity || len(h.sessions) >= maxSessions {
		return nil, fault.New("RESOURCE_EXHAUSTED", "query.sessions")
	}
	s := &subscription{reservation: reservation, id: core.Identity(), stream: core.Identity(), identity: user, query: query, target: target, expires: now.Add(lifetime), lastSeen: now, wake: make(chan struct{}, 1)}
	h.sessions[s.id] = s
	return s, nil
}
func (s *subscription) expired(now time.Time) bool {
	limit := idle
	if !s.seen {
		limit = 10 * time.Second
	}
	return now.Sub(s.lastSeen) > limit || !now.Before(s.expires)
}
func (h *hub) cancel(user, key string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, s := range h.sessions {
		if s.identity == user && key != "" && s.reservation == key {
			h.end(s, "session_expired")
		}
	}
}
func (s *subscription) cursor(seq int64) string { return s.stream + "." + strconv.FormatInt(seq, 10) }
func (s *subscription) signal() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// end is always called under mu. A connected reader keeps only the
// terminal reason until its next wakeup, no protected snapshot or payload.
func (h *hub) end(s *subscription, reason string) {
	if s.terminal == "" {
		s.terminal = reason
	}
	s.events = nil
	delete(h.sessions, s.id)
	s.signal()
}
func (h *hub) drop(user, id, reason string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, s := range h.sessions {
		if (user == "" || s.identity == user) && (id == "" || s.id == id) {
			h.end(s, reason)
		}
	}
}
func (h *hub) notify(target, reason string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, s := range h.sessions {
		if target != "" && s.target != target {
			continue
		}
		if len(s.events) == history {
			if !s.ready {
				h.end(s, "overflow")
				continue
			}
			s.events = s.events[1:]
		}
		s.sequence++
		s.events = append(s.events, invalidation{s.sequence, reason})
		s.signal()
	}
}

func (h *hub) ready(s *subscription) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.sessions[s.id] != s || s.terminal != "" {
		return fault.New("CONFLICT", "query.history-lost")
	}
	s.ready = true
	return nil
}
func (h *hub) attach(user, id, cursor string, now time.Time) (*subscription, int64, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.sessions[id]
	lost := fault.New("CONFLICT", "query.history-lost")
	if s == nil || !s.ready || s.identity != user || s.connected {
		return nil, 0, lost
	}
	stream, seq, ok := strings.Cut(cursor, ".")
	n, e := strconv.ParseInt(seq, 10, 64)
	if !ok || e != nil || stream != s.stream || n < 0 || s.cursor(n) != cursor || n > s.sequence || n < s.sequence-int64(len(s.events)) || s.expired(now) {
		h.end(s, "history_lost")
		return nil, 0, lost
	}
	s.connected = true
	s.seen = true
	return s, n, nil
}
func (h *hub) detach(s *subscription) {
	h.mu.Lock()
	defer h.mu.Unlock()
	s.connected = false
	s.lastSeen = time.Now()
}
func (h *hub) next(s *subscription, n int64) ([]invalidation, string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !time.Now().Before(s.expires) {
		h.end(s, "session_expired")
	}
	if s.terminal != "" {
		return nil, s.terminal
	}
	offset := n - (s.sequence - int64(len(s.events)))
	if offset < 0 || offset > int64(len(s.events)) {
		h.end(s, "overflow")
		return nil, "overflow"
	}
	return append([]invalidation(nil), s.events[offset:]...), ""
}
func (h *hub) stats() (sessions, streams int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, s := range h.sessions {
		if s.connected {
			streams++
		}
	}
	return len(h.sessions), streams
}

// Committed is called only by the application owner's post-COMMIT path.
// Unknown outcomes and dropped publisher state force a new snapshot.
func (s *Server) Committed(target json.RawMessage) {
	digest, e := jsonwire.Digest(target)
	if e != nil {
		s.Reset()
		return
	}
	s.hub.notify(digest, "committed_change")
}
func (s *Server) BindingsChanged()  { s.hub.notify("", "binding_changed") }
func (s *Server) Reset()            { s.hub.drop("", "", "contract_changed") }
func (s *Server) Stats() (int, int) { return s.hub.stats() }

func (s *Server) snapshot(c context.Context, user Subject, reservation string, raw []byte) (map[string]any, error) {
	var v struct {
		Query   string          `json:"query_id"`
		Version string          `json:"contract_version"`
		Input   json.RawMessage `json:"input"`
	}
	if jsonwire.StrictDecode(raw, &v) != nil || v.Query != s.api.Query || len(v.Input) == 0 {
		return nil, invalid("session")
	}
	if e := s.api.compatible(v.Version); e != nil {
		return nil, e
	}
	target, e := s.api.ValidateTarget(v.Input)
	if e != nil {
		return nil, e
	}
	digest, e := jsonwire.Digest(target)
	if e != nil {
		return nil, invalid("input")
	}
	sub, e := s.hub.reserve(user.Session, v.Query, digest, reservation, time.Now())
	if e != nil {
		return nil, e
	}
	ok := false
	defer func() {
		if !ok {
			s.hub.drop(user.Session, sub.id, "session_expired")
		}
	}()
	data, e := s.api.Read(c, user, target)
	if e != nil {
		return nil, e
	}
	if _, e = s.auth.resolve(user.Session, time.Now()); e != nil {
		return nil, e
	}
	if e = c.Err(); e != nil {
		return nil, e
	}
	if e = s.hub.ready(sub); e != nil {
		return nil, e
	}
	ok = true
	return map[string]any{"session_id": sub.id, "stream_id": sub.stream, "cursor": sub.cursor(0), "snapshot": data, "expires_at": sub.expires.UTC().Format(time.RFC3339Nano)}, nil
}
func event(w http.ResponseWriter, name, cursor string, data any) error {
	b, err := json.Marshal(data)
	if err != nil {
		return err
	}
	if cursor != "" {
		if _, err = fmt.Fprintf(w, "id: %s\n", cursor); err != nil {
			return err
		}
	}
	_, err = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", name, b)
	return err
}

func (s *Server) stream(w http.ResponseWriter, r *http.Request, id, requestID string) {
	var sub *subscription
	var n int64
	err := s.gate.Shared(r.Context(), func(c context.Context) error {
		user, e := s.authenticate(r)
		if e != nil {
			return e
		}
		sub, n, e = s.hub.attach(user.Session, id, r.Header.Get("Last-Event-ID"), time.Now())
		return e
	})
	if err != nil {
		s.failure(w, requestID, "", err)
		return
	}
	defer s.hub.detach(sub)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "private, no-store")
	rc := http.NewResponseController(w)
	tick := time.NewTicker(10 * time.Second)
	defer tick.Stop()
	for {
		batch, reason := s.hub.next(sub, n)
		stop := false
		err = s.gate.Shared(r.Context(), func(c context.Context) error {
			_ = rc.SetWriteDeadline(time.Now().Add(2 * time.Second))
			u, e := s.auth.resolve(sub.identity, time.Now())
			if e != nil || u.Session != sub.identity || reason == "revoked" {
				stop = true
				if e = event(w, "revoked", "", map[string]string{"code": "FORBIDDEN"}); e != nil {
					return e
				}
			} else if reason != "" {
				stop = true
				if e = event(w, "reset", "", map[string]string{"reason": reason}); e != nil {
					return e
				}
			} else if len(batch) == 0 {
				if _, e = io.WriteString(w, ": ready\n\n"); e != nil {
					return e
				}
			} else {
				for _, v := range batch {
					if _, e = s.auth.resolve(sub.identity, time.Now()); e != nil {
						return e
					}
					if e = event(w, "invalidate", sub.cursor(v.seq), map[string]string{"query_id": sub.query, "reason": v.reason}); e != nil {
						return e
					}
					n = v.seq
				}
			}
			return rc.Flush()
		})
		if stop || err != nil {
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-sub.wake:
		case <-tick.C:
		}
	}
}
