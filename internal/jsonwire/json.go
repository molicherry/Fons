// Package jsonwire implements the deliberately small JSON profile used by the
// local control protocol and command digests. It rejects ambiguous input before
// encoding/json can silently replace invalid text or discard duplicate keys.
package jsonwire

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

const maxDepth = 64

// Parse accepts one UTF-8 JSON value, safe integer numbers and unique object
// keys. Strings must contain paired UTF-16 escapes. It never normalizes Unicode.
func Parse(data []byte) (any, error) {
	if !utf8.Valid(data) {
		return nil, errors.New("invalid UTF-8")
	}
	if err := validEscapes(data); err != nil {
		return nil, err
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	v, err := value(d, 0)
	if err != nil {
		return nil, err
	}
	if _, err = d.Token(); err != io.EOF {
		return nil, errors.New("multiple JSON values")
	}
	return v, nil
}

func value(d *json.Decoder, depth int) (any, error) {
	if depth > maxDepth {
		return nil, errors.New("JSON nesting limit")
	}
	t, err := d.Token()
	if err != nil {
		return nil, err
	}
	switch t := t.(type) {
	case json.Delim:
		switch t {
		case '{':
			m := map[string]any{}
			for d.More() {
				k, err := d.Token()
				if err != nil {
					return nil, err
				}
				key, ok := k.(string)
				if !ok {
					return nil, errors.New("invalid object key")
				}
				if _, exists := m[key]; exists {
					return nil, errors.New("duplicate JSON key")
				}
				v, err := value(d, depth+1)
				if err != nil {
					return nil, err
				}
				m[key] = v
			}
			end, err := d.Token()
			if err != nil || end != json.Delim('}') {
				return nil, errors.New("invalid object")
			}
			return m, nil
		case '[':
			a := []any{}
			for d.More() {
				v, err := value(d, depth+1)
				if err != nil {
					return nil, err
				}
				a = append(a, v)
			}
			end, err := d.Token()
			if err != nil || end != json.Delim(']') {
				return nil, errors.New("invalid array")
			}
			return a, nil
		}
		return nil, errors.New("unexpected delimiter")
	case json.Number:
		n, err := strconv.ParseInt(string(t), 10, 64)
		if err != nil || n < -9007199254740991 || n > 9007199254740991 || string(t) == "-0" {
			return nil, errors.New("number must be a canonical safe integer")
		}
		return n, nil
	case string, bool, nil:
		return t, nil
	default:
		return nil, errors.New("invalid JSON token")
	}
}

func validEscapes(data []byte) error {
	for i := 0; i < len(data); i++ {
		if data[i] != '"' {
			continue
		}
		for i++; i < len(data) && data[i] != '"'; i++ {
			if data[i] != '\\' {
				continue
			}
			i++
			if i >= len(data) {
				return errors.New("truncated escape")
			}
			if data[i] != 'u' {
				continue
			}
			if i+4 >= len(data) {
				return errors.New("truncated Unicode escape")
			}
			n, err := strconv.ParseUint(string(data[i+1:i+5]), 16, 16)
			if err != nil {
				return err
			}
			i += 4
			if n >= 0xDC00 && n <= 0xDFFF {
				return errors.New("unpaired low surrogate")
			}
			if n >= 0xD800 && n <= 0xDBFF {
				if i+6 >= len(data) || data[i+1] != '\\' || data[i+2] != 'u' {
					return errors.New("unpaired high surrogate")
				}
				low, err := strconv.ParseUint(string(data[i+3:i+7]), 16, 16)
				if err != nil || low < 0xDC00 || low > 0xDFFF {
					return errors.New("unpaired high surrogate")
				}
				i += 6
			}
		}
	}
	return nil
}

// Validate checks the wire profile without assigning a Go value.
func Validate(data []byte) error { _, err := Parse(data); return err }

func StrictDecode(data []byte, target any) error { return Decode(data, target) }
func Canonicalize(data []byte) ([]byte, error)   { return Canonical(data) }

// Decode additionally rejects unknown and case-aliased fields, and null for
// nonnullable typed fields. Go's default field matching alone is insufficient.
func Decode(data []byte, target any) error {
	v, err := Parse(data)
	if err != nil {
		return err
	}
	t := reflect.TypeOf(target)
	if t == nil || t.Kind() != reflect.Pointer {
		return errors.New("target must be a pointer")
	}
	if err = fields(v, t.Elem()); err != nil {
		return err
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	d.UseNumber()
	return d.Decode(target)
}

var rawType = reflect.TypeFor[json.RawMessage]()

func fields(v any, t reflect.Type) error {
	if t == rawType || t.Kind() == reflect.Interface {
		return nil
	}
	if t.Kind() == reflect.Pointer {
		if v == nil {
			return nil
		}
		return fields(v, t.Elem())
	}
	if v == nil {
		return errors.New("null is not allowed")
	}
	switch t.Kind() {
	case reflect.Struct:
		m, ok := v.(map[string]any)
		if !ok {
			return errors.New("object required")
		}
		allowed := map[string]reflect.Type{}
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			if !f.IsExported() {
				continue
			}
			tag := strings.Split(f.Tag.Get("json"), ",")[0]
			if tag == "-" {
				continue
			}
			if tag == "" {
				tag = f.Name
			}
			allowed[tag] = f.Type
		}
		for key, item := range m {
			ft, ok := allowed[key]
			if !ok {
				return fmt.Errorf("unknown field %q", key)
			}
			if err := fields(item, ft); err != nil {
				return err
			}
		}
	case reflect.Slice, reflect.Array:
		a, ok := v.([]any)
		if !ok {
			return errors.New("array required")
		}
		for _, item := range a {
			if err := fields(item, t.Elem()); err != nil {
				return err
			}
		}
	case reflect.Map:
		m, ok := v.(map[string]any)
		if !ok {
			return errors.New("object required")
		}
		for _, item := range m {
			if err := fields(item, t.Elem()); err != nil {
				return err
			}
		}
	}
	return nil
}

// Canonical emits RFC 8785 ordering/string escaping for the command profile's
// safe-integer subset. UTF-16 key order differs from Go's UTF-8 map order.
func Canonical(data []byte) ([]byte, error) {
	v, err := Parse(data)
	if err != nil {
		return nil, err
	}
	var b bytes.Buffer
	canonical(&b, v)
	return b.Bytes(), nil
}

func canonical(b *bytes.Buffer, v any) {
	switch v := v.(type) {
	case nil:
		b.WriteString("null")
	case bool:
		if v {
			b.WriteString("true")
		} else {
			b.WriteString("false")
		}
	case int64:
		b.WriteString(strconv.FormatInt(v, 10))
	case string:
		quote(b, v)
	case []any:
		b.WriteByte('[')
		for i, item := range v {
			if i > 0 {
				b.WriteByte(',')
			}
			canonical(b, item)
		}
		b.WriteByte(']')
	case map[string]any:
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool {
			a, b := utf16.Encode([]rune(keys[i])), utf16.Encode([]rune(keys[j]))
			for p := 0; p < len(a) && p < len(b); p++ {
				if a[p] != b[p] {
					return a[p] < b[p]
				}
			}
			return len(a) < len(b)
		})
		b.WriteByte('{')
		for i, key := range keys {
			if i > 0 {
				b.WriteByte(',')
			}
			quote(b, key)
			b.WriteByte(':')
			canonical(b, v[key])
		}
		b.WriteByte('}')
	}
}

func quote(b *bytes.Buffer, s string) {
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString("\\\"")
		case '\\':
			b.WriteString("\\\\")
		case '\b':
			b.WriteString("\\b")
		case '\t':
			b.WriteString("\\t")
		case '\n':
			b.WriteString("\\n")
		case '\f':
			b.WriteString("\\f")
		case '\r':
			b.WriteString("\\r")
		default:
			if r < 0x20 {
				fmt.Fprintf(b, "\\u%04x", r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
}

func Digest(v any) (string, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	data, err = Canonical(data)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}
