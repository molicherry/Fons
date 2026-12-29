package headless

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestProcessorMatchesTheDeclaredASCIIContract(t *testing.T) {
	for _, test := range []struct{ in, want string }{
		{"  ab中 c  ", "AB中 C"}, {"", ""}, {"   ", ""}, {"\tabé中 z\n", "\tABé中 Z\n"}, {"　 a 　", "　 A 　"},
	} {
		if got := normalize(test.in); got != test.want {
			t.Fatalf("normalize(%q)=%q want %q", test.in, got, test.want)
		}
	}
}

func TestInputFieldsByteBudgetsAndCanonicalRevisions(t *testing.T) {
	c := NewCommand()
	bad := []string{
		`{"record_id":"r","expected_revision":"0"}`,
		`{"record_id":"r","text":""}`,
		`{"record_id":"r","expected_revision":"00","text":""}`,
		`{"record_id":"r","expected_revision":"+1","text":""}`,
		`{"record_id":"r","expected_revision":"9223372036854775808","text":""}`,
		`{"record_id":"r","expected_revision":0,"text":""}`,
		`{"record_id":"r","expected_revision":"0","text":null}`,
		`{"record_id":"r\u0000","expected_revision":"0","text":""}`,
		`{"record_id":"r","expected_revision":"0","text":"","identity":"admin"}`,
	}
	for _, raw := range bad {
		if _, err := c.Validate(json.RawMessage(raw)); err == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
	for _, size := range []int{1024, 1025} {
		raw, _ := json.Marshal(input{RecordID: "r", ExpectedRevision: "0", Text: strings.Repeat("x", size)})
		_, err := c.Validate(raw)
		if (err == nil) != (size == 1024) {
			t.Fatalf("input text bytes=%d error=%v", size, err)
		}
	}
	for _, size := range []int{254, 256} {
		raw, _ := json.Marshal(input{RecordID: strings.Repeat("é", size/2), ExpectedRevision: "0", Text: ""})
		_, err := c.Validate(raw)
		if (err == nil) != (size <= 255) {
			t.Fatalf("record_id bytes=%d error=%v", size, err)
		}
	}
}
