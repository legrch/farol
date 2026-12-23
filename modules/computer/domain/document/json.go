// Package document is the owner's settings document, config.json, as a value:
// read, checked and written exactly as the desktop has always done it, so that
// the same document is the same bytes. A value is nil, bool, float64, string,
// []any or *Object. It holds no rule about what a change means.
package document

import (
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// ErrSyntax is text that is not one JSON document.
var ErrSyntax = errors.New("settings document is not JSON")

// Object keeps the order of its keys, which the file's bytes depend on. It is
// immutable: an object held by another is shared, and every array is copied on
// its way in and on its way out.
type Object struct {
	keys   []string
	values map[string]any
}

// Pair is one member of an object being built.
type Pair struct {
	Key   string
	Value any
}

// New makes an object with the members in the given order.
func New(pairs ...Pair) *Object {
	object := &Object{values: map[string]any{}}
	for _, pair := range pairs {
		object.put(pair.Key, detached(pair.Value))
	}
	return object
}

// detached is a value that shares no array with the one given.
func detached(value any) any {
	list, ok := value.([]any)
	if !ok {
		return value
	}
	out := make([]any, len(list))
	for i, member := range list {
		out[i] = detached(member)
	}
	return out
}

// Keys lists the members in order.
func (o *Object) Keys() []string {
	if o == nil {
		return nil
	}
	return slices.Clone(o.keys)
}

// Member is one value and whether the object has it.
func (o *Object) Member(key string) (any, bool) {
	value, ok := o.held(key)
	return detached(value), ok
}

func (o *Object) held(key string) (any, bool) {
	if o == nil {
		return nil, false
	}
	value, ok := o.values[key]
	return value, ok
}

// put adds or replaces a member of an object nobody else holds yet. A replaced
// key keeps its place.
func (o *Object) put(key string, value any) {
	if _, ok := o.values[key]; !ok {
		o.keys = append(o.keys, key)
	}
	o.values[key] = value
}

func (o *Object) clone() *Object {
	if o == nil {
		return New()
	}
	copied := &Object{keys: slices.Clone(o.keys), values: make(map[string]any, len(o.values))}
	for key, value := range o.values {
		copied.values[key] = value
	}
	return copied
}

// Get follows a dotted path and answers nil where nothing is.
func (o *Object) Get(path string) any {
	var value any = o
	for key := range strings.SplitSeq(path, ".") {
		object, ok := value.(*Object)
		if !ok {
			return nil
		}
		value, _ = object.held(key)
	}
	return detached(value)
}

// At is the object at a path, or nil.
func (o *Object) At(path string) *Object {
	object, _ := o.Get(path).(*Object)
	return object
}

// Text is the string at a path, or empty.
func (o *Object) Text(path string) string {
	text, _ := o.Get(path).(string)
	return text
}

// Count is the whole number at a path, or zero.
func (o *Object) Count(path string) uint64 {
	number, _ := o.Get(path).(float64)
	if number < 0 {
		return 0
	}
	return uint64(number)
}

// Flag is true only for a true value at a path.
func (o *Object) Flag(path string) bool {
	flag, _ := o.Get(path).(bool)
	return flag
}

// List is the array at a path.
func (o *Object) List(path string) []any {
	list, _ := o.Get(path).([]any)
	return list
}

// With is a copy that holds value at the path.
func (o *Object) With(path string, value any) *Object {
	key, rest, nested := strings.Cut(path, ".")
	copied := o.clone()
	if nested {
		value = copied.At(key).With(rest, value)
	}
	if count, ok := value.(uint64); ok {
		value = float64(count)
	}
	copied.put(key, detached(value))
	return copied
}

// Without is a copy that lacks the member at the path.
func (o *Object) Without(path string) *Object {
	key, rest, nested := strings.Cut(path, ".")
	copied := o.clone()
	if nested {
		if at := copied.At(key); at != nil {
			copied.put(key, at.Without(rest))
		}
		return copied
	}
	if _, ok := copied.values[key]; ok {
		delete(copied.values, key)
		copied.keys = slices.DeleteFunc(copied.keys, func(held string) bool { return held == key })
	}
	return copied
}

// Same reports that two values are written alike, which is how the desktop
// compared them.
func Same(a, b any) bool { return string(Compact(a)) == string(Compact(b)) }

// Compact writes a value as JSON.stringify(value) does.
func Compact(value any) []byte { return appendValue(nil, value, "", "") }

// Indented writes a value as JSON.stringify(value, null, 2) does.
func Indented(value any) []byte { return appendValue(nil, value, "  ", "") }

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
		return appendString(out, typed)
	case []any:
		return appendMembers(out, '[', ']', len(typed), step, indent, func(out []byte, i int, inner string) []byte {
			return appendValue(out, typed[i], step, inner)
		})
	case *Object:
		if typed == nil {
			return append(out, "null"...)
		}
		return appendMembers(out, '{', '}', len(typed.keys), step, indent, func(out []byte, i int, inner string) []byte {
			out = appendString(out, typed.keys[i])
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

// surrogate reads an unpaired UTF-16 half, which a string holds as the three
// bytes UTF-8 would give it.
func surrogate(text string) (rune, bool) {
	if len(text) < 3 || text[0] != 0xED || text[1] < 0xA0 || text[1] > 0xBF || text[2]&0xC0 != 0x80 {
		return 0, false
	}
	return 0xD000 | rune(text[1]&0x3F)<<6 | rune(text[2]&0x3F), true
}

func appendString(out []byte, text string) []byte {
	const digits = "0123456789abcdef"
	escape := func(out []byte, r rune) []byte {
		return append(out, '\\', 'u', digits[r>>12&15], digits[r>>8&15], digits[r>>4&15], digits[r&15])
	}
	out = append(out, '"')
	for i := 0; i < len(text); {
		switch c := text[i]; {
		case c == '"' || c == '\\':
			out = append(out, '\\', c)
		case c == '\b':
			out = append(out, '\\', 'b')
		case c == '\t':
			out = append(out, '\\', 't')
		case c == '\n':
			out = append(out, '\\', 'n')
		case c == '\f':
			out = append(out, '\\', 'f')
		case c == '\r':
			out = append(out, '\\', 'r')
		case c < 0x20:
			out = escape(out, rune(c))
		default:
			if half, ok := surrogate(text[i:]); ok {
				out = escape(out, half)
				i += 3
				continue
			}
			out = append(out, c)
		}
		i++
	}
	return append(out, '"')
}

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
		return nil, ErrSyntax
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
		return nil, ErrSyntax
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
	for word, value := range map[string]any{"true": true, "false": false, "null": nil} {
		if strings.HasPrefix(p.text[p.at:], word) {
			p.at += len(word)
			return value, nil
		}
	}
	return nil, ErrSyntax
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
			return nil, ErrSyntax
		}
		key, err := p.string()
		if err != nil || !p.take(':') {
			return nil, ErrSyntax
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
			return nil, ErrSyntax
		}
	}
}

// index reads a key that ECMAScript treats as an array index.
func index(key string) (uint64, bool) {
	number, err := strconv.ParseUint(key, 10, 32)
	return number, err == nil && number < math.MaxUint32 && strconv.FormatUint(number, 10) == key
}

// order puts array-index keys first, ascending, as a JavaScript object lists
// them.
func (o *Object) order() {
	slices.SortStableFunc(o.keys, func(a, b string) int {
		x, first := index(a)
		y, second := index(b)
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
			return nil, ErrSyntax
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
		return nil, ErrSyntax
	}
	if p.at < len(p.text) && p.text[p.at] == '.' {
		p.at++
		if !p.digits() {
			return nil, ErrSyntax
		}
	}
	if p.at < len(p.text) && (p.text[p.at] == 'e' || p.text[p.at] == 'E') {
		p.at++
		if p.at < len(p.text) && (p.text[p.at] == '+' || p.text[p.at] == '-') {
			p.at++
		}
		if !p.digits() {
			return nil, ErrSyntax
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
			return "", ErrSyntax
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
			return "", ErrSyntax
		}
		r, ok := p.hex()
		if !ok {
			return "", ErrSyntax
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
	return "", ErrSyntax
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
