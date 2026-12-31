package ipc

import (
	"reflect"
	"testing"
)

type canonicalInner struct {
	ID    string
	Count int `json:",omitempty"`
}

type canonicalOuter struct {
	Name     string
	Inner    canonicalInner
	Optional *canonicalInner
	List     []canonicalInner
	Fixed    [2]canonicalInner
	Digest   [4]byte
	Tagged   string `json:"tagged"`
	hidden   string
}

func TestCanonicalFields(t *testing.T) {
	target := reflect.TypeFor[canonicalOuter]()
	for _, c := range []struct {
		name string
		raw  string
		want bool
	}{
		{"empty object", `{}`, true},
		{"exact names", `{"Name":"n","Inner":{"ID":"i","Count":1},"Optional":{"ID":"o"},"List":[{"ID":"a"},{}],"Fixed":[{},{"ID":"b"}],"Digest":[1,2,3,4]}`, true},
		{"null pointer", `{"Optional":null}`, true},
		{"null pointer with spaces", `{"Optional": null }`, true},
		{"null slice", `{"List":null}`, true},
		{"scalar values are not inspected", `{"Name":5}`, true},
		{"case alias", `{"name":"n"}`, false},
		{"nested case alias", `{"Inner":{"id":"i"}}`, false},
		{"alias in pointer", `{"Optional":{"Id":"o"}}`, false},
		{"alias in slice element", `{"List":[{"ID":"a"},{"iD":"b"}]}`, false},
		{"alias in array element", `{"Fixed":[{"ID":"a"},{"id":"b"}]}`, false},
		{"unknown field", `{"Other":1}`, false},
		{"json tag is not the field name", `{"tagged":"t"}`, false},
		{"field name despite json tag", `{"Tagged":"t"}`, true},
		{"unexported field", `{"hidden":"h"}`, false},
		{"top-level null", `null`, false},
		{"top-level array", `[]`, false},
		{"top-level string", `"x"`, false},
		{"malformed", `{`, false},
		{"struct expected", `{"Inner":"text"}`, false},
		{"array expected", `{"List":{"ID":"a"}}`, false},
		{"slice of scalars", `{"Digest":[1,"x",{}]}`, true},
	} {
		if got := CanonicalFields([]byte(c.raw), target); got != c.want {
			t.Errorf("%s: CanonicalFields(%s) = %v, want %v", c.name, c.raw, got, c.want)
		}
	}
	if !CanonicalFields([]byte(`null`), reflect.TypeFor[*canonicalInner]()) || CanonicalFields([]byte(`{"id":"x"}`), reflect.TypeFor[*canonicalInner]()) {
		t.Fatal("top-level pointer target")
	}
	if !CanonicalFields([]byte(`anything`), reflect.TypeFor[string]()) {
		t.Fatal("a scalar target is not inspected")
	}
}
