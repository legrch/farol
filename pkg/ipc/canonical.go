package ipc

import (
	"bytes"
	"encoding/json"
	"io"
	"reflect"
	"strconv"
	"strings"
)

// Decode strictly decodes one canonical JSON value of T: valid JSON, exact
// field spellings, every byte array exactly its length, no unknown field and
// nothing after the value. It checks spellings and lengths only; it does not
// require every field to be present (see PresentFields).
func Decode[T any](raw []byte, value *T) bool {
	if ValidateJSON(raw) != nil || !CanonicalFields(raw, reflect.TypeFor[T]()) || !ExactByteArrays(raw, reflect.TypeFor[T]()) {
		return false
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	return d.Decode(value) == nil && d.Decode(new(any)) == io.EOF
}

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

// PresentFields reports whether raw gives every field of target, recursively,
// as a present non-null value: every struct field encoding/json decodes, by
// its exact Go name, every pointer's element, exactly a fixed array's length
// of elements, and every slice and map element. An omitted or null field
// decodes as its zero value, so a frame that must be compared whole with an
// expected value could otherwise match it while incomplete. It accepts no
// optional field; use it only on such frames. Callers still check spellings
// and decode strictly.
func PresentFields(raw json.RawMessage, target reflect.Type) bool {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return false
	}
	switch target.Kind() {
	case reflect.Pointer:
		return PresentFields(raw, target.Elem())
	case reflect.Struct:
		var object map[string]json.RawMessage
		if json.Unmarshal(raw, &object) != nil {
			return false
		}
		return presentStruct(object, target)
	case reflect.Array, reflect.Slice:
		if target.Kind() == reflect.Slice && target.Elem().Kind() == reflect.Uint8 {
			return true // a []byte is a base64 string
		}
		var elements []json.RawMessage
		if json.Unmarshal(raw, &elements) != nil || target.Kind() == reflect.Array && len(elements) != target.Len() {
			return false
		}
		for _, value := range elements {
			if !PresentFields(value, target.Elem()) {
				return false
			}
		}
	case reflect.Map:
		var values map[string]json.RawMessage
		if json.Unmarshal(raw, &values) != nil {
			return false
		}
		for _, value := range values {
			if !PresentFields(value, target.Elem()) {
				return false
			}
		}
	}
	return true
}

// presentStruct requires every field encoding/json decodes from object by its
// exact Go name. An untagged embedded struct, or pointer to one, is flattened
// as encoding/json flattens it: its fields are required at this level. Any
// other embedded field is required by its own name, and fields encoding/json
// ignores are skipped.
func presentStruct(object map[string]json.RawMessage, target reflect.Type) bool {
	for i := 0; i < target.NumField(); i++ {
		field := target.Field(i)
		tag := field.Tag.Get("json")
		if tag == "-" {
			continue
		}
		if field.Anonymous {
			embedded := field.Type
			if embedded.Kind() == reflect.Pointer {
				embedded = embedded.Elem()
			}
			if !field.IsExported() && embedded.Kind() != reflect.Struct {
				continue
			}
			if embedded.Kind() == reflect.Struct && strings.Split(tag, ",")[0] == "" {
				if !presentStruct(object, embedded) {
					return false
				}
				continue
			}
		} else if !field.IsExported() {
			continue
		}
		value, ok := object[field.Name]
		if !ok || !PresentFields(value, field.Type) {
			return false
		}
	}
	return true
}
