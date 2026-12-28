package server

import (
	"bytes"
	"encoding/json"
	"math"
	"strconv"
	"unicode/utf16"
	"unicode/utf8"
)

// A client compares and shows the bytes it is sent, so they are spelled as
// JSON.stringify spells them. encoding/json differs in the escapes it chooses
// and loses a surrogate without its pair, which JavaScript keeps.

// object is a JSON object by its member names; the last of equal names stands.
type object map[string]json.RawMessage

// members reads an object, false for any other value.
func members(raw json.RawMessage) (object, bool) {
	var read object
	if len(raw) == 0 || raw[0] != '{' || json.Unmarshal(raw, &read) != nil {
		return nil, false
	}
	return read, true
}

// text reads a string, false for any other value. A surrogate without its pair
// stays in it as its three bytes.
func text(raw json.RawMessage) (string, bool) {
	if len(raw) < 2 || raw[0] != '"' {
		return "", false
	}
	raw = raw[1 : len(raw)-1]
	out := make([]byte, 0, len(raw))
	unit := func(at int) rune {
		if at+6 > len(raw) || raw[at] != '\\' || raw[at+1] != 'u' {
			return -1
		}
		value, _ := strconv.ParseUint(string(raw[at+2:at+6]), 16, 16)
		return rune(value)
	}
	for at := 0; at < len(raw); at++ {
		if raw[at] != '\\' {
			out = append(out, raw[at])
			continue
		}
		if raw[at+1] != 'u' {
			at++
			out = append(out, unescaped(raw[at]))
			continue
		}
		first := unit(at)
		at += 5
		if !utf16.IsSurrogate(first) {
			out = utf8.AppendRune(out, first)
			continue
		}
		if pair := utf16.DecodeRune(first, unit(at+1)); pair != utf8.RuneError {
			at += 6
			out = utf8.AppendRune(out, pair)
			continue
		}
		out = append(out, 0xe0|byte(first>>12), 0x80|byte(first>>6)&0x3f, 0x80|byte(first)&0x3f)
	}
	return string(out), true
}

func unescaped(letter byte) byte {
	if at := bytes.IndexByte([]byte("bfnrt"), letter); at >= 0 {
		return "\b\f\n\r\t"[at]
	}
	return letter
}

// quote appends a string that text read, or any other.
func quote(out []byte, value string) []byte {
	const digits = "0123456789abcdef"
	out = append(out, '"')
	for at := 0; at < len(value); {
		letter := value[at]
		if short := bytes.IndexByte([]byte("\"\\\b\f\n\r\t"), letter); short >= 0 {
			out = append(out, '\\', `"\bfnrt`[short])
			at++
			continue
		}
		if letter < ' ' {
			out = append(out, '\\', 'u', '0', '0', digits[letter>>4], digits[letter&15])
			at++
			continue
		}
		_, size := utf8.DecodeRuneInString(value[at:])
		if size == 1 && letter >= utf8.RuneSelf {
			if letter == 0xed && at+3 <= len(value) && value[at+1] >= 0xa0 {
				second, third := value[at+1], value[at+2]
				out = append(out, '\\', 'u', 'd', digits[second>>2&15], digits[second&3<<2|third>>4&3], digits[third&15])
				at += 3
				continue
			}
			out = append(out, "\ufffd"...)
			at++
			continue
		}
		out = append(out, value[at:at+size]...)
		at += size
	}
	return append(out, '"')
}

// integer spells a number that JavaScript holds as a safe integer, false for
// any other value.
func integer(raw json.RawMessage) (string, bool) {
	if len(raw) == 0 || raw[0] != '-' && (raw[0] < '0' || raw[0] > '9') {
		return "", false
	}
	// A number out of range reads as an infinity, which is no integer.
	value, _ := strconv.ParseFloat(string(raw), 64)
	if value != math.Trunc(value) || math.Abs(value) > 1<<53-1 {
		return "", false
	}
	return strconv.FormatInt(int64(value), 10), true
}

// identity spells a request ID, a string or a safe integer. Equal IDs have
// equal spellings.
func identity(raw json.RawMessage) (string, bool) {
	if value, ok := text(raw); ok {
		return string(quote(nil, value)), true
	}
	return integer(raw)
}
