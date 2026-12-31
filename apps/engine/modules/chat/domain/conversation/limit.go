package conversation

import (
	"strings"
	"unicode/utf8"
)

// The text rules of the stored file, which a JavaScript reader shares. Lengths
// are Unicode code points. A lone surrogate is a legal character there (older
// labels were cut by UTF-16 units), and a Go string holds it in its three-byte
// generalized UTF-8 form, which the standard library reads as three bad bytes.

// maxInteger is the largest integer every reader of the stored file reads
// exactly.
const maxInteger = 1<<53 - 1

// surrogate reports whether s starts with that form. high is true for the first
// half of a pair.
func surrogate(s string) (found, high bool) {
	if len(s) < 3 || s[0] != 0xED || s[1] < 0xA0 || s[1] > 0xBF || s[2] < 0x80 || s[2] > 0xBF {
		return false, false
	}
	return true, s[1] < 0xB0
}

// length counts code points, and reports false for bytes that stand for no
// JavaScript string: any other bad UTF-8, and a pair written as two surrogates,
// which is one character and has its own four-byte form.
func length(s string) (int, bool) {
	count, afterHigh := 0, false
	for i := 0; i < len(s); count++ {
		if found, high := surrogate(s[i:]); found {
			if afterHigh && !high {
				return 0, false
			}
			afterHigh = high
			i += 3
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			return 0, false
		}
		afterHigh = false
		i += size
	}
	return count, true
}

func bounded(s string, limit int) bool {
	count, ok := length(s)
	return ok && count >= 1 && count <= limit
}

// space is what JavaScript's trim removes. It differs from unicode.IsSpace in
// U+0085, which stays, and U+FEFF, which goes.
func space(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0x00A0, 0x1680, 0x2028, 0x2029, 0x202F, 0x205F, 0x3000, 0xFEFF:
		return true
	}
	return r >= 0x2000 && r <= 0x200A
}

func trim(s string) string {
	return strings.TrimFunc(s, space)
}
