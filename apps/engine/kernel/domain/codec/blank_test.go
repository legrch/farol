package codec

import (
	"strings"
	"testing"
)

func TestBlank(t *testing.T) {
	cases := []struct {
		name string
		in   rune
		want bool
	}{
		{"space", ' ', true},
		{"tab", '\t', true},
		{"line feed", '\n', true},
		{"vertical tab", '\v', true},
		{"form feed", '\f', true},
		{"carriage return", '\r', true},
		{"no-break space", 0x00A0, true},
		{"ogham space", 0x1680, true},
		{"en quad", 0x2000, true},
		{"hair space", 0x200A, true},
		{"line separator", 0x2028, true},
		{"paragraph separator", 0x2029, true},
		{"narrow no-break space", 0x202F, true},
		{"mathematical space", 0x205F, true},
		{"ideographic space", 0x3000, true},
		{"byte order mark", 0xFEFF, true},
		{"next line", 0x0085, false},
		{"zero width space", 0x200B, false},
		{"mongolian vowel separator", 0x180E, false},
		{"null", 0, false},
		{"information separator", 0x001C, false},
		{"letter", 'a', false},
		{"replacement", 0xFFFD, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Blank(c.in); got != c.want {
				t.Fatalf("Blank(%U) = %v, want %v", c.in, got, c.want)
			}
		})
	}
}

// A byte that is no UTF-8 reads as U+FFFD, which is no white space: it and what
// stands before it stay.
func TestBlankTrimsNoBadByte(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"replacement", " \ufffd ", "\ufffd"},
		{"lone byte", " \xff ", "\xff"},
		{"lone continuation", "\u00a0\x80\ufeff", "\x80"},
		{"cut sequence", "\t\xc2 ", "\xc2"},
		{"surrogate form", " \xed\xa0\xbd ", "\xed\xa0\xbd"},
		{"inside", "\ufeffa \xff b\u2028", "a \xff b"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := strings.TrimFunc(c.in, Blank); got != c.want {
				t.Fatalf("TrimFunc(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}
