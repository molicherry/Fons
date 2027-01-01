//go:build fons_web && (linux || windows)

package webapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"fons.dev/fons/internal/core"
	"fons.dev/fons/internal/fault"
)

func TestCommandFailureResponses(t *testing.T) {
	var s Server
	op := strings.Repeat("e", 32) + ".1800000000000." + strings.Repeat("a", 32)
	for _, tc := range []struct {
		err          error
		status       int
		code, action string
	}{
		{context.DeadlineExceeded, 504, "DEADLINE_EXCEEDED", "none"},
		{context.Canceled, 400, "INVALID_ARGUMENT", "none"},
		{errors.Join(context.DeadlineExceeded, fault.New("COMMIT_UNKNOWN", "source.commit")), 503, "COMMIT_UNKNOWN", "reconcile"},
		{errors.Join(fault.New("OWNERSHIP_LOST", "source.epoch"), context.DeadlineExceeded), 503, "OWNERSHIP_LOST", "reconcile"},
	} {
		w := httptest.NewRecorder()
		s.failure(w, "request", op, tc.err)
		var reply struct {
			Operation string `json:"operation_id"`
			Error     struct {
				Code, Action string
				Retryable    *bool
			}
		}
		if json.Unmarshal(w.Body.Bytes(), &reply) != nil || w.Code != tc.status || reply.Operation != op ||
			reply.Error.Code != tc.code || reply.Error.Action != tc.action || reply.Error.Retryable == nil || *reply.Error.Retryable {
			t.Fatal("wrong recovery advice", tc.code, w.Code)
		}
	}
}

func TestHTTPBudgetAndIdentity(t *testing.T) {
	s, u := apiServer(t)
	id := strings.Repeat("e", 32) + ".1800000000000." + strings.Repeat("a", 32)
	body := `{"operation_id":"` + id + `","contract_version":"1.0.0","expected_bindings":{"edit":"1"},"input":{}}`
	key := core.Identity()
	call := func(method, path, raw string, status int, change func(*http.Request)) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, prefix+path, strings.NewReader(raw))
		r.Host = s.address
		r.Header.Set("Origin", "http://"+s.address)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+u.Token)
		r.Header.Set("X-Fons-Reservation", key)
		if change != nil {
			change(r)
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != status || w.Header().Get("X-Request-ID") == "" || strings.Contains(w.Body.String(), u.Token) {
			t.Fatalf("%s %s got %d, want %d: %.160s", method, path, w.Code, status, w.Body.String())
		}
		return w
	}
	call("POST", "commands/owner.put", body, 403, func(r *http.Request) { r.Header.Set("X-Plugin-ID", "admin") })
	call("POST", "commands/owner.put", `{"plugin_id":"admin",`+body[1:], 400, nil)
	call("POST", "commands/owner.put", `{"input":{},`+body[1:], 400, nil)
	call("POST", "commands/owner.put", body, 403, func(r *http.Request) { r.Header.Del("Origin") })
	for _, change := range []func(*http.Request){
		func(r *http.Request) { r.Header.Set("Origin", "https://other.invalid") },
		func(r *http.Request) { r.Host = "other.invalid" },
		func(r *http.Request) { r.Header.Add("Origin", "http://"+s.address) },
		func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") },
	} {
		call("POST", "query-sessions", snapshotBody, 403, change)
	}
	call("POST", "query-sessions", snapshotBody, 401, func(r *http.Request) { r.Header.Set("X-Fons-Session", core.Identity()) })
	cookie := call("POST", "session", "", 200, nil).Result().Cookies()[0]
	if !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode || cookie.Path != prefix {
		t.Fatal("cookie scope")
	}
	browser := func(r *http.Request) { r.Header.Del("Authorization"); r.AddCookie(cookie) }
	call("POST", "query-sessions", snapshotBody, 401, browser)
	call("POST", "query-sessions", strings.Replace(snapshotBody, "1.0.0", "2.0.0", 1), 409, nil)
	call("POST", "query-sessions", strings.Repeat("a", 65537), 429, nil)
	call("POST", "query-sessions", snapshotBody, 200, func(r *http.Request) { browser(r); r.Header.Set("X-Fons-Session", u.Session) })
	call("POST", "query-sessions", snapshotBody, 409, nil)
	call("DELETE", "query-sessions", "", 204, nil)
	call("DELETE", "query-sessions", "", 204, nil)
	if a, b := s.Stats(); a != 0 || b != 0 {
		t.Fatal(a, b)
	}
	call("DELETE", "session", "", 204, nil)
	call("POST", "query-sessions", snapshotBody, 401, nil)
}
