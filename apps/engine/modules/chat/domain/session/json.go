package session

// The context records are JavaScript JSON: their budgets, digests and bytes are
// those of JSON.parse and JSON.stringify, and their text bounds count as
// JavaScript counts. They are read with codec.Parse.

import (
	"math"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/kernel/domain/codec"
)

// Encode spells a value as JSON.stringify(value) does. It writes what codec.Parse
// yields; anything else must be refused with Representable first, since Encode
// spells it as null or as text that reads back differently.
func Encode(value any) []byte { return appendValue(nil, value) }

func appendValue(out []byte, value any) []byte {
	switch v := value.(type) {
	case codec.Object:
		out = append(out, '{')
		for i, member := range v {
			if i > 0 {
				out = append(out, ',')
			}
			out = appendValue(append(codec.QuoteUTF16(out, member.Name), ':'), member.Value)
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
		return codec.QuoteUTF16(out, v)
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
	case codec.Object:
		out := make(codec.Object, len(v))
		for i, member := range v {
			out[i] = codec.Member{Name: member.Name, Value: Copy(member.Value)}
		}
		return out
	}
	return value
}

// nesting is how deep encoding/json reads.
const nesting = 10000

// Representable reports whether value is the ordered JSON representation that
// codec.Parse yields, at every depth and nested no deeper than it is read, so that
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
	case codec.Object:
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
func ordered(object codec.Object) bool {
	seen := make(map[string]bool, len(object))
	last, others := int64(-1), false
	for _, member := range object {
		if !text(member.Name) || seen[member.Name] {
			return false
		}
		seen[member.Name] = true
		n, indexed := codec.Index(member.Name)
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
				return string(codec.AppendSurrogate([]byte(s[:i]), high))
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
	object, ok := value.(codec.Object)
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
