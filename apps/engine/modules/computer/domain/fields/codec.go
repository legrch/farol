// Package fields reads the fields of one JSON object of a row, and writes the
// bytes that it is read from.
package fields

import (
	"bytes"
	"encoding/json"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
)

const safeInteger = 1<<53 - 1

// Set is the words of a list, each on its own.
func Set(list string) map[string]bool {
	values := map[string]bool{}
	for _, value := range strings.Fields(list) {
		values[value] = true
	}
	return values
}

// Object is a JSON object whose keys are read one by one: a stored shape is
// closed, and a key present with null differs from an absent one.
type Object map[string]json.RawMessage

// Members reads an object, false for any other value.
func Members(raw json.RawMessage) (Object, bool) {
	var value Object
	if len(raw) == 0 || json.Unmarshal(raw, &value) != nil || value == nil {
		return nil, false
	}
	return value, true
}

// Closed reports that every required key is present and no other than these and
// the optional ones.
func (o Object) Closed(required []string, optional ...string) bool {
	found := 0
	for _, key := range required {
		if _, ok := o[key]; !ok {
			return false
		}
		found++
	}
	for _, key := range optional {
		if _, ok := o[key]; ok {
			found++
		}
	}
	return found == len(o)
}

// Null reports the value null.
func Null(raw json.RawMessage) bool {
	return string(raw) == "null"
}

// Text reads a string, false for any other value.
func Text(raw json.RawMessage) (string, bool) {
	var value string
	if len(raw) == 0 || raw[0] != '"' || json.Unmarshal(raw, &value) != nil {
		return "", false
	}
	return value, true
}

// Boolean reads true or false.
func Boolean(raw json.RawMessage) (bool, bool) {
	switch string(raw) {
	case "true":
		return true, true
	case "false":
		return false, true
	}
	return false, false
}

// Integer is a whole number a double holds exactly.
func Integer(raw json.RawMessage, low, high int64) (int64, bool) {
	value, err := strconv.ParseFloat(string(raw), 64)
	if err != nil || value != math.Trunc(value) || value < float64(low) || value > float64(high) {
		return 0, false
	}
	return int64(value), true
}

// Count is a whole number that is not negative.
func Count(raw json.RawMessage) (int64, bool) {
	return Integer(raw, 0, safeInteger)
}

// One reads a string that is one of values.
func One(raw json.RawMessage, values ...string) (string, bool) {
	value, ok := Text(raw)
	if !ok {
		return "", false
	}
	for _, allowed := range values {
		if value == allowed {
			return value, true
		}
	}
	return "", false
}

// Matching reads a string and says whether it matches pattern.
func Matching(raw json.RawMessage, pattern *regexp.Regexp) (string, bool) {
	value, ok := Text(raw)
	return value, ok && pattern.MatchString(value)
}

// SHA reads a text that is a SHA-256 digest.
func SHA(raw json.RawMessage) (string, bool) {
	value, ok := Text(raw)
	return value, ok && digest.Valid(value)
}

// Field reads an optional key into out, and fails only for a present one that
// does not parse.
func Field[T any](o Object, key string, out **T, parse func(json.RawMessage) (T, bool)) bool {
	raw, present := o[key]
	if !present {
		return true
	}
	value, ok := parse(raw)
	if ok {
		*out = &value
	}
	return ok
}

// Nullable reads a required key that may be null.
func Nullable[T any](raw json.RawMessage, out **T, parse func(json.RawMessage) (T, bool)) bool {
	if Null(raw) {
		return true
	}
	value, ok := parse(raw)
	if ok {
		*out = &value
	}
	return ok
}

// Child is a member that is an object; anything else holds nothing.
func Child(in Object, key string) Object {
	value, _ := Members(in[key])
	return value
}

// Present reports a value that is there and not null.
func Present(raw json.RawMessage) bool {
	return len(raw) > 0 && !Null(raw)
}

// TextIs reports that raw is the string value.
func TextIs(raw json.RawMessage, value string) bool {
	got, ok := Text(raw)
	return ok && got == value
}

// With is in with one member replaced.
func With(in Object, key, value string) Object {
	out := Object{}
	for name, raw := range in {
		out[name] = raw
	}
	out[key] = []byte(value)
	return out
}

// List reads an array of at most limit values.
func List(raw json.RawMessage, limit int) ([]json.RawMessage, bool) {
	var values []json.RawMessage
	if len(raw) == 0 || raw[0] != '[' || json.Unmarshal(raw, &values) != nil {
		return nil, false
	}
	return values, len(values) <= limit
}

// Encoded is an object of raw members, which the parser reads key by key, so
// their order is free.
func Encoded(o Object) json.RawMessage {
	raw, err := json.Marshal(o)
	if err != nil {
		return nil
	}
	return raw
}

// Marshal writes value as the files hold it: the bytes JSON.stringify writes,
// without the line's newline.
func Marshal(value any) []byte {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	// Every value here is a closed struct of strings, numbers and booleans.
	if encoder.Encode(value) != nil {
		return nil
	}
	return bytes.TrimSuffix(out.Bytes(), []byte{'\n'})
}
