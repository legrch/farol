package codex

import (
	"strings"
	"testing"
)

func TestIdentifier(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want bool
	}{
		{"every class", "proj_1-A", true},
		{"ends of the ranges", "azAZ09", true},
		{"longest", strings.Repeat("a", 120), true},
		{"empty", "", false},
		{"one too long", strings.Repeat("a", 121), false},
		{"dot", "a.b", false},
		{"slash", "a/b", false},
		{"colon", "a:b", false},
		{"space", "a b", false},
		{"newline", "a\n", false},
		{"nul", "a\x00", false},
		{"letter past ASCII", "é", false},
		{"invalid UTF-8", "a\xff", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Identifier(c.in); got != c.want {
				t.Fatalf("Identifier(%q) = %v, want %v", c.in, got, c.want)
			}
		})
	}
}
