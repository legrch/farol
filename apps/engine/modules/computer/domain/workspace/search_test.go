package workspace

import (
	"strings"
	"testing"
)

func TestSearchScope(t *testing.T) {
	for path, want := range map[string]bool{
		".":         false,
		"dir":       true,
		"dir/item":  true,
		"dir2/item": false,
	} {
		if ValidMatch("dir", path, 1, "") != want {
			t.Error(path)
		}
	}
}

func TestPatternUnits(t *testing.T) {
	if ValidPattern("x", PatternLimit(99)) {
		t.Fatal("unknown unit")
	}
	for _, unit := range []PatternLimit{Bytes, UTF16Units} {
		if !ValidPattern(strings.Repeat("x", 4096), unit) || ValidPattern(strings.Repeat("x", 4097), unit) {
			t.Fatal(unit)
		}
	}
}

func TestMatchBoundaries(t *testing.T) {
	for _, tc := range []struct {
		line  uint64
		text  string
		valid bool
	}{
		{0, "", false},
		{1<<53 - 1, strings.Repeat("x", 500), true},
		{1 << 53, "", false},
		{1, strings.Repeat("x", 501), false},
		{1, "\t", true},
		{1, "\x7f", false},
		{1, "\xff", false},
	} {
		if ValidMatch(".", "a", tc.line, tc.text) != tc.valid {
			t.Error(tc)
		}
	}
}
