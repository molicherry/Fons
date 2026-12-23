//go:build fons_web && (linux || windows)

package webapi

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/fault"
)

type Subject struct {
	Name    string    `json:"subject"`
	Role    string    `json:"role"`
	Session string    `json:"session_id"`
	Expires time.Time `json:"expires_at"`
}
type Grant struct {
	Subject
	Token string `json:"token"`
}
type record struct {
	subject Subject
	key     [32]byte
}
type sessions struct {
	mu     sync.Mutex
	issued map[string]record
}

var username = regexp.MustCompile(`^[a-z][a-z0-9_.-]{0,63}$`)

func unauthorized() error { return fault.New("UNAUTHENTICATED", "web.session") }

// Issue and Revoke are available on the OS-authenticated control channel
// only. All observers share the deployment's example records. Only editors
// may submit writes, independently of any browser-supplied plugin metadata.
func (s *Server) Issue(ctx context.Context, name, role string) (grant Grant, err error) {
	if !username.MatchString(name) || role != "editor" && role != "reader" {
		return grant, invalid("grant")
	}
	err = s.gate.Exclusive(ctx, func(context.Context) error {
		a := &s.auth
		a.mu.Lock()
		defer a.mu.Unlock()
		now := time.Now().UTC()
		for id, r := range a.issued {
			if !now.Before(r.subject.Expires) {
				delete(a.issued, id)
				s.hub.drop(id, "", "revoked")
			}
		}
		if len(a.issued) >= 64 {
			return fault.New("RESOURCE_EXHAUSTED", "web.grants")
		}
		grant = Grant{Subject: Subject{name, role, core.Identity(), now.Add(time.Hour)}, Token: core.Identity() + core.Identity()}
		a.issued[grant.Session] = record{grant.Subject, sha256.Sum256([]byte(grant.Token))}
		return nil
	})
	return
}
func (s *Server) Revoke(ctx context.Context, id string) error {
	if id == "" {
		return invalid("session")
	}
	return s.gate.Exclusive(ctx, func(context.Context) error {
		s.revoke(id)
		return nil
	})
}
func (s *Server) revoke(id string) {
	s.auth.mu.Lock()
	delete(s.auth.issued, id)
	s.auth.mu.Unlock()
	s.hub.drop(id, "", "revoked")
}
func (a *sessions) resolve(id string, now time.Time) (Subject, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	r, ok := a.issued[id]
	if !ok || !now.Before(r.subject.Expires) {
		return Subject{}, unauthorized()
	}
	return r.subject, nil
}
func (a *sessions) authenticate(token string) (Subject, error) {
	if len(token) != 64 {
		return Subject{}, unauthorized()
	}
	digest := sha256.Sum256([]byte(token))
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, r := range a.issued {
		if subtle.ConstantTimeCompare(r.key[:], digest[:]) == 1 && time.Now().Before(r.subject.Expires) {
			return r.subject, nil
		}
	}
	return Subject{}, unauthorized()
}
func (s *Server) Check(u Subject) error {
	current, e := s.auth.resolve(u.Session, time.Now())
	if e != nil || current != u {
		return unauthorized()
	}
	return nil
}
func (s *Server) authenticate(r *http.Request) (Subject, error) {
	token, bearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !bearer {
		cookie, e := r.Cookie(s.cookie)
		if e != nil {
			return Subject{}, unauthorized()
		}
		token = cookie.Value
	}
	user, e := s.auth.authenticate(token)
	if e != nil {
		return Subject{}, e
	}
	claimed := r.Header.Get("X-Fons-Session")
	if !bearer && r.URL.Path != prefix+"ui/manifest" && claimed == "" || claimed != "" && user.Session != claimed {
		return Subject{}, unauthorized()
	}
	return user, nil
}
func (s *Server) session(w http.ResponseWriter, r *http.Request, requestID string) {
	if r.Method == http.MethodDelete {
		user, e := s.authenticate(r)
		if e == nil {
			e = s.Revoke(r.Context(), user.Session)
		}
		if e != nil {
			s.failure(w, requestID, "", e)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: s.cookie, Path: prefix, MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteStrictMode})
		w.WriteHeader(http.StatusNoContent)
		return
	}
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || r.Method != http.MethodPost || r.ContentLength != 0 {
		s.failure(w, requestID, "", unauthorized())
		return
	}
	err := s.gate.Exclusive(r.Context(), func(context.Context) error {
		user, e := s.auth.authenticate(token)
		if e != nil {
			return e
		}
		switching := false
		if cookie, e := r.Cookie(s.cookie); e == nil {
			if old, e := s.auth.authenticate(cookie.Value); e == nil && old.Session != user.Session {
				s.revoke(old.Session)
				switching = true
			}
		}
		http.SetCookie(w, &http.Cookie{Name: s.cookie, Value: token, Path: prefix, HttpOnly: true, SameSite: http.SameSiteStrictMode, Expires: user.Expires})
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"request_id": requestID, "session_id": user.Session})
		// Send the new cookie before releasing the gate to old SSE readers.
		if switching {
			_ = http.NewResponseController(w).Flush()
		}
		return nil
	})
	if err != nil {
		s.failure(w, requestID, "", err)
	}
}
