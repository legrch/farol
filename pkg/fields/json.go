package fields

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"unicode/utf8"
)

var errInvalid = errors.New("invalid JSON object")

// Parse rejects duplicate keys, invalid UTF-8, excessive nesting and trailing values
// before extracting exact case-sensitive fields. Extensions remain legal.
func Parse(raw []byte) (map[string]json.RawMessage, error) {
	if len(raw) == 0 || len(raw) > 8*1024*1024 || !utf8.Valid(raw) {
		return nil, errInvalid
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	remaining := 100000
	if err := value(d, 0, &remaining); err != nil {
		return nil, err
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, errInvalid
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil || m == nil {
		return nil, errInvalid
	}
	return m, nil
}
func value(d *json.Decoder, depth int, remaining *int) error {
	*remaining--
	if depth > 64 || *remaining < 0 {
		return errInvalid
	}
	t, err := d.Token()
	if err != nil {
		return errInvalid
	}
	x, ok := t.(json.Delim)
	if !ok {
		return nil
	}
	switch x {
	case '{':
		keys := map[string]bool{}
		for d.More() {
			k, err := d.Token()
			if err != nil {
				return errInvalid
			}
			s, ok := k.(string)
			if !ok || keys[s] {
				return errInvalid
			}
			keys[s] = true
			if err := value(d, depth+1, remaining); err != nil {
				return err
			}
		}
		t, err := d.Token()
		if err != nil || t != json.Delim('}') {
			return errInvalid
		}
	case '[':
		for d.More() {
			if err := value(d, depth+1, remaining); err != nil {
				return err
			}
		}
		t, err := d.Token()
		if err != nil || t != json.Delim(']') {
			return errInvalid
		}
	default:
		return errInvalid
	}
	return nil
}

// Object reads a nested JSON object.
func Object(m map[string]json.RawMessage, key string) (map[string]json.RawMessage, bool) {
	raw, ok := m[key]
	if !ok {
		return nil, false
	}
	out, err := Parse(raw)
	return out, err == nil
}

// Text reads a non-null JSON string.
func Text(m map[string]json.RawMessage, key string) (string, bool) {
	raw, ok := m[key]
	if !ok || bytes.Equal(raw, []byte("null")) {
		return "", false
	}
	var s string
	err := json.Unmarshal(raw, &s)
	return s, err == nil
}

// Bool reads a non-null JSON boolean.
func Bool(m map[string]json.RawMessage, key string) (bool, bool) {
	raw, ok := m[key]
	if !ok || bytes.Equal(raw, []byte("null")) {
		return false, false
	}
	var b bool
	err := json.Unmarshal(raw, &b)
	return b, err == nil
}

// Array reads at most max elements and rejects longer arrays.
func Array(m map[string]json.RawMessage, key string, max int) ([]json.RawMessage, bool) {
	raw, ok := m[key]
	if !ok || bytes.Equal(raw, []byte("null")) {
		return nil, false
	}
	var a []json.RawMessage
	err := json.Unmarshal(raw, &a)
	return a, err == nil && len(a) <= max
}

// Equals reports whether a string field matches exactly.
func Equals(m map[string]json.RawMessage, key, expected string) bool {
	s, ok := Text(m, key)
	return ok && s == expected
}

// Next returns the next cursor, whether this is the last page, and validity.
func Next(m map[string]json.RawMessage) (string, bool, bool) {
	raw, ok := m["nextCursor"]
	if !ok {
		return "", false, false
	}
	if bytes.Equal(raw, []byte("null")) {
		return "", true, true
	}
	s, ok := Text(m, "nextCursor")
	return s, false, ok && Token(s, 4096)
}

// Token accepts bounded UTF-8 without spaces or ASCII control characters.
func Token(s string, limit int) bool {
	if s == "" || len(s) > limit || !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if r <= 32 || r == 127 {
			return false
		}
	}
	return true
}
