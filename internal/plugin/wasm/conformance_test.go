//go:build fons_wasm

package wasm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"fons.dev/fons/internal/fault"
)

func TestGuestProtocolAndExecutionLimits(t *testing.T) {
	host := NewHost()
	code := buildGuestAt(t, "testdata/guest", "-s -w")
	p, err := host.Compile(t.Context(), code)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Retire()
	for _, tc := range []struct{ mode, code string }{
		{"empty", "INVALID_ARGUMENT"}, {"partial", "INVALID_ARGUMENT"}, {"two", "INVALID_ARGUMENT"},
		{"wrong-id", "INVALID_ARGUMENT"}, {"unknown", "INVALID_ARGUMENT"}, {"exit", "INTERNAL"},
		{"wrong-version", "INVALID_ARGUMENT"}, {"duplicate", "INVALID_ARGUMENT"}, {"unsafe-integer", "INVALID_ARGUMENT"},
		{"invalid-error", "INVALID_ARGUMENT"}, {"oversize-plan", "INVALID_ARGUMENT"},
		{"bounds", "INVALID_ARGUMENT"}, {"ignored-denial", "FORBIDDEN"},
		{"open-limit", "RESOURCE_EXHAUSTED"}, {"count-limit", "RESOURCE_EXHAUSTED"},
		{"response-limit", "RESOURCE_EXHAUSTED"}, {"long-stdout", "RESOURCE_EXHAUSTED"},
		{"long-stderr", "RESOURCE_EXHAUSTED"}, {"loop", "DEADLINE_EXCEEDED"},
		{"handles", ""}, {"stdout-minus", ""}, {"stdout-limit", ""}, {"stderr-minus", ""}, {"stderr-limit", ""},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			r := request()
			r.Input = json.RawMessage(`{"text":"` + tc.mode + `"}`)
			calls := 0
			start := time.Now()
			response, err := p.Invoke(t.Context(), r, allow, func(context.Context, string, string, json.RawMessage) (json.RawMessage, error) {
				calls++
				switch tc.mode {
				case "ignored-denial":
					return nil, fault.New("FORBIDDEN", "private-reason")
				case "response-limit":
					return json.RawMessage(`"` + strings.Repeat("a", maxQueryBytes/2) + `"`), nil
				}
				return json.RawMessage(`{"text":"ok"}`), nil
			})
			if tc.code == "" {
				want := 0
				if tc.mode == "handles" {
					want = 1
				}
				if err != nil || !response.OK || calls != want {
					t.Fatalf("successful guest: %+v, calls %d, error %v", response, calls, err)
				}
			} else if err == nil || response.OK || fault.Public(err).Code != tc.code {
				t.Fatalf("wanted %s, got %+v %v", tc.code, response, err)
			}
			if tc.mode == "loop" && (!errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 2*time.Second) {
				t.Fatalf("loop did not stop within drain budget: %v", err)
			}
			if len(host.running)+len(host.queued)+len(p.local)+p.active != 0 {
				t.Fatal("failed guest retained an execution slot")
			}
		})
	}
	t.Run("input budget", func(t *testing.T) {
		for _, delta := range []int{-1, 0, 1} {
			r := request()
			r.Input = json.RawMessage(`{"text":""}`)
			prefix, _ := json.Marshal(r)
			r.Input = json.RawMessage(`{"text":"` + strings.Repeat("a", maxIO-len(prefix)+delta) + `"}`)
			response, err := p.Invoke(t.Context(), r, allow, nil)
			if delta > 0 && (err == nil || fault.Public(err).Code != "RESOURCE_EXHAUSTED") || delta <= 0 && (err != nil || !response.OK) {
				t.Fatalf("input limit%+d: %+v %v", delta, response, err)
			}
		}
	})
	<-p.Retire()
	t.Run("import allowlist", func(t *testing.T) {
		bad := bytes.Replace(code, []byte("fons_query_v1"), []byte("test_write_v1"), 1)
		if bytes.Equal(bad, code) {
			t.Fatal("missing expected guest import")
		}
		if _, err := host.Compile(t.Context(), bad); err == nil || fault.Public(err).Code != "UNSUPPORTED_VERSION" || len(host.programs) != 0 {
			t.Fatalf("unapproved guest import: %v", err)
		}
	})
	t.Run("compilation capacity", func(t *testing.T) {
		for range maxPrograms {
			host.programs <- struct{}{}
		}
		if _, err := host.Compile(t.Context(), code); err == nil || fault.Public(err).Code != "RESOURCE_EXHAUSTED" {
			t.Fatalf("compiled beyond budget: %v", err)
		}
	})
}
