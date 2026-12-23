//go:build fons_web && (linux || windows)

package webapi

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/plugin/react"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const snapshotBody = `{"query_id":"owner.view","contract_version":"1.0.0","input":{"record_id":"protected"}}`

var target = json.RawMessage(`{"record_id":"protected"}`)

func apiServer(t *testing.T) (*Server, Grant) {
	t.Helper()
	api := API{Query: "owner.view", Version: "1.0.0", Command: "owner.put", WriteSlot: "edit",
		ValidateTarget: func(v json.RawMessage) (json.RawMessage, error) { return v, nil },
		Read: func(context.Context, Subject, json.RawMessage) (json.RawMessage, error) {
			return json.RawMessage(`{"revision":"1"}`), nil
		},
		Window: func(context.Context, Subject) (core.Window, error) {
			t.Error("unexpected window")
			return core.Window{}, nil
		},
		Invoke: func(context.Context, Subject, string, json.RawMessage) (core.Result, error) {
			t.Error("unexpected write")
			return core.Result{}, nil
		},
		Result: func(context.Context, Subject, string) (core.Result, error) {
			t.Error("unexpected receipt")
			return core.Result{}, nil
		},
		SourceRevision: func(context.Context) (int64, error) { t.Error("unexpected manifest"); return 0, nil }}
	s, e := New(core.NewAdmission(nil), new(react.Manager), api, "127.0.0.1:1234")
	if e != nil {
		t.Fatal(e)
	}
	user, e := s.Issue(t.Context(), "alice", "reader")
	if e != nil {
		t.Fatal(e)
	}
	return s, user
}
func expect(t *testing.T, e error, code string) {
	t.Helper()
	if e == nil || fault.Public(e).Code != code {
		t.Fatalf("want %s, got %v", code, e)
	}
}

func TestRegisteredBeforeSnapshotAndReplay(t *testing.T) {
	s, u := apiServer(t)
	s.api.Read = func(ctx context.Context, user Subject, input json.RawMessage) (json.RawMessage, error) {
		if a, _ := s.Stats(); a != 1 {
			t.Fatal("read before reservation")
		}
		s.Committed(target)
		return json.RawMessage(`{"revision":"1"}`), nil
	}
	v, e := s.snapshot(t.Context(), u.Subject, "", []byte(snapshotBody))
	if e != nil {
		t.Fatal(e)
	}
	s.Committed(json.RawMessage(`{"record_id":"other"}`))
	s.Committed(target)
	id, cur := v["session_id"].(string), v["cursor"].(string)
	if cur != v["stream_id"].(string)+".0" {
		t.Fatal("advanced over buffered records")
	}
	_, _, e = s.hub.attach("forged", id, cur, time.Now())
	expect(t, e, "CONFLICT")
	sub, n, e := s.hub.attach(u.Session, id, cur, time.Now())
	if e != nil || n != 0 {
		t.Fatal(n, e)
	}
	_, _, e = s.hub.attach(u.Session, id, cur, time.Now())
	expect(t, e, "CONFLICT")
	batch, reason := s.hub.next(sub, n)
	if len(batch) != 2 || batch[0].seq != 1 || batch[1].seq != 2 || reason != "" {
		t.Fatal(batch, reason)
	}
	s.hub.detach(sub)
	s.Committed(target)
	sub, n, e = s.hub.attach(u.Session, id, sub.cursor(1), time.Now())
	if e != nil {
		t.Fatal(e)
	}
	batch, reason = s.hub.next(sub, n)
	if len(batch) != 2 || batch[0].seq != 2 || batch[1].seq != 3 || reason != "" {
		t.Fatal(batch, reason)
	}
	for range history {
		s.Committed(target)
	}
	batch, reason = s.hub.next(sub, n)
	if len(batch) != 0 || reason != "overflow" {
		t.Fatal(batch, reason)
	}
	s.hub.detach(sub)
	_, _, e = s.hub.attach(u.Session, id, cur, time.Now())
	expect(t, e, "CONFLICT")
}

func TestLostInitializationExpiresAndCancellation(t *testing.T) {
	for _, mode := range []string{"overflow", "reset", "unmount", "timeout", "revoked", "read-error"} {
		t.Run(mode, func(t *testing.T) {
			s, u := apiServer(t)
			key := core.Identity()
			c, cancel := context.WithCancel(t.Context())
			defer cancel()
			s.api.Read = func(ctx context.Context, user Subject, input json.RawMessage) (json.RawMessage, error) {
				switch mode {
				case "overflow":
					for range history + 1 {
						s.Committed(target)
					}
				case "reset":
					s.Reset()
				case "unmount":
					s.hub.cancel(u.Session, key)
				case "timeout":
					cancel()
				case "revoked":
					if e := s.Revoke(ctx, u.Session); e != nil {
						t.Fatal(e)
					}
				default:
					return nil, invalid("read")
				}
				return target, nil
			}
			if _, e := s.snapshot(c, u.Subject, key, []byte(snapshotBody)); e == nil {
				t.Fatal("invalid snapshot admitted")
			}
			if a, b := s.Stats(); a != 0 || b != 0 {
				t.Fatal("leaked", a, b)
			}
		})
	}
}

func TestCursorAndBudget(t *testing.T) {
	var h hub
	now := time.Now()
	for i := range maxSessions {
		_, e := h.reserve(fmt.Sprint(i/perIdentity), "q", "r", "", now)
		if e != nil {
			t.Fatal(i, e)
		}
		if i == perIdentity-1 {
			_, e = h.reserve("0", "q", "r", "", now)
			expect(t, e, "RESOURCE_EXHAUSTED")
		}
	}
	_, e := h.reserve("other", "q", "r", "", now)
	expect(t, e, "RESOURCE_EXHAUSTED")
	if _, e = h.reserve("other", "q", "r", "", now.Add(11*time.Second)); e != nil {
		t.Fatal(e)
	}
	if a, b := h.stats(); a != 1 || b != 0 {
		t.Fatal(a, b)
	}
	for _, value := range []string{"bad", ".", ".00", ".+0", ".-1", ".1", ".9223372036854775808", "expired", "disconnected", "too-old"} {
		s, e := h.reserve("alice", "q", "r", "", now)
		if e != nil {
			t.Fatal(e)
		}
		if e = h.ready(s); e != nil {
			t.Fatal(e)
		}
		cursor, at := s.stream+value, now
		switch value {
		case "bad":
			cursor = core.Identity() + ".0"
		case "expired":
			cursor = s.cursor(0)
			at = now.Add(lifetime)
		case "disconnected":
			if _, _, e = h.attach("alice", s.id, s.cursor(0), now); e != nil {
				t.Fatal(e)
			}
			h.detach(s)
			cursor = s.cursor(0)
			at = s.lastSeen.Add(idle + time.Second)
		case "too-old":
			for range history + 1 {
				h.notify("r", "committed_change")
			}
			cursor = s.cursor(0)
		}
		_, _, e = h.attach("alice", s.id, cursor, at)
		expect(t, e, "CONFLICT")
	}
}

func TestStreamRevocation(t *testing.T) {
	s, u := apiServer(t)
	v, e := s.snapshot(t.Context(), u.Subject, "", []byte(snapshotBody))
	if e != nil {
		t.Fatal(e)
	}
	ts := httptest.NewServer(s)
	defer ts.Close()
	c, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	r, e := http.NewRequestWithContext(c, "GET", ts.URL+prefix+"query-sessions/"+v["session_id"].(string)+"/events", nil)
	if e != nil {
		t.Fatal(e)
	}
	r.Host = s.address
	r.Header.Set("Authorization", "Bearer "+u.Token)
	r.Header.Set("Last-Event-ID", v["cursor"].(string))
	res, e := ts.Client().Do(r)
	if e != nil {
		t.Fatal(e)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatal(res.Status)
	}
	br := bufio.NewReader(res.Body)
	frame := func() string {
		var text strings.Builder
		for {
			line, e := br.ReadString('\n')
			if e != nil {
				t.Fatal(e)
			}
			if line == "\n" {
				return text.String()
			}
			text.WriteString(line)
		}
	}
	if !strings.Contains(frame(), ": ready") {
		t.Fatal("no heartbeat")
	}
	s.Committed(target)
	got := frame()
	if !strings.Contains(got, "event: invalidate") || strings.Contains(got, "protected") || !strings.Contains(got, v["stream_id"].(string)+".1") {
		t.Fatal(got)
	}
	if e = s.Revoke(c, u.Session); e != nil {
		t.Fatal(e)
	}
	s.Committed(target)
	rest, e := io.ReadAll(br)
	if e != nil || !strings.Contains(string(rest), "event: revoked") || strings.Contains(string(rest), "invalidate") {
		t.Fatalf("after revoke %s %v", rest, e)
	}
	if a, b := s.Stats(); a != 0 || b != 0 {
		t.Fatal(a, b)
	}
}
