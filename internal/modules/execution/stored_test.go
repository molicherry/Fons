//go:build fons_data

package execution

import (
	"encoding/json"
	"strings"
	"testing"

	"fons.dev/fons/internal/fault"
)

func TestStoredField(t *testing.T) {
	const original = `{"x":"<"}`
	const limit = len(original)
	for _, s := range []string{original, `{"x": "<"}`, `{"x":"\u003c"}`} {
		got, err := StoredField(json.RawMessage(s), limit)
		if err != nil || string(got) != original {
			t.Fatalf("round trip %q: %v", s, err)
		}
	}
	for _, s := range []string{
		`{"x":"<<"}`,    // Still too large after canonical encoding.
		`{"x":0,"x":1}`, // Ambiguous input cannot collapse to a smaller value.
		`{"x":1.0} `,    // Outside the supported integer profile.
		strings.Repeat(" ", 6*limit) + original,
	} {
		if _, err := StoredField(json.RawMessage(s), limit); err == nil || fault.Public(err).Code != "CONFLICT" {
			t.Fatalf("accepted %q", s)
		}
	}
}
