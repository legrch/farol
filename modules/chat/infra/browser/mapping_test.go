package browser

import (
	"fmt"
	"reflect"
	"testing"
)

// fill gives every leaf a distinct value, so a dropped or crossed field shows.
func fill(v reflect.Value, n *int) {
	switch v.Kind() {
	case reflect.Struct:
		for i := range v.NumField() {
			fill(v.Field(i), n)
		}
	case reflect.String:
		*n++
		v.SetString(fmt.Sprintf("value-%d", *n))
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		*n++
		v.SetUint(uint64(*n))
	case reflect.Int, reflect.Int64:
		*n++
		v.SetInt(int64(*n))
	case reflect.Bool:
		v.SetBool(true)
	default:
		panic("unmapped kind " + v.Kind().String())
	}
}

// same compares two parallel types by field name and leaf value.
func same(t *testing.T, path string, from, to reflect.Value) {
	t.Helper()
	switch from.Kind() {
	case reflect.Struct:
		if from.NumField() != to.NumField() {
			t.Errorf("%s: field count %d != %d", path, from.NumField(), to.NumField())
		}
		for i := range from.NumField() {
			name := from.Type().Field(i).Name
			other := to.FieldByName(name)
			if !other.IsValid() {
				t.Errorf("%s.%s is missing", path, name)
				continue
			}
			same(t, path+"."+name, from.Field(i), other)
		}
	default:
		if got, want := fmt.Sprint(to), fmt.Sprint(from); got != want {
			t.Errorf("%s=%s, want %s", path, got, want)
		}
	}
}

func mapped[A, B any](t *testing.T, convert func(A) B) {
	t.Helper()
	var input A
	n := 0
	fill(reflect.ValueOf(&input).Elem(), &n)
	same(t, reflect.TypeFor[A]().String(), reflect.ValueOf(input), reflect.ValueOf(convert(input)))
}

func TestEveryBrowserValueMapsFieldForField(t *testing.T) {
	mapped(t, identityFromPort)
	mapped(t, identityToPort)
	mapped(t, selectionFromPort)
	mapped(t, selectionToPort)
	mapped(t, leaseFromPort)
	mapped(t, leaseToPort)
	mapped(t, bindingFromPort)
	mapped(t, bindingToPort)
	mapped(t, resolutionFromPort)
	mapped(t, resolutionToPort)
	mapped(t, verificationFromPort)
	mapped(t, verificationToPort)
	mapped(t, targetFromPort)
	mapped(t, requiredFromPort)
	mapped(t, requiredToPort)
	mapped(t, factFromPort)
	mapped(t, factToPort)
	mapped(t, factsFromPort)
	mapped(t, factsToPort)
	mapped(t, accountFromPort)
	mapped(t, accountToPort)
}
