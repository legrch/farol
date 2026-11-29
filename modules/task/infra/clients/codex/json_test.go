package codex

import (
	"strings"
	"testing"
)

func TestSourceOnlyStrictJSON(t *testing.T) {
	for _, raw := range [][]byte{[]byte(`{"id":1,"id":2}`), []byte(`{"nested":{"x":1,"x":2}}`), []byte(`{} {}`), []byte(`null`), []byte(`[]`), {123, 34, 120, 34, 58, 34, 255, 34, 125}, []byte(strings.Repeat(`{"x":`, 70) + `0` + strings.Repeat("}", 70))} {
		if _, err := parse(raw); err == nil {
			t.Fatalf("accepted malformed JSON of %d bytes", len(raw))
		}
	}
	if _, err := parse([]byte(`{"extensions":{"legal":true},"id":1}`)); err != nil {
		t.Fatal(err)
	}
}

func TestFieldAccessorsRejectMissingNullAndWrongTypes(t *testing.T) {
	m, err := parse([]byte(`{"s":"a","n":null,"b":true,"o":{"k":"v"},"a":[1,2],"x":5}`))
	if err != nil {
		t.Fatal(err)
	}
	if v, ok := str(m, "s"); !ok || v != "a" {
		t.Fatal("string field")
	}
	for _, key := range []string{"n", "missing", "x"} {
		if _, ok := str(m, key); ok {
			t.Fatalf("str accepted %s", key)
		}
	}
	if v, ok := boolean(m, "b"); !ok || !v {
		t.Fatal("bool field")
	}
	if _, ok := boolean(m, "s"); ok {
		t.Fatal("boolean accepted a string")
	}
	if _, ok := boolean(m, "n"); ok {
		t.Fatal("boolean accepted null")
	}
	if o, ok := object(m, "o"); !ok || !equals(o, "k", "v") {
		t.Fatal("object field")
	}
	if _, ok := object(m, "s"); ok {
		t.Fatal("object accepted a string")
	}
	if a, ok := array(m, "a", 2); !ok || len(a) != 2 {
		t.Fatal("array field")
	}
	if _, ok := array(m, "a", 1); ok {
		t.Fatal("array ignored its limit")
	}
	if _, ok := array(m, "n", 9); ok {
		t.Fatal("array accepted null")
	}
	if equals(m, "s", "b") || !equals(m, "s", "a") {
		t.Fatal("equals")
	}
}

func TestNextCursorStates(t *testing.T) {
	for _, tc := range []struct {
		raw          string
		cursor       string
		last, usable bool
	}{
		{`{}`, "", false, false},
		{`{"nextCursor":null}`, "", true, true},
		{`{"nextCursor":"abc"}`, "abc", false, true},
		{`{"nextCursor":"a b"}`, "a b", false, false},
		{`{"nextCursor":7}`, "", false, false},
	} {
		m, err := parse([]byte(tc.raw))
		if err != nil {
			t.Fatal(err)
		}
		cursor, last, usable := next(m)
		if cursor != tc.cursor || last != tc.last || usable != tc.usable {
			t.Fatalf("%s: %q %v %v", tc.raw, cursor, last, usable)
		}
	}
}
