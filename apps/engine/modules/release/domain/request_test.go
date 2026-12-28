package domain

import (
	"reflect"
	"strings"
	"testing"
)

// fill gives every field under v a value that is not zero and allocates every
// optional pointer, so a field added later is covered without an edit here.
func fill(t *testing.T, path string, v reflect.Value) {
	t.Helper()
	switch v.Kind() {
	case reflect.Struct:
		for i := range v.NumField() {
			fill(t, path+"."+v.Type().Field(i).Name, v.Field(i))
		}
	case reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
		fill(t, path, v.Elem())
	case reflect.String:
		v.SetString(path)
	case reflect.Int, reflect.Int64:
		v.SetInt(7)
	case reflect.Bool:
		v.SetBool(true)
	default:
		t.Fatalf("%s: Clone, Same and this test do not cover kind %s", path, v.Kind())
	}
}

func fullRequest(t *testing.T) HelperRequest {
	t.Helper()
	var r HelperRequest
	fill(t, "HelperRequest", reflect.ValueOf(&r).Elem())
	return r
}

// change alters one value in place.
func change(v reflect.Value) {
	switch v.Kind() {
	case reflect.String:
		v.SetString(v.String() + "x")
	case reflect.Int, reflect.Int64:
		v.SetInt(v.Int() + 1)
	case reflect.Bool:
		v.SetBool(!v.Bool())
	}
}

// leaves lists the index path of every plain value under typ; a pointer is
// stepped through by the walk of at.
func leaves(typ reflect.Type, prefix []int) (paths [][]int) {
	switch typ.Kind() {
	case reflect.Pointer:
		return leaves(typ.Elem(), prefix)
	case reflect.Struct:
		for i := range typ.NumField() {
			paths = append(paths, leaves(typ.Field(i).Type, append(prefix[:len(prefix):len(prefix)], i))...)
		}
		return paths
	}
	return [][]int{prefix}
}

func at(r *HelperRequest, path []int) reflect.Value {
	v := reflect.ValueOf(r).Elem()
	for _, i := range path {
		v = reflect.Indirect(v).Field(i)
	}
	return reflect.Indirect(v)
}

// A clone shares no pointer with its source: every pointed-to value of the
// clone can change and the source stays as it was.
func TestCloneSharesNothing(t *testing.T) {
	r := fullRequest(t)
	c := r.Clone()
	if !reflect.DeepEqual(r, c) {
		t.Fatal("copy differs")
	}
	value, cloned := reflect.ValueOf(r), reflect.ValueOf(c)
	for i := range value.NumField() {
		if value.Field(i).Kind() == reflect.Pointer && value.Field(i).Pointer() == cloned.Field(i).Pointer() {
			t.Fatalf("%s: the pointer was not cloned", value.Type().Field(i).Name)
		}
	}
	for _, path := range leaves(reflect.TypeOf(r), nil) {
		change(at(&c, path))
	}
	if !reflect.DeepEqual(r, fullRequest(t)) {
		t.Fatal("a copy aliased its source")
	}
	if empty := (HelperRequest{}).Clone(); !reflect.DeepEqual(empty, HelperRequest{}) {
		t.Fatal("an empty request gained a field")
	}
}

// Same compares EVERY field: a change to any single value, behind any optional
// pointer, or the presence of any pointer, is a different request.
func TestSameComparesEveryField(t *testing.T) {
	r := fullRequest(t)
	if !r.Same(r.Clone()) || !r.Same(r) {
		t.Fatal("identical requests differ")
	}
	for _, path := range leaves(reflect.TypeOf(r), nil) {
		c := r.Clone()
		change(at(&c, path))
		if r.Same(c) || c.Same(r) || reflect.DeepEqual(r, c) {
			t.Fatalf("%v: a changed field compared equal", path)
		}
	}
	value := reflect.ValueOf(r)
	for i := range value.NumField() {
		if value.Field(i).Kind() != reflect.Pointer {
			continue
		}
		name := value.Type().Field(i).Name
		c := r.Clone()
		reflect.ValueOf(&c).Elem().Field(i).SetZero()
		if r.Same(c) || c.Same(r) {
			t.Fatalf("%s: an absent pointer compared equal", name)
		}
		if !c.Same(c.Clone()) {
			t.Fatalf("%s: two absent pointers differ", name)
		}
	}
}

// Independently owned equal values are equal: the wire codec allocates anew.
func TestSameReadsValuesRatherThanPointers(t *testing.T) {
	a, b := strings.Repeat("a", 3), strings.Repeat("a", 3)
	left, right := HelperRequest{RelaunchPresentation: &a}, HelperRequest{RelaunchPresentation: &b}
	if !left.Same(right) {
		t.Fatal("independently owned equal values refused")
	}
}
