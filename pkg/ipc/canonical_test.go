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

func TestExactByteArrays(t *testing.T) {
	target := reflect.TypeFor[canonicalOuter]()
	for _, c := range []struct {
		name string
		raw  string
		want bool
	}{
		{"exact digest", `{"Digest":[0,1,128,255]}`, true},
		{"spaces", `{"Digest":[ 0 , 1 ,2, 255 ]}`, true},
		{"absent digest", `{"Name":"n"}`, true},
		{"empty object", `{}`, true},
		{"one excess zero", `{"Digest":[0,1,2,3,0]}`, false},
		{"one excess 255", `{"Digest":[0,1,2,3,255]}`, false},
		{"truncated", `{"Digest":[0,1,2]}`, false},
		{"empty array", `{"Digest":[]}`, false},
		{"null digest", `{"Digest":null}`, false},
		{"null element", `{"Digest":[0,null,2,3]}`, false},
		{"256", `{"Digest":[0,1,2,256]}`, false},
		{"negative", `{"Digest":[0,1,2,-1]}`, false},
		{"fraction", `{"Digest":[0,1,2,1.5]}`, false},
		{"exponent", `{"Digest":[0,1,2,1e2]}`, false},
		{"integral fraction", `{"Digest":[0,1,2,3.0]}`, false},
		{"string element", `{"Digest":[0,1,2,"3"]}`, false},
		{"boolean element", `{"Digest":[0,1,2,true]}`, false},
		{"nested element", `{"Digest":[0,1,2,[3]]}`, false},
		{"string digest", `{"Digest":"AAECAw=="}`, false},
		{"object digest", `{"Digest":{}}`, false},
		{"other values are not inspected", `{"Name":5,"List":[{"ID":"a"}],"Fixed":[{},{}],"Optional":null}`, true},
		{"unknown field", `{"Other":[1]}`, false},
		{"case alias", `{"digest":[0,1,2,3]}`, false},
		{"top-level null", `null`, false},
		{"malformed", `{`, false},
	} {
		if got := ExactByteArrays([]byte(c.raw), target); got != c.want {
			t.Errorf("%s: ExactByteArrays(%s) = %v, want %v", c.name, c.raw, got, c.want)
		}
	}
	type nested struct {
		Pointer *struct{ Digest [2]byte }
		List    []struct{ Digest [2]byte }
		Bytes   []byte
	}
	nestedTarget := reflect.TypeFor[nested]()
	for raw, want := range map[string]bool{
		`{"Pointer":null,"List":null,"Bytes":"AAE="}`:            true,
		`{"Pointer":{"Digest":[1,2]},"List":[{"Digest":[3,4]}]}`: true,
		`{"Pointer":{"Digest":[1,2,3]}}`:                         false,
		`{"List":[{"Digest":[3,4]},{"Digest":[5]}]}`:             false,
		`{"List":[{"Digest":[3,4]},{"Digest":[5,null]}]}`:        false,
	} {
		if got := ExactByteArrays([]byte(raw), nestedTarget); got != want {
			t.Errorf("ExactByteArrays(%s) = %v, want %v", raw, got, want)
		}
	}
}

func TestExactByteArraysChecksMapValues(t *testing.T) {
	type mapped struct {
		Digests  map[string][2]byte
		Pointers map[string]*struct{ Digest [2]byte }
	}
	target := reflect.TypeFor[mapped]()
	for _, c := range []struct {
		name string
		raw  string
		want bool
	}{
		{"valid value", `{"Digests":{"a":[1,2],"b":[0,255]}}`, true},
		{"empty map", `{"Digests":{}}`, true},
		{"null map", `{"Digests":null}`, true},
		{"null pointer value", `{"Pointers":{"a":null}}`, true},
		{"valid nested value", `{"Pointers":{"a":{"Digest":[3,4]}}}`, true},
		{"oversized value", `{"Digests":{"a":[1,2],"b":[1,2,3]}}`, false},
		{"truncated value", `{"Digests":{"a":[1]}}`, false},
		{"null value", `{"Digests":{"a":null}}`, false},
		{"null element", `{"Digests":{"a":[1,null]}}`, false},
		{"out of range element", `{"Digests":{"a":[1,256]}}`, false},
		{"oversized nested value", `{"Pointers":{"a":{"Digest":[3,4,5]}}}`, false},
		{"array map", `{"Digests":[[1,2]]}`, false},
		{"string map", `{"Digests":"a"}`, false},
	} {
		if got := ExactByteArrays([]byte(c.raw), target); got != c.want {
			t.Errorf("%s: ExactByteArrays(%s) = %v, want %v", c.name, c.raw, got, c.want)
		}
	}
}

func TestPresentFields(t *testing.T) {
	type identity struct {
		Device   uint64
		OwnerUID uint32
	}
	type frame struct {
		Name    string
		Root    identity
		Digest  [2]byte
		Pointer *identity
		List    []identity
		Map     map[string]identity
		Bytes   []byte
		Skipped string `json:"-"`
		hidden  string
	}
	target := reflect.TypeFor[frame]()
	complete := `{"Name":"","Root":{"Device":1,"OwnerUID":0},"Digest":[0,0],"Pointer":{"Device":0,"OwnerUID":0},"List":[],"Map":{},"Bytes":""}`
	for _, c := range []struct {
		name string
		raw  string
		want bool
	}{
		{"every field, zero values explicit", complete, true},
		{"nested elements", `{"Name":"n","Root":{"Device":1,"OwnerUID":5},"Digest":[1,2],"Pointer":{"Device":1,"OwnerUID":5},"List":[{"Device":1,"OwnerUID":0}],"Map":{"a":{"Device":1,"OwnerUID":0}},"Bytes":"AQ=="}`, true},
		{"omitted nested owner", `{"Name":"","Root":{"Device":1},"Digest":[0,0],"Pointer":{"Device":0,"OwnerUID":0},"List":[],"Map":{},"Bytes":""}`, false},
		{"null nested owner", `{"Name":"","Root":{"Device":1,"OwnerUID":null},"Digest":[0,0],"Pointer":{"Device":0,"OwnerUID":0},"List":[],"Map":{},"Bytes":""}`, false},
		{"omitted top-level field", `{"Root":{"Device":1,"OwnerUID":0},"Digest":[0,0],"Pointer":{"Device":0,"OwnerUID":0},"List":[],"Map":{},"Bytes":""}`, false},
		{"null struct", `{"Name":"","Root":null,"Digest":[0,0],"Pointer":{"Device":0,"OwnerUID":0},"List":[],"Map":{},"Bytes":""}`, false},
		{"null pointer", `{"Name":"","Root":{"Device":1,"OwnerUID":0},"Digest":[0,0],"Pointer":null,"List":[],"Map":{},"Bytes":""}`, false},
		{"null array", `{"Name":"","Root":{"Device":1,"OwnerUID":0},"Digest":null,"Pointer":{"Device":0,"OwnerUID":0},"List":[],"Map":{},"Bytes":""}`, false},
		{"null array element", `{"Name":"","Root":{"Device":1,"OwnerUID":0},"Digest":[0,null],"Pointer":{"Device":0,"OwnerUID":0},"List":[],"Map":{},"Bytes":""}`, false},
		{"null slice", `{"Name":"","Root":{"Device":1,"OwnerUID":0},"Digest":[0,0],"Pointer":{"Device":0,"OwnerUID":0},"List":null,"Map":{},"Bytes":""}`, false},
		{"incomplete slice element", `{"Name":"","Root":{"Device":1,"OwnerUID":0},"Digest":[0,0],"Pointer":{"Device":0,"OwnerUID":0},"List":[{"Device":1}],"Map":{},"Bytes":""}`, false},
		{"null map", `{"Name":"","Root":{"Device":1,"OwnerUID":0},"Digest":[0,0],"Pointer":{"Device":0,"OwnerUID":0},"List":[],"Map":null,"Bytes":""}`, false},
		{"null map value", `{"Name":"","Root":{"Device":1,"OwnerUID":0},"Digest":[0,0],"Pointer":{"Device":0,"OwnerUID":0},"List":[],"Map":{"a":null},"Bytes":""}`, false},
		{"null bytes", `{"Name":"","Root":{"Device":1,"OwnerUID":0},"Digest":[0,0],"Pointer":{"Device":0,"OwnerUID":0},"List":[],"Map":{},"Bytes":null}`, false},
		{"null string", `{"Name":null,"Root":{"Device":1,"OwnerUID":0},"Digest":[0,0],"Pointer":{"Device":0,"OwnerUID":0},"List":[],"Map":{},"Bytes":""}`, false},
		{"top-level null", `null`, false},
		{"empty", ``, false},
		{"not an object", `[]`, false},
	} {
		if got := PresentFields([]byte(c.raw), target); got != c.want {
			t.Errorf("%s: PresentFields(%s) = %v, want %v", c.name, c.raw, got, c.want)
		}
	}
	type embedded struct{ identity }
	if !PresentFields([]byte(`{"Device":1,"OwnerUID":0}`), reflect.TypeFor[embedded]()) || PresentFields([]byte(`{"Device":1}`), reflect.TypeFor[embedded]()) {
		t.Fatal("promoted fields of an embedded struct are required at its level")
	}
}

// Level is an exported named scalar; embedded, encoding/json names it Level.
type Level uint32

func TestPresentFieldsFixedArraysAndEmbeddedFields(t *testing.T) {
	type identity struct {
		Device   uint64
		OwnerUID uint32
	}
	type pair struct{ Roots [2]identity }
	pairs := reflect.TypeFor[pair]()
	for _, c := range []struct {
		name string
		raw  string
		want bool
	}{
		{"exact non-byte array", `{"Roots":[{"Device":1,"OwnerUID":0},{"Device":2,"OwnerUID":0}]}`, true},
		{"truncated non-byte array", `{"Roots":[{"Device":1,"OwnerUID":0}]}`, false},
		{"oversized non-byte array", `{"Roots":[{"Device":1,"OwnerUID":0},{"Device":2,"OwnerUID":0},{"Device":3,"OwnerUID":0}]}`, false},
		{"empty non-byte array", `{"Roots":[]}`, false},
	} {
		if got := PresentFields([]byte(c.raw), pairs); got != c.want {
			t.Errorf("%s: PresentFields(%s) = %v, want %v", c.name, c.raw, got, c.want)
		}
	}
	type leveled struct {
		Level
		Name string
	}
	levels := reflect.TypeFor[leveled]()
	for _, c := range []struct {
		name string
		raw  string
		want bool
	}{
		{"explicit zero embedded scalar", `{"Level":0,"Name":""}`, true},
		{"embedded scalar", `{"Level":3,"Name":"n"}`, true},
		{"omitted embedded scalar", `{"Name":""}`, false},
		{"null embedded scalar", `{"Level":null,"Name":""}`, false},
	} {
		if got := PresentFields([]byte(c.raw), levels); got != c.want {
			t.Errorf("%s: PresentFields(%s) = %v, want %v", c.name, c.raw, got, c.want)
		}
	}
	type pointed struct {
		*identity
		Name string
	}
	pointers := reflect.TypeFor[pointed]()
	if !PresentFields([]byte(`{"Device":1,"OwnerUID":0,"Name":""}`), pointers) || PresentFields([]byte(`{"Device":1,"Name":""}`), pointers) {
		t.Fatal("an embedded struct pointer is flattened: its fields are required at its level")
	}
	type tagged struct {
		identity `json:"Identity"`
		Name     string
	}
	if PresentFields([]byte(`{"Device":1,"OwnerUID":0,"Name":""}`), reflect.TypeFor[tagged]()) {
		t.Fatal("a tagged embedded struct is not flattened")
	}
}

type decodeValue struct {
	Name   string
	Digest [2]byte
}

func TestDecodeIsStrictAndCanonical(t *testing.T) {
	var value decodeValue
	if !Decode([]byte(`{"Name":"a","Digest":[1,2]}`), &value) || value.Name != "a" || value.Digest != [2]byte{1, 2} {
		t.Fatalf("canonical value refused: %+v", value)
	}
	if !Decode([]byte(`{}`), new(decodeValue)) {
		t.Fatal("an absent field is not judged here")
	}
	for _, raw := range []string{``, `{`, `{"name":"a"}`, `{"Other":1}`, `{"Name":"a","Name":"b"}`, `{} {}`, `[]`, `null`, `{"Digest":[1]}`, `{"Digest":[1,2,3]}`, `{"Digest":[1,256]}`, `{"Digest":[1,null]}`} {
		if Decode([]byte(raw), new(decodeValue)) {
			t.Errorf("Decode(%s) accepted", raw)
		}
	}
}
