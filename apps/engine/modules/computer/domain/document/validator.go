package document

import (
	"errors"
	"math"
	"regexp"
	"slices"
	"strings"
)

// ErrShape is a document the schema refuses.
var ErrShape = errors.New("settings document has another shape")

// A check reads one member as the desktop's zod schema did. present is false
// for an absent key; keep is false when the result leaves the key out.
type check func(value any, present bool) (out any, keep, ok bool)

type field struct {
	name  string
	check check
}

// strict is a closed object. Its members come out in the order given here,
// whatever order they came in, and an unknown key refuses it.
func strict(refine func(*Object) bool, fields ...field) check {
	return func(value any, present bool) (any, bool, bool) {
		object, ok := value.(*Object)
		if !ok || !present {
			return nil, false, false
		}
		out := New()
		known := 0
		for _, f := range fields {
			member, held := object.Member(f.name)
			if held {
				known++
			}
			result, keep, ok := f.check(member, held)
			if !ok {
				return nil, false, false
			}
			if keep {
				out.put(f.name, result)
			}
		}
		if known != len(object.keys) || refine != nil && !refine(out) {
			return nil, false, false
		}
		return out, true, true
	}
}

func is(accept func(any) bool) check {
	return func(value any, present bool) (any, bool, bool) {
		return value, true, present && accept(value)
	}
}

// anything keeps a section no schema types, as it came.
func anything(value any, present bool) (any, bool, bool) {
	return value, present, true
}

func nullable(inner check) check {
	return func(value any, present bool) (any, bool, bool) {
		if present && value == nil {
			return nil, true, true
		}
		return inner(value, present)
	}
}

func optional(inner check) check {
	return func(value any, present bool) (any, bool, bool) {
		if !present {
			return nil, false, true
		}
		return inner(value, present)
	}
}

// otherwise answers for an absent key only; a null is still read.
func otherwise(fallback func() any, inner check) check {
	return func(value any, present bool) (any, bool, bool) {
		if !present {
			return fallback(), true, true
		}
		return inner(value, present)
	}
}

func null() any { return nil }

func boolean() check {
	return is(func(v any) bool { _, ok := v.(bool); return ok })
}

func text(accept func(string) bool) check {
	return is(func(v any) bool { s, ok := v.(string); return ok && accept(s) })
}

// length counts code points, an unpaired surrogate as one.
func length(s string) int {
	count := 0
	for i := range len(s) {
		if s[i]&0xC0 != 0x80 {
			count++
		}
	}
	return count
}

// Units counts UTF-16 code units, which is JavaScript's string length.
func Units(s string) int {
	count := 0
	for i := range len(s) {
		if s[i]&0xC0 != 0x80 {
			count++
		}
		if s[i] >= 0xF0 {
			count++
		}
	}
	return count
}

func sized(low, high int) check {
	return text(func(s string) bool { n := length(s); return n >= low && n <= high })
}

func matching(pattern string) check {
	return text(regexp.MustCompile(pattern).MatchString)
}

func oneOf(values ...string) check {
	return text(func(s string) bool { return slices.Contains(values, s) })
}

// The characters String.prototype.trim removes.
const space = "\t\n\v\f\r \u00a0\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200a\u2028\u2029\u202f\u205f\u3000\ufeff"

// trimmed saves the text without surrounding space, then bounds it.
func trimmed(low, high int) check {
	bounded := sized(low, high)
	return func(value any, present bool) (any, bool, bool) {
		s, ok := value.(string)
		if !ok || !present {
			return nil, false, false
		}
		return bounded(strings.Trim(s, space), true)
	}
}

// The largest integer a JavaScript number holds exactly.
const maximumInteger = 1<<53 - 1

func positive() check {
	return is(func(v any) bool {
		n, ok := v.(float64)
		return ok && n > 0 && n <= maximumInteger && n == math.Trunc(n)
	})
}

func exactly(want any) check {
	return is(func(v any) bool { return v == want })
}

func array(high int, item check) check {
	return func(value any, present bool) (any, bool, bool) {
		list, ok := value.([]any)
		if !ok || !present || len(list) > high {
			return nil, false, false
		}
		out := make([]any, len(list))
		for i, member := range list {
			result, _, ok := item(member, true)
			if !ok {
				return nil, false, false
			}
			out[i] = result
		}
		return out, true, true
	}
}

// either takes the first shape that reads the value.
func either(shapes ...check) check {
	return func(value any, present bool) (any, bool, bool) {
		for _, shape := range shapes {
			if out, keep, ok := shape(value, present); ok {
				return out, keep, true
			}
		}
		return nil, false, false
	}
}
