package registry

import (
	"strconv"

	"github.com/legrch/farol/apps/engine/kernel/domain/codec"
)

// The file is read and written by JavaScript, and encoding/json differs from it
// where it matters: codec.Parse reads it, and write spells it.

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
			out = append(codec.QuoteUTF16(out, member.key), ": "...)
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
		return codec.QuoteUTF16(out, v)
	case uint64:
		return strconv.AppendUint(out, v, 10)
	case bool:
		return strconv.AppendBool(out, v)
	}
	return append(out, "null"...)
}
