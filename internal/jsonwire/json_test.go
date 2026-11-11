package jsonwire

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"testing"
)

func TestDesignCanonicalizationVectors(t *testing.T) {
	data, err := os.ReadFile("../../docs/contracts/core-examples.json")
	if err != nil {
		t.Fatal(err)
	}
	var vectors struct {
		DigestVectors []struct {
			Name      string          `json:"name"`
			Input     json.RawMessage `json:"input"`
			Canonical string          `json:"canonical_utf8"`
			SHA       string          `json:"sha256"`
		} `json:"digest_vectors"`
		Rejections []struct {
			JSON string `json:"json"`
		} `json:"canonicalization_rejections"`
	}
	if err = json.Unmarshal(data, &vectors); err != nil {
		t.Fatal(err)
	}
	for _, v := range vectors.DigestVectors {
		t.Run(v.Name, func(t *testing.T) {
			canonical, err := Canonical(v.Input)
			if err != nil {
				t.Fatal(err)
			}
			if string(canonical) != v.Canonical {
				t.Fatalf("canonical got %s want %s", canonical, v.Canonical)
			}
			sum := sha256.Sum256(canonical)
			if hex.EncodeToString(sum[:]) != v.SHA {
				t.Fatalf("digest mismatch")
			}
		})
	}
	for _, v := range vectors.Rejections {
		if _, err = Canonical([]byte(v.JSON)); err == nil {
			t.Fatalf("accepted %s", v.JSON)
		}
	}
}

func TestStrictDecodingBeforeGoAssignment(t *testing.T) {
	type request struct {
		RecordID string `json:"record_id"`
		Text     string `json:"text"`
	}
	bad := []string{`{"record_id":"r","record_id":"s"}`, `{"record_id":"r","\u0072ecord_id":"s"}`, `{"Record_ID":"r","text":"x"}`, `{"record_id":"r","unknown":true}`, `{"record_id":null}`, `null`, `{"record_id":"\ud800"}`, `{"record_id":"\udc00"}`, `{"record_id":"\ud800\ud800"}`, `{"text":1.0}`, `{"text":1e0}`, `{"text":-0}`, `{"text":9007199254740992}`, `{"text":"x"} {}`, `{"text":"` + string([]byte{0xff}) + `"}`}
	for _, s := range bad {
		var r request
		if err := Decode([]byte(s), &r); err == nil {
			t.Fatalf("accepted %q", s)
		}
	}
	var r request
	if err := Decode([]byte(`{"record_id":"r","text":"\ud800\udc00"}`), &r); err != nil || r.Text != "𐀀" {
		t.Fatalf("paired Unicode rejected: %+v %v", r, err)
	}
}

func TestCanonicalStringsPreserveUnicodeAndEscapeOnlyJCSCharacters(t *testing.T) {
	canonical, err := Canonical([]byte(`{"x":"<>&\u2028\u2029\u0000\b\t\n\f\r\\\"","é":"é","é":"é"}`))
	if err != nil {
		t.Fatal(err)
	}
	want := "{\"é\":\"é\",\"x\":\"<>&\u2028\u2029\\u0000\\b\\t\\n\\f\\r\\\\\\\"\",\"é\":\"é\"}"
	if string(canonical) != want {
		t.Fatalf("got %q want %q", canonical, want)
	}
}
