package registry

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// The file is read and written by JavaScript, and encoding/json differs from it
// where it matters: it matches struct keys without their case and drops unknown
// ones, escapes characters JSON.stringify leaves raw, and replaces a lone
// surrogate. So the standard library only judges the grammar here. A lone
// surrogate is held in the domain's three-byte form.

// number is a JSON number as it is spelled.
type number string

// parse reads a document as Node and JSON.parse do: bytes that are not UTF-8
// become U+FFFD, and the last of two equal keys wins. Its values are
// map[string]any, []any, string, number, bool and nil.
func parse(data []byte) (any, bool) {
	data = text(data)
	if !json.Valid(data) {
		return nil, false
	}
	p := parser{data: data}
	return p.value(), true
}

// text decodes UTF-8 as the Encoding standard does: one replacement for each
// longest start of a sequence that does not finish, where Go counts each byte.
func text(data []byte) []byte {
	if utf8.Valid(data) {
		return data
	}
	out := make([]byte, 0, len(data))
	for i := 0; i < len(data); {
		if r, size := utf8.DecodeRune(data[i:]); r != utf8.RuneError || size > 1 {
			out = append(out, data[i:i+size]...)
			i += size
			continue
		}
		out = utf8.AppendRune(out, utf8.RuneError)
		i += unfinished(data[i:])
	}
	return out
}

// unfinished counts the bytes of s that could have begun one character.
func unfinished(s []byte) int {
	lead := s[0]
	length, low, high := 0, byte(0x80), byte(0xBF)
	switch {
	case lead >= 0xC2 && lead <= 0xDF:
		length = 2
	case lead >= 0xE0 && lead <= 0xEF:
		length = 3
		if lead == 0xE0 {
			low = 0xA0
		}
		if lead == 0xED {
			high = 0x9F
		}
	case lead >= 0xF0 && lead <= 0xF4:
		length = 4
		if lead == 0xF0 {
			low = 0x90
		}
		if lead == 0xF4 {
			high = 0x8F
		}
	}
	n := 1
	for n < length && n < len(s) && s[n] >= low && s[n] <= high {
		n, low, high = n+1, 0x80, 0xBF
	}
	return n
}

// parser walks a document that json.Valid accepted, so it meets no fault.
type parser struct {
	data []byte
	at   int
}

// next skips blanks and separators and returns the byte that follows.
func (p *parser) next() byte {
	for strings.IndexByte(" \t\r\n,:", p.data[p.at]) >= 0 {
		p.at++
	}
	return p.data[p.at]
}

func (p *parser) value() any {
	switch p.next() {
	case '{':
		p.at++
		members := map[string]any{}
		for p.next() != '}' {
			key := p.string()
			members[key] = p.value()
		}
		p.at++
		return members
	case '[':
		p.at++
		list := []any{}
		for p.next() != ']' {
			list = append(list, p.value())
		}
		p.at++
		return list
	case '"':
		return p.string()
	case 't':
		p.at += len("true")
		return true
	case 'f':
		p.at += len("false")
		return false
	case 'n':
		p.at += len("null")
		return nil
	}
	start := p.at
	for p.at < len(p.data) && strings.IndexByte("+-.eE0123456789", p.data[p.at]) >= 0 {
		p.at++
	}
	return number(p.data[start:p.at])
}

func (p *parser) string() string {
	var out []byte
	for p.at++; p.data[p.at] != '"'; p.at++ {
		if p.data[p.at] != '\\' {
			out = append(out, p.data[p.at])
			continue
		}
		p.at++
		switch escaped := p.data[p.at]; escaped {
		case 'b':
			out = append(out, '\b')
		case 'f':
			out = append(out, '\f')
		case 'n':
			out = append(out, '\n')
		case 'r':
			out = append(out, '\r')
		case 't':
			out = append(out, '\t')
		case 'u':
			out = p.unit(out)
		default:
			out = append(out, escaped)
		}
	}
	p.at++
	return string(out)
}

// unit appends the character of a \u escape, joining the two halves of a pair.
// It starts at the u and ends on the last digit.
func (p *parser) unit(out []byte) []byte {
	unit := p.hex(p.at + 1)
	p.at += 4
	if !utf16.IsSurrogate(unit) {
		return utf8.AppendRune(out, unit)
	}
	// The closing quote is at least one byte away, so both reads are in range.
	if p.data[p.at+1] == '\\' && p.data[p.at+2] == 'u' {
		if pair := utf16.DecodeRune(unit, p.hex(p.at+3)); pair != utf8.RuneError {
			p.at += 6
			return utf8.AppendRune(out, pair)
		}
	}
	return append(out, byte(0xE0|unit>>12), byte(0x80|unit>>6&0x3F), byte(0x80|unit&0x3F))
}

func (p *parser) hex(at int) rune {
	unit, _ := strconv.ParseUint(string(p.data[at:at+4]), 16, 16)
	return rune(unit)
}

// field and fields are an object to write, in the order of its keys.
type field struct {
	key   string
	value any
}

type fields []field

// write appends a value as JSON.stringify(value, null, 2) spells it.
func write(out []byte, value any, indent string) []byte {
	deeper := indent + "  "
	switch v := value.(type) {
	case fields:
		out = append(out, '{')
		for i, member := range v {
			if i > 0 {
				out = append(out, ',')
			}
			out = append(append(out, '\n'), deeper...)
			out = append(quote(out, member.key), ": "...)
			out = write(out, member.value, deeper)
		}
		return append(append(append(out, '\n'), indent...), '}')
	case []any:
		if len(v) == 0 {
			return append(out, "[]"...)
		}
		out = append(out, '[')
		for i, element := range v {
			if i > 0 {
				out = append(out, ',')
			}
			out = write(append(append(out, '\n'), deeper...), element, deeper)
		}
		return append(append(append(out, '\n'), indent...), ']')
	case string:
		return quote(out, v)
	case uint64:
		return strconv.AppendUint(out, v, 10)
	case bool:
		return strconv.AppendBool(out, v)
	}
	return append(out, "null"...)
}

// quote escapes a quote, a backslash, a control character and a lone surrogate,
// and nothing else.
func quote(out []byte, s string) []byte {
	out = append(out, '"')
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '"' || c == '\\':
			out = append(out, '\\', c)
		case c == '\b':
			out = append(out, `\b`...)
		case c == '\f':
			out = append(out, `\f`...)
		case c == '\n':
			out = append(out, `\n`...)
		case c == '\r':
			out = append(out, `\r`...)
		case c == '\t':
			out = append(out, `\t`...)
		case c < 0x20:
			out = fmt.Appendf(out, `\u%04x`, c)
		// In a string the domain accepted, 0xED before 0xA0 or more begins a
		// surrogate and nothing else.
		case c == 0xED && i+2 < len(s) && s[i+1] >= 0xA0:
			out = fmt.Appendf(out, `\u%04x`, 0xD000|int(s[i+1]&0x3F)<<6|int(s[i+2]&0x3F))
			i += 2
		default:
			out = append(out, c)
		}
	}
	return append(out, '"')
}
