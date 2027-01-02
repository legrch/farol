package fields

import (
	"strings"
	"testing"
)

func TestSourceOnlyStrictJSON(t *testing.T) {
	for _, raw := range [][]byte{[]byte(`{"id":1,"id":2}`), []byte(`{"nested":{"x":1,"x":2}}`), []byte(`{} {}`), []byte(`null`), []byte(`[]`), {123, 34, 120, 34, 58, 34, 255, 34, 125}, []byte(strings.Repeat(`{"x":`, 70) + `0` + strings.Repeat("}", 70))} {
		if _, err := Parse(raw); err == nil {
			t.Fatalf("accepted malformed JSON of %d bytes", len(raw))
		}
	}
	if _, err := Parse([]byte(`{"extensions":{"legal":true},"id":1}`)); err != nil {
		t.Fatal(err)
	}
}

func TestFieldAccessorsRejectMissingNullAndWrongTypes(t *testing.T) {
	m, err := Parse([]byte(`{"s":"a","n":null,"b":true,"o":{"k":"v"},"a":[1,2],"x":5}`))
	if err != nil {
		t.Fatal(err)
	}
	if v, ok := Text(m, "s"); !ok || v != "a" {
		t.Fatal("string field")
	}
	for _, key := range []string{"n", "missing", "x"} {
		if _, ok := Text(m, key); ok {
			t.Fatalf("str accepted %s", key)
		}
	}
	if v, ok := Bool(m, "b"); !ok || !v {
		t.Fatal("bool field")
	}
	if _, ok := Bool(m, "s"); ok {
		t.Fatal("boolean accepted a string")
	}
	if _, ok := Bool(m, "n"); ok {
		t.Fatal("boolean accepted null")
	}
	if o, ok := Object(m, "o"); !ok || !Equals(o, "k", "v") {
		t.Fatal("object field")
	}
	if _, ok := Object(m, "s"); ok {
		t.Fatal("object accepted a string")
	}
	if a, ok := Array(m, "a", 2); !ok || len(a) != 2 {
		t.Fatal("array field")
	}
	if _, ok := Array(m, "a", 1); ok {
		t.Fatal("array ignored its limit")
	}
	if _, ok := Array(m, "n", 9); ok {
		t.Fatal("array accepted null")
	}
	if Equals(m, "s", "b") || !Equals(m, "s", "a") {
		t.Fatal("equals")
	}
}

func TestNextCursorStates(t *testing.T) {
	for _, tc := range []struct {
		raw    string
		cursor string
		last   bool
		usable bool
	}{
		{`{}`, "", false, false},
		{`{"nextCursor":null}`, "", true, true},
		{`{"nextCursor":"abc"}`, "abc", false, true},
		{`{"nextCursor":"a b"}`, "a b", false, false},
		{`{"nextCursor":7}`, "", false, false},
	} {
		m, err := Parse([]byte(tc.raw))
		if err != nil {
			t.Fatal(err)
		}
		cursor, last, usable := Next(m)
		if cursor != tc.cursor || last != tc.last || usable != tc.usable {
			t.Fatalf("%s: %q %v %v", tc.raw, cursor, last, usable)
		}
	}
}
