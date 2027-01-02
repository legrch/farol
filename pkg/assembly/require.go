package assembly

import (
	"fmt"
	"reflect"
	"strings"
)

// Part names a required owner. The caller checks concrete values before
// passing them through interfaces, which can hide nil pointers.
type Part struct {
	Name     string
	Present  bool
	Optional bool
}

// Require stops construction at the first missing owner in declaration order.
func Require(parts ...Part) error {
	for _, part := range parts {
		if !part.Optional && !part.Present {
			return fmt.Errorf("the engine requires %s at startup", part.Name)
		}
	}
	return nil
}

// Complete returns deps, the inputs of one owner, when every exported field that
// can be nil is set. A forgotten input is a programming error: it panics with
// the owner's path below its modules root and with every absent name.
func Complete[D any](deps D) D {
	fields := reflect.ValueOf(deps)
	typ := fields.Type()
	var missing []string
	for i := range fields.NumField() {
		field := typ.Field(i)
		if !field.IsExported() {
			continue
		}
		value := fields.Field(i)
		if value.Kind() == reflect.Interface && !value.IsNil() {
			value = value.Elem()
		}
		switch value.Kind() {
		case reflect.Interface, reflect.Func, reflect.Pointer, reflect.Map, reflect.Slice, reflect.Chan:
			emptySecret := value.Type() == reflect.TypeFor[[]byte]() && value.Len() == 0
			if value.IsNil() || emptySecret {
				missing = append(missing, field.Name)
			}
		}
	}
	if len(missing) > 0 {
		_, path, ok := strings.Cut(typ.PkgPath(), "/modules/")
		if !ok {
			path = typ.PkgPath()
		}
		panic(path + ": missing " + strings.Join(missing, ", "))
	}
	return deps
}
