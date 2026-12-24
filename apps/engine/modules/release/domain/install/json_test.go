package install

import (
	"strings"
	"testing"
)

func TestHexString(t *testing.T) {
	for _, tc := range []struct {
		value string
		width int
		want  bool
	}{
		{strings.Repeat("0123456789abcdef", 2), 32, true},
		{strings.Repeat("a", 31), 32, false},
		{strings.Repeat("A", 32), 32, false},
		{strings.Repeat("g", 32), 32, false},
		{"", 0, true},
	} {
		if got := HexString(tc.value, tc.width); got != tc.want {
			t.Fatalf("HexString(%q, %d) = %t", tc.value, tc.width, got)
		}
	}
}

func TestObjectKeysAndTypes(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want bool
	}{
		{`{"a":"x","b":true}`, true},
		{`{"a":"x"}`, true},
		{`{"b":true}`, false},
		{`{"a":"x","c":1}`, false},
		{`null`, false},
		{`[]`, false},
	} {
		if _, ok := object([]byte(tc.raw), []string{"a"}, []string{"b"}); ok != tc.want {
			t.Fatalf("object(%s) = %t", tc.raw, ok)
		}
	}
	fields, _ := object([]byte(`{"s":"x","n":1,"t":true,"q":"true"}`), []string{"s", "n", "t", "q"}, nil)
	if v, ok := text(fields, "s"); !ok || v != "x" {
		t.Fatal("string refused")
	}
	if _, ok := text(fields, "n"); ok {
		t.Fatal("number read as a string")
	}
	if v, ok := boolean(fields, "t"); !ok || !v {
		t.Fatal("boolean refused")
	}
	if _, ok := boolean(fields, "q"); ok {
		t.Fatal("string read as a boolean")
	}
	if _, ok := text(fields, "missing"); ok {
		t.Fatal("missing key read")
	}
}
