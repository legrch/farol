package browser

import (
	"fmt"
	"reflect"
	"testing"
)

// fill gives every leaf a distinct value, so a dropped or crossed field shows.
// Of the booleans only the one numbered on is true; it returns how many it met.
func fill(v reflect.Value, n *int, on int) (bools int) {
	switch v.Kind() {
	case reflect.Struct:
		for i := range v.NumField() {
			bools += fill(v.Field(i), n, on-bools)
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
		v.SetBool(on == 0)
		return 1
	default:
		panic("unmapped kind " + v.Kind().String())
	}
	return bools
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
	for on, bools := -1, 0; on < bools; on++ {
		var input A
		n := 0
		bools = fill(reflect.ValueOf(&input).Elem(), &n, on)
		same(t, reflect.TypeFor[A]().String(), reflect.ValueOf(input), reflect.ValueOf(convert(input)))
	}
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
