package document

import (
	"bytes"
	"math"
	"strconv"
	"strings"

	"github.com/legrch/farol/apps/engine/kernel/domain/codec"
)

// Same reports that two values are written alike, which is how the desktop
// compared them.
func Same(a, b any) bool {
	return string(Compact(a)) == string(Compact(b))
}

// Compact writes a value as JSON.stringify(value) does.
func Compact(value any) []byte {
	return appendValue(nil, value, "", "")
}

// Indented writes a value as JSON.stringify(value, null, 2) does.
func Indented(value any) []byte {
	return appendValue(nil, value, "  ", "")
}

func appendValue(out []byte, value any, step, indent string) []byte {
	switch typed := value.(type) {
	case nil:
		return append(out, "null"...)
	case bool:
		return strconv.AppendBool(out, typed)
	case float64:
		return appendNumber(out, typed)
	case uint64:
		return appendNumber(out, float64(typed))
	case string:
		return codec.QuoteUTF16(out, typed)
	case []any:
		return appendMembers(out, '[', ']', len(typed), step, indent, func(out []byte, i int, inner string) []byte {
			return appendValue(out, typed[i], step, inner)
		})
	case *Object:
		if typed == nil {
			return append(out, "null"...)
		}
		return appendMembers(out, '{', '}', len(typed.keys), step, indent, func(out []byte, i int, inner string) []byte {
			out = codec.QuoteUTF16(out, typed.keys[i])
			out = append(out, ':')
			if step != "" {
				out = append(out, ' ')
			}
			return appendValue(out, typed.values[typed.keys[i]], step, inner)
		})
	}
	return append(out, "null"...)
}

func appendMembers(out []byte, opening, closing byte, count int, step, indent string, member func([]byte, int, string) []byte) []byte {
	out = append(out, opening)
	inner := indent + step
	for i := range count {
		if i > 0 {
			out = append(out, ',')
		}
		if step != "" {
			out = append(append(out, '\n'), inner...)
		}
		out = member(out, i, inner)
	}
	if step != "" && count > 0 {
		out = append(append(out, '\n'), indent...)
	}
	return append(out, closing)
}

// appendNumber spells a number as ECMAScript's Number::toString does.
func appendNumber(out []byte, number float64) []byte {
	switch {
	case math.IsNaN(number) || math.IsInf(number, 0):
		return append(out, "null"...)
	case number == 0:
		return append(out, '0')
	}
	size := math.Abs(number)
	if size >= 1e-6 && size < 1e21 {
		return strconv.AppendFloat(out, number, 'f', -1, 64)
	}
	mantissa, exponent, _ := strings.Cut(strconv.FormatFloat(number, 'e', -1, 64), "e")
	out = append(append(out, mantissa...), 'e', exponent[0])
	return append(out, strings.TrimLeft(exponent[1:], "0")...)
}

// Halved reports text with half of a surrogate pair in what Compact spelled: a
// document holds it and spells it as its escape. encoding/json would put another
// character in its place, and a change would save that.
func Halved(spelled []byte) bool {
	return bytes.Contains(bytes.ReplaceAll(spelled, []byte(`\\`), nil), []byte(`\ud`))
}
