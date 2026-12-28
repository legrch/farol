package uuid

import (
	"regexp"
	"strings"
	"testing"
)

const valid = "0123abcd-ef45-4678-9abc-def012345678"

func TestV4(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want bool
	}{
		{"valid", valid, true},
		{"variant 8", "00000000-0000-4000-8000-000000000000", true},
		{"variant b", "ffffffff-ffff-4fff-bfff-ffffffffffff", true},
		{"variant 7", "00000000-0000-4000-7000-000000000000", false},
		{"variant c", "00000000-0000-4000-c000-000000000000", false},
		{"version 1", "00000000-0000-1000-8000-000000000000", false},
		{"version 5", "00000000-0000-5000-8000-000000000000", false},
		{"nil", "00000000-0000-0000-0000-000000000000", false},
		{"uppercase", strings.ToUpper(valid), false},
		{"empty", "", false},
		{"one short", valid[:35], false},
		{"one long", valid + "0", false},
		{"no hyphens", strings.ReplaceAll(valid, "-", ""), false},
		{"hyphen moved", "0123abc-def45-4678-9abc-def012345678", false},
		{"past f", "g" + valid[1:], false},
		{"trailing newline", valid[:35] + "\n", false},
		{"multibyte at 36 bytes", valid[:34] + "é", false},
		{"urn", "urn:uuid:" + valid, false},
		{"braces", "{" + valid + "}", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := V4(c.in); got != c.want {
				t.Fatalf("V4(%q) = %v, want %v", c.in, got, c.want)
			}
		})
	}
}

// The expression the private copies carried decides every one-byte change, cut
// and insertion of valid samples.
func TestV4MatchesRetiredExpression(t *testing.T) {
	retired := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	check := func(s string) {
		if got, want := V4(s), retired.MatchString(s); got != want {
			t.Fatalf("V4(%q) = %v, retired = %v", s, got, want)
		}
	}
	for _, sample := range []string{valid, "ffffffff-ffff-4fff-bfff-ffffffffffff", "00000000-0000-4000-8000-000000000000"} {
		for i := 0; i <= len(sample); i++ {
			check(sample[:i])
			check(sample[i:])
			for b := range 256 {
				changed := string([]byte{byte(b)})
				check(sample[:i] + changed + sample[i:])
				if i < len(sample) {
					check(sample[:i] + changed + sample[i+1:])
				}
			}
		}
	}
}
