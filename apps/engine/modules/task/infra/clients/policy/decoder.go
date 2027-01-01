// Package policy supplies native, deterministic Task policy adapters.
package policy

import (
	"bytes"
	"encoding/json"
	"errors"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/kernel/domain/codec"
)

type JSONDecoder struct{}

var errInvalid = errors.New("invalid Task model policy JSON")

func optionalString(o map[string]any, key string) (*string, bool) {
	v, exists := o[key]
	if !exists {
		return nil, true
	}
	s, ok := v.(string)
	if !ok {
		return nil, false
	}
	return &s, true
}

func object(v any, keys ...string) (map[string]any, bool) {
	o, ok := v.(map[string]any)
	if !ok {
		return nil, false
	}
	for key := range o {
		found := false
		for _, allowed := range keys {
			found = found || key == allowed
		}
		if !found {
			return nil, false
		}
	}
	return o, true
}

func decode(raw []byte, limit int) (any, error) {
	if len(raw) > limit || !utf8.Valid(raw) || !json.Valid(raw) || !codec.Paired(raw) {
		return nil, errInvalid
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	return readValue(d, 0)
}

// The schema contains only objects and strings (plus a nullable policy root).
// Bounded depth/width also reject pathological JSON before allocating DTO maps.
func readValue(d *json.Decoder, depth int) (any, error) {
	if depth > 5 {
		return nil, errInvalid
	}
	token, err := d.Token()
	if err != nil {
		return nil, errInvalid
	}
	switch v := token.(type) {
	case nil, string:
		return v, nil
	case json.Delim:
		if v != '{' {
			return nil, errInvalid
		}
		o := make(map[string]any)
		for d.More() {
			key, err := d.Token()
			if err != nil {
				return nil, errInvalid
			}
			name, ok := key.(string)
			if !ok {
				return nil, errInvalid
			}
			if _, exists := o[name]; exists || len(o) >= 64 {
				return nil, errInvalid
			}
			value, err := readValue(d, depth+1)
			if err != nil {
				return nil, err
			}
			o[name] = value
		}
		end, err := d.Token()
		if err != nil || end != json.Delim('}') {
			return nil, errInvalid
		}
		return o, nil
	default:
		return nil, errInvalid
	}
}
