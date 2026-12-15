package ipc

import (
	"bytes"
	"encoding/json"
	"reflect"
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
