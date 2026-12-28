// Package codec reads JSON as JavaScript's JSON.parse reads it and spells a
// string as JSON.stringify spells it, for bytes that an older TypeScript version
// reads, writes and digests. To spell, encoding/json differs: it escapes U+2028
// and U+2029, by default <, > and &, and it replaces half of a surrogate pair.
package codec

import "unicode/utf8"

const digits = "0123456789abcdef"

// Quote appends text in quotes to out. A quote, a backslash and a control
// character are escaped and nothing else is. A byte that is not UTF-8 is
// written as U+FFFD.
func Quote(out []byte, text string) []byte {
	out = append(out, '"')
	for _, r := range text {
		if r < utf8.RuneSelf {
			out = ascii(out, byte(r))
		} else {
			out = utf8.AppendRune(out, r)
		}
	}
	return append(out, '"')
}

// QuoteUTF16 is Quote for text that stands for a JavaScript string, which may
// hold half of a surrogate pair, kept in the three bytes UTF-8 would give it.
// That half is written as its escape. Every other byte that is not UTF-8 is
// written as it is, so a caller takes such text only where it has judged it.
func QuoteUTF16(out []byte, text string) []byte {
	out = append(out, '"')
	for i := 0; i < len(text); i++ {
		switch c := text[i]; {
		case c < utf8.RuneSelf:
			out = ascii(out, c)
		case c == 0xED && i+2 < len(text) && text[i+1] >= 0xA0 && text[i+1] <= 0xBF && text[i+2]&0xC0 == 0x80:
			unit := 0xD000 | int(text[i+1]&0x3F)<<6 | int(text[i+2]&0x3F)
			out = append(out, '\\', 'u', 'd', digits[unit>>8&15], digits[unit>>4&15], digits[unit&15])
			i += 2
		default:
			out = append(out, c)
		}
	}
	return append(out, '"')
}

// ascii appends one ASCII character as it stands inside the quotes.
func ascii(out []byte, c byte) []byte {
	switch c {
	case '"', '\\':
		return append(out, '\\', c)
	case '\b':
		return append(out, '\\', 'b')
	case '\t':
		return append(out, '\\', 't')
	case '\n':
		return append(out, '\\', 'n')
	case '\f':
		return append(out, '\\', 'f')
	case '\r':
		return append(out, '\\', 'r')
	}
	if c < 0x20 {
		return append(out, '\\', 'u', '0', '0', digits[c>>4], digits[c&15])
	}
	return append(out, c)
}
