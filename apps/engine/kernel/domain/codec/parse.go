package codec

// A reader of JavaScript JSON. encoding/json differs from JSON.parse: it
// matches struct keys without their case, counts each byte of a broken sequence
// and replaces a lone surrogate. So it only judges the grammar here. A lone
// surrogate is held in its three-byte form.

import (
	"encoding/json"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// Object is a JSON object in the order JavaScript enumerates its keys. Parse
// yields nil, bool, float64, string, []any and Object.
type Object []Member

// Member is one member of an Object.
type Member struct {
	Name  string
	Value any
}

// Parse reads a UTF-8 file as Node and JSON.parse do: bytes that are not UTF-8
// become U+FFFD, the last of two equal keys wins at the place of the first, and
// keys that are array indexes come first in numeric order.
func Parse(data []byte) (any, bool) {
	data = decode(data)
	if !json.Valid(data) {
		return nil, false
	}
	p := reader{data: data}
	return p.value(), true
}

// decode reads UTF-8 as the Encoding standard does: one replacement for each
// longest start of a sequence that does not finish, where Go counts each byte.
func decode(data []byte) []byte {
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

// reader walks a document that json.Valid accepted, so it meets no fault.
type reader struct {
	data []byte
	at   int
}

// next skips blanks and separators and returns the byte that follows.
func (p *reader) next() byte {
	for strings.IndexByte(" \t\r\n,:", p.data[p.at]) >= 0 {
		p.at++
	}
	return p.data[p.at]
}

func (p *reader) value() any {
	switch p.next() {
	case '{':
		p.at++
		members, at := Object{}, map[string]int{}
		for p.next() != '}' {
			name := p.string()
			value := p.value()
			if i, seen := at[name]; seen {
				members[i].Value = value
				continue
			}
			at[name] = len(members)
			members = append(members, Member{name, value})
		}
		p.at++
		return indexesFirst(members)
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
	// Out of range is infinity or zero here, as it is in JavaScript.
	n, _ := strconv.ParseFloat(string(p.data[start:p.at]), 64)
	return n
}

func (p *reader) string() string {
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
func (p *reader) unit(out []byte) []byte {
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
	return AppendSurrogate(out, unit)
}

// AppendSurrogate appends half of a surrogate pair in the three bytes UTF-8
// would give it, which is how QuoteUTF16 reads it.
func AppendSurrogate(out []byte, unit rune) []byte {
	return append(out, byte(0xE0|unit>>12), byte(0x80|unit>>6&0x3F), byte(0x80|unit&0x3F))
}

func (p *reader) hex(at int) rune {
	unit, _ := strconv.ParseUint(string(p.data[at:at+4]), 16, 16)
	return rune(unit)
}

// Index reports the number a key stands for when JavaScript treats it as an
// array index.
func Index(name string) (uint64, bool) {
	n, err := strconv.ParseUint(name, 10, 32)
	return n, err == nil && n < math.MaxUint32 && strconv.FormatUint(n, 10) == name
}

func indexesFirst(members Object) Object {
	slices.SortStableFunc(members, func(a, b Member) int {
		x, first := Index(a.Name)
		y, second := Index(b.Name)
		switch {
		case first && second:
			return int(int64(x) - int64(y))
		case first:
			return -1
		case second:
			return 1
		}
		return 0
	})
	return members
}
