package ipc

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strconv"
)

// CanonicalFields reports whether every object key in raw, recursively, is the
// exact exported field name of target. encoding/json accepts case aliases even
// with DisallowUnknownFields, so two differently spelled keys could otherwise
// overwrite one selected value. A struct target requires an object and an
// array or slice target an array; a null pointer or slice is accepted and
// scalar values are not inspected. It checks spellings only: callers still
// validate the JSON and decode it strictly.
func CanonicalFields(raw json.RawMessage, target reflect.Type) bool {
	switch target.Kind() {
	case reflect.Pointer:
		if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			return true
		}
		return CanonicalFields(raw, target.Elem())
	case reflect.Struct:
		var object map[string]json.RawMessage
		if json.Unmarshal(raw, &object) != nil || object == nil {
			return false
		}
		for name, value := range object {
			field, ok := target.FieldByName(name)
			if !ok || field.PkgPath != "" || field.Name != name || !CanonicalFields(value, field.Type) {
				return false
			}
		}
	case reflect.Array, reflect.Slice:
		var elements []json.RawMessage
		if json.Unmarshal(raw, &elements) != nil {
			return false
		}
		for _, value := range elements {
			if !CanonicalFields(value, target.Elem()) {
				return false
			}
		}
	}
	return true
}

// ExactByteArrays reports whether every fixed-size byte array of target in raw,
// recursively, is a JSON array of exactly its length whose elements are all
// integers from 0 to 255. encoding/json discards excess elements, zero-fills
// missing ones and skips a null element when it decodes into [N]byte, so a
// malformed digest could otherwise decode as a valid one. Keys are matched by
// exact field name, as CanonicalFields requires, and map values against the
// map's element type; a null pointer, slice or map is accepted, other values
// are not inspected, and callers still validate the JSON and decode it
// strictly.
func ExactByteArrays(raw json.RawMessage, target reflect.Type) bool {
	switch target.Kind() {
	case reflect.Pointer:
		if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			return true
		}
		return ExactByteArrays(raw, target.Elem())
	case reflect.Struct:
		var object map[string]json.RawMessage
		if json.Unmarshal(raw, &object) != nil || object == nil {
			return false
		}
		for name, value := range object {
			field, ok := target.FieldByName(name)
			if !ok || field.Name != name || !ExactByteArrays(value, field.Type) {
				return false
			}
		}
	case reflect.Array, reflect.Slice:
		if target.Kind() == reflect.Slice && target.Elem().Kind() == reflect.Uint8 {
			return true // a []byte is a base64 string
		}
		var elements []json.RawMessage
		if json.Unmarshal(raw, &elements) != nil {
			return false
		}
		if target.Kind() == reflect.Array && target.Elem().Kind() == reflect.Uint8 {
			if elements == nil || len(elements) != target.Len() {
				return false
			}
			for _, value := range elements {
				if _, err := strconv.ParseUint(string(bytes.TrimSpace(value)), 10, 8); err != nil {
					return false
				}
			}
			return true
		}
		for _, value := range elements {
			if !ExactByteArrays(value, target.Elem()) {
				return false
			}
		}
	case reflect.Map:
		var values map[string]json.RawMessage
		if json.Unmarshal(raw, &values) != nil {
			return false
		}
		for _, value := range values {
			if !ExactByteArrays(value, target.Elem()) {
				return false
			}
		}
	}
	return true
}
