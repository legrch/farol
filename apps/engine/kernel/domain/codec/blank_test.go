package codec

import "testing"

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
