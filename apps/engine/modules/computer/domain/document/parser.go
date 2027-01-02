package document

import (
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

// Decode reads one JSON value as JSON.parse does: a repeated key keeps its
// first place and its last value, array-index keys come first, and an unpaired
// surrogate stays one.
func Decode(raw []byte) (any, error) {
	p := &parser{text: string(raw)}
	value, err := p.value(0)
	if err != nil {
		return nil, err
	}
	p.space()
	if p.at != len(p.text) {
		return nil, domain.ErrDocumentSyntax
	}
	return value, nil
}

// The file is bounded, so only nesting could exhaust the stack.
const maximumDepth = 10_000

type parser struct {
	text string
	at   int
}

func (p *parser) space() {
	for p.at < len(p.text) && strings.IndexByte(" \t\n\r", p.text[p.at]) >= 0 {
		p.at++
	}
}

func (p *parser) take(c byte) bool {
	p.space()
	if p.at < len(p.text) && p.text[p.at] == c {
		p.at++
		return true
	}
	return false
}

func (p *parser) value(depth int) (any, error) {
	p.space()
	if p.at >= len(p.text) || depth > maximumDepth {
		return nil, domain.ErrDocumentSyntax
	}
	switch c := p.text[p.at]; {
	case c == '{':
		return p.object(depth)
	case c == '[':
		return p.array(depth)
	case c == '"':
		return p.string()
	case c == '-' || c >= '0' && c <= '9':
		return p.number()
	}
	for word, value := range map[string]any{
		"true":  true,
		"false": false,
		"null":  nil,
	} {
		if strings.HasPrefix(p.text[p.at:], word) {
			p.at += len(word)
			return value, nil
		}
	}
	return nil, domain.ErrDocumentSyntax
}

func (p *parser) object(depth int) (any, error) {
	p.at++
	object := New()
	if p.take('}') {
		return object, nil
	}
	for {
		p.space()
		if p.at >= len(p.text) || p.text[p.at] != '"' {
			return nil, domain.ErrDocumentSyntax
		}
		key, err := p.string()
		if err != nil || !p.take(':') {
			return nil, domain.ErrDocumentSyntax
		}
		value, err := p.value(depth + 1)
		if err != nil {
			return nil, err
		}
		object.put(key, value)
		if p.take('}') {
			object.order()
			return object, nil
		}
		if !p.take(',') {
			return nil, domain.ErrDocumentSyntax
		}
	}
}

func (p *parser) array(depth int) (any, error) {
	p.at++
	list := []any{}
	if p.take(']') {
		return list, nil
	}
	for {
		value, err := p.value(depth + 1)
		if err != nil {
			return nil, err
		}
		list = append(list, value)
		if p.take(']') {
			return list, nil
		}
		if !p.take(',') {
			return nil, domain.ErrDocumentSyntax
		}
	}
}

func (p *parser) digits() bool {
	start := p.at
	for p.at < len(p.text) && p.text[p.at] >= '0' && p.text[p.at] <= '9' {
		p.at++
	}
	return p.at > start
}

func (p *parser) number() (any, error) {
	start := p.at
	if p.text[p.at] == '-' {
		p.at++
	}
	if p.at < len(p.text) && p.text[p.at] == '0' {
		p.at++
	} else if !p.digits() {
		return nil, domain.ErrDocumentSyntax
	}
	if p.at < len(p.text) && p.text[p.at] == '.' {
		p.at++
		if !p.digits() {
			return nil, domain.ErrDocumentSyntax
		}
	}
	if p.at < len(p.text) && (p.text[p.at] == 'e' || p.text[p.at] == 'E') {
		p.at++
		if p.at < len(p.text) && (p.text[p.at] == '+' || p.text[p.at] == '-') {
			p.at++
		}
		if !p.digits() {
			return nil, domain.ErrDocumentSyntax
		}
	}
	// An overflow is infinity to JSON.parse too.
	number, _ := strconv.ParseFloat(p.text[start:p.at], 64)
	return number, nil
}

func (p *parser) hex() (rune, bool) {
	if p.at+4 > len(p.text) {
		return 0, false
	}
	number, err := strconv.ParseUint(p.text[p.at:p.at+4], 16, 32)
	p.at += 4
	return rune(number), err == nil
}

func (p *parser) string() (string, error) {
	p.at++
	var out []byte
	for p.at < len(p.text) {
		c := p.text[p.at]
		p.at++
		switch {
		case c == '"':
			return string(out), nil
		case c < 0x20:
			return "", domain.ErrDocumentSyntax
		case c != '\\':
			out = append(out, c)
			continue
		}
		if p.at >= len(p.text) {
			break
		}
		escaped := p.text[p.at]
		p.at++
		if i := strings.IndexByte(`"\/bfnrt`, escaped); i >= 0 {
			out = append(out, "\"\\/\b\f\n\r\t"[i])
			continue
		}
		if escaped != 'u' {
			return "", domain.ErrDocumentSyntax
		}
		r, ok := p.hex()
		if !ok {
			return "", domain.ErrDocumentSyntax
		}
		if utf16.IsSurrogate(r) {
			if r < 0xDC00 && strings.HasPrefix(p.text[p.at:], `\u`) {
				mark := p.at
				p.at += 2
				if low, ok := p.hex(); ok && low >= 0xDC00 && low <= 0xDFFF {
					out = utf8.AppendRune(out, utf16.DecodeRune(r, low))
					continue
				}
				p.at = mark
			}
			out = append(out, 0xE0|byte(r>>12), 0x80|byte(r>>6&0x3F), 0x80|byte(r&0x3F))
			continue
		}
		out = utf8.AppendRune(out, r)
	}
	return "", domain.ErrDocumentSyntax
}

// Replaced is the text Node reads from the bytes: each ill-formed sequence
// becomes one replacement character, as the WHATWG decoder counts them.
func Replaced(raw []byte) []byte {
	if utf8.Valid(raw) {
		return raw
	}
	var out []byte
	for i := 0; i < len(raw); {
		if r, size := utf8.DecodeRune(raw[i:]); r != utf8.RuneError || size > 1 {
			out = append(out, raw[i:i+size]...)
			i += size
			continue
		}
		out = utf8.AppendRune(out, utf8.RuneError)
		i += prefix(raw[i:])
	}
	return out
}

// prefix is the length of the longest start of a well-formed sequence, at least
// one byte.
func prefix(raw []byte) int {
	lead, low, high := raw[0], byte(0x80), byte(0xBF)
	size := 0
	switch {
	case lead >= 0xC2 && lead <= 0xDF:
		size = 2
	case lead >= 0xE0 && lead <= 0xEF:
		size = 3
	case lead >= 0xF0 && lead <= 0xF4:
		size = 4
	default:
		return 1
	}
	switch lead {
	case 0xE0:
		low = 0xA0
	case 0xED:
		high = 0x9F
	case 0xF0:
		low = 0x90
	case 0xF4:
		high = 0x8F
	}
	n := 1
	for n < size && n < len(raw) && raw[n] >= low && raw[n] <= high {
		n++
		low, high = 0x80, 0xBF
	}
	return n
}
