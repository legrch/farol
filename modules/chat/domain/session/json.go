package session

// The context records are JavaScript JSON: their budgets, digests and bytes are
// those of JSON.parse and JSON.stringify, and their text bounds count as
// JavaScript counts. encoding/json differs in each, so here it only judges the
// grammar. A lone surrogate is held in its three-byte form.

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
	return surrogate(out, unit)
}

func surrogate(out []byte, unit rune) []byte {
	return append(out, byte(0xE0|unit>>12), byte(0x80|unit>>6&0x3F), byte(0x80|unit&0x3F))
}

func (p *reader) hex(at int) rune {
	unit, _ := strconv.ParseUint(string(p.data[at:at+4]), 16, 16)
	return rune(unit)
}

// index reports the number a key stands for when JavaScript treats it as an
// array index.
func index(name string) (uint64, bool) {
	n, err := strconv.ParseUint(name, 10, 32)
	return n, err == nil && n < math.MaxUint32 && strconv.FormatUint(n, 10) == name
}

func indexesFirst(members Object) Object {
	slices.SortStableFunc(members, func(a, b Member) int {
		x, first := index(a.Name)
		y, second := index(b.Name)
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

// Encode spells a value as JSON.stringify(value) does. It writes what Parse
// yields; anything else must be refused with Representable first, since Encode
// spells it as null or as text that reads back differently.
func Encode(value any) []byte { return appendValue(nil, value) }

func appendValue(out []byte, value any) []byte {
	switch v := value.(type) {
	case Object:
		out = append(out, '{')
		for i, member := range v {
			if i > 0 {
				out = append(out, ',')
			}
			out = appendValue(append(appendString(out, member.Name), ':'), member.Value)
		}
		return append(out, '}')
	case []any:
		out = append(out, '[')
		for i, element := range v {
			if i > 0 {
				out = append(out, ',')
			}
			out = appendValue(out, element)
		}
		return append(out, ']')
	case string:
		return appendString(out, v)
	case float64:
		return appendNumber(out, v)
	case bool:
		return strconv.AppendBool(out, v)
	}
	return append(out, "null"...)
}

// Copy is a representable value that shares no list or object with value.
func Copy(value any) any {
	switch v := value.(type) {
	case []any:
		out := make([]any, len(v))
		for i, element := range v {
			out[i] = Copy(element)
		}
		return out
	case Object:
		out := make(Object, len(v))
		for i, member := range v {
			out[i] = Member{member.Name, Copy(member.Value)}
		}
		return out
	}
	return value
}

// nesting is how deep encoding/json reads.
const nesting = 10000

// Representable reports whether value is the ordered JSON representation that
// Parse yields, at every depth and nested no deeper than it is read, so that
// Encode neither loses nor changes any of it. It ends on a cycle too.
func Representable(value any) bool { return representable(value, 0) }

func representable(value any, depth int) bool {
	switch v := value.(type) {
	case nil, bool:
		return true
	case float64:
		return !math.IsNaN(v) && !math.IsInf(v, 0)
	case string:
		return text(v)
	case []any:
		if depth == nesting {
			return false
		}
		for _, element := range v {
			if !representable(element, depth+1) {
				return false
			}
		}
		return true
	case Object:
		if depth == nesting || !ordered(v) {
			return false
		}
		for _, member := range v {
			if !representable(member.Value, depth+1) {
				return false
			}
		}
		return true
	}
	return false
}

// ordered reports whether the names are text, each held once, and the array
// indexes come first in numeric order.
func ordered(object Object) bool {
	seen := make(map[string]bool, len(object))
	last, others := int64(-1), false
	for _, member := range object {
		if !text(member.Name) || seen[member.Name] {
			return false
		}
		seen[member.Name] = true
		n, indexed := index(member.Name)
		switch {
		case !indexed:
			others = true
		case others || int64(n) < last:
			return false
		default:
			last = int64(n)
		}
	}
	return true
}

// text reports whether s is UTF-8 apart from lone surrogates, each held in its
// three-byte form. Two halves of a pair held apart read back as one character.
func text(s string) bool {
	high := false
	for i := 0; i < len(s); {
		if r, size := utf8.DecodeRuneInString(s[i:]); r != utf8.RuneError || size > 1 {
			i, high = i+size, false
			continue
		}
		if i+2 >= len(s) || s[i] != 0xED || s[i+1] < 0xA0 || s[i+1] > 0xBF || s[i+2]&0xC0 != 0x80 {
			return false
		}
		if low := s[i+1] >= 0xB0; low && high {
			return false
		}
		i, high = i+3, s[i+1] < 0xB0
	}
	return true
}

// appendString escapes a quote, a backslash, a control character and a lone
// surrogate, and nothing else.
func appendString(out []byte, s string) []byte {
	const hex = "0123456789abcdef"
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
			out = append(out, '\\', 'u', '0', '0', hex[c>>4], hex[c&15])
		// In accepted text, 0xED before 0xA0 or more begins a surrogate and
		// nothing else.
		case c == 0xED && i+2 < len(s) && s[i+1] >= 0xA0:
			unit := 0xD000 | int(s[i+1]&0x3F)<<6 | int(s[i+2]&0x3F)
			out = append(out, '\\', 'u', 'd', hex[unit>>8&15], hex[unit>>4&15], hex[unit&15])
			i += 2
		default:
			out = append(out, c)
		}
	}
	return append(out, '"')
}

// appendNumber follows Number::toString: the shortest digits, in exponent form
// only below 1e-6 and from 1e21.
func appendNumber(out []byte, f float64) []byte {
	switch {
	case math.IsNaN(f) || math.IsInf(f, 0):
		return append(out, "null"...)
	case f == 0:
		return append(out, '0')
	case f < 0:
		out, f = append(out, '-'), -f
	}
	mantissa, power, _ := strings.Cut(strconv.FormatFloat(f, 'e', -1, 64), "e")
	digits := strings.Replace(mantissa, ".", "", 1)
	exponent, _ := strconv.Atoi(power)
	point, size := exponent+1, len(digits)
	switch {
	case size <= point && point <= 21:
		return append(append(out, digits...), strings.Repeat("0", point-size)...)
	case 0 < point && point <= 21:
		return append(append(append(out, digits[:point]...), '.'), digits[point:]...)
	case -6 < point && point <= 0:
		return append(append(append(out, "0."...), strings.Repeat("0", -point)...), digits...)
	}
	out = append(out, digits[0])
	if size > 1 {
		out = append(append(out, '.'), digits[1:]...)
	}
	out = append(out, 'e')
	if exponent >= 0 {
		out = append(out, '+')
	}
	return strconv.AppendInt(out, int64(exponent), 10)
}

// units is String.prototype.length.
func units(s string) int {
	n := points(s)
	for i := 0; i < len(s); i++ {
		if s[i] >= 0xF0 {
			n++
		}
	}
	return n
}

// points counts code points, a lone surrogate as one.
func points(s string) int {
	n := 0
	for i := 0; i < len(s); i++ {
		if s[i]&0xC0 != 0x80 {
			n++
		}
	}
	return n
}

// head is s.slice(0, limit): a pair cut in half leaves its high surrogate.
func head(s string, limit int) string {
	used := 0
	for i := 0; i < len(s); {
		width, size := 1, 1
		for i+size < len(s) && s[i+size]&0xC0 == 0x80 {
			size++
		}
		if s[i] >= 0xF0 {
			width = 2
		}
		if used+width > limit {
			if used < limit {
				r, _ := utf8.DecodeRuneInString(s[i:])
				high, _ := utf16.EncodeRune(r)
				return string(surrogate([]byte(s[:i]), high))
			}
			return s[:i]
		}
		used, i = used+width, i+size
	}
	return s
}

// space is the set String.prototype.trim removes.
func space(r rune) bool {
	switch {
	case r >= '\t' && r <= '\r', r >= 0x2000 && r <= 0x200A:
		return true
	case r == ' ', r == 0xA0, r == 0x1680, r == 0x2028, r == 0x2029, r == 0x202F, r == 0x205F, r == 0x3000, r == 0xFEFF:
		return true
	}
	return false
}

func trim(s string) string { return strings.TrimFunc(s, space) }

// The strict record schemas of the context store, as far as both the rules
// here and the record codec read them.

// largest is Number.MAX_SAFE_INTEGER.
const largest = 1<<53 - 1

// Fields returns the members of an object that holds exactly the named keys. A
// name ending in ? may be absent.
func Fields(value any, names ...string) (map[string]any, bool) {
	object, ok := value.(Object)
	if !ok {
		return nil, false
	}
	found := make(map[string]any, len(object))
	for _, member := range object {
		found[member.Name] = member.Value
	}
	known := 0
	for _, name := range names {
		name, optional := strings.CutSuffix(name, "?")
		if _, present := found[name]; present {
			known++
		} else if !optional {
			return nil, false
		}
	}
	return found, known == len(found)
}

// Text reads a string of 1 to maximum code points, which is how the schemas
// bound it. The session's own rules count UTF-16 units instead.
func Text(value any, maximum int) (string, bool) {
	s, ok := value.(string)
	return s, ok && s != "" && points(s) <= maximum
}

// Nullable reads null or what Text reads.
func Nullable(value any, maximum int) (*string, bool) {
	if value == nil {
		return nil, true
	}
	s, ok := Text(value, maximum)
	return &s, ok
}

// Positive reads a safe integer above zero.
func Positive(value any) (int64, bool) {
	f, ok := value.(float64)
	if !ok || f <= 0 || f > largest || f != math.Trunc(f) {
		return 0, false
	}
	return int64(f), true
}

// orNull spells an absent string as JSON null.
func orNull(s *string) any {
	if s == nil {
		return nil
	}
	return *s
}
