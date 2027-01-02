package document

import (
	"math"
	"slices"
	"strconv"
	"strings"
)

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

// PairOf is the pair of a key and its value.
func PairOf(key string, value any) Pair {
	return Pair{
		Key:   key,
		Value: value,
	}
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
	copied := &Object{
		keys:   slices.Clone(o.keys),
		values: make(map[string]any, len(o.values)),
	}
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
