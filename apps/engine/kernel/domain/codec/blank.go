package codec

import "unicode"

// Blank reports white space as String.prototype.trim of JavaScript sees it. Go
// counts U+0085 among the spaces and not U+FEFF.
func Blank(r rune) bool {
	return r == '\ufeff' || r != '\u0085' && unicode.IsSpace(r)
}
