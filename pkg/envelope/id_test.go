package envelope

import (
	"regexp"
	"strings"
	"testing"
)

func TestValidIDBounds(t *testing.T) {
	for name, tc := range map[string]struct {
		id string
		ok bool
	}{
		"simple":              {"owner-1", true},
		"separators":          {"a._:/-b", true},
		"120 bytes":           {strings.Repeat("a", 120), true},
		"121 bytes":           {strings.Repeat("a", 121), false},
		"empty":               {"", false},
		"leading separator":   {"-a", false},
		"space":               {"a b", false},
		"newline":             {"a\n", false},
		"nul":                 {"a\x00", false},
		"quote":               {`a"b`, false},
		"non-ascii":           {"é", false},
		"over the wire limit": {strings.Repeat("a", 129), false},
	} {
		t.Run(name, func(t *testing.T) {
			if got := ValidID(tc.id); got != tc.ok {
				t.Fatalf("ValidID(%q) = %v, want %v", tc.id, got, tc.ok)
			}
		})
	}
}

func TestNewIDIsRandomHex(t *testing.T) {
	hex32 := regexp.MustCompile(`^[0-9a-f]{32}$`)
	seen := map[string]bool{}
	for range 8 {
		id, err := NewID()
		if err != nil || !hex32.MatchString(id) || !ValidID(id) {
			t.Fatalf("NewID() = %q, %v", id, err)
		}
		if seen[id] {
			t.Fatal("NewID repeated an identifier")
		}
		seen[id] = true
	}
}
