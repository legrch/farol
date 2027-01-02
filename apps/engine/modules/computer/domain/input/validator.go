// Package input checks the arguments of a tool against its input schema and
// says what is wrong with them. Both the check and its words are those of the
// JavaScript validator that callers know (zod 4.6.5), for what these schemas
// can hold. A value is one of package document, whose strings may hold half of
// a surrogate pair.
package input

import (
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// Kind is what a schema takes.
type Kind string

const (
	Text   Kind = "string"
	Count  Kind = "number" // a whole number
	Flag   Kind = "boolean"
	List   Kind = "array"
	Object Kind = "object" // with no field but its own
)

// UUID is the pattern of a text whose Format is uuid.
const UUID = "^([0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[1-8][0-9a-fA-F]{3}-[89abAB][0-9a-fA-F]{3}-[0-9a-fA-F]{12}|00000000-0000-0000-0000-000000000000|ffffffff-ffff-ffff-ffff-ffffffffffff)$"

// Schema is what one argument may be.
type Schema struct {
	Kind Kind
	// Least and Most bound the characters of a text, the value of a count and
	// the items of a list.
	Least    *int64
	Most     *int64
	Pattern  string
	Literal  string
	Format   string
	Nullable bool
	// Rule is what the published schema cannot say, and Words what a caller who
	// broke it is told. It is asked only about a value of the right shape.
	Rule   func(value any) bool
	Words  string
	Items  *Schema
	Fields []Field
}

// Field is one named member of an object.
type Field struct {
	Name     string
	Optional bool
	Schema
}

// issue is one thing that is wrong. An open one leaves the value usable enough
// for the checks after it.
type issue struct {
	path    string
	message string
	open    bool
}

type report struct {
	issues []issue
}

func (r *report) add(path, message string, open bool) {
	r.issues = append(r.issues, issue{path, message, open})
}

// closed says that an issue found since a mark ends the checks.
func (r *report) closed(mark int) bool {
	for _, one := range r.issues[mark:] {
		if !one.open {
			return true
		}
	}
	return false
}

// Check says what is wrong with a value, and answers "" for one that conforms.
func (s Schema) Check(value any) string {
	var found report
	s.check(value, true, "", &found)
	words := make([]string, len(found.issues))
	for i, one := range found.issues {
		if words[i] = one.message; one.path != "" {
			words[i] = one.path + ": " + one.message
		}
	}
	return strings.Join(words, ", ")
}

func (s Schema) check(value any, present bool, path string, out *report) {
	if present && value == nil && s.Nullable {
		return
	}
	mark := len(out.issues)
	if received, ok := s.takes(value, present); !ok {
		out.add(path, "Invalid input: expected "+string(s.Kind)+", received "+received, false)
	}
	switch s.Kind {
	case Count:
		s.count(value, path, out, mark)
	case List:
		items, _ := value.([]any)
		for i, item := range items {
			s.Items.check(item, true, below(path, strconv.Itoa(i)), out)
		}
		s.length(value, path, out)
	case Object:
		if object, ok := value.(*document.Object); ok {
			s.members(object, path, out)
		}
	default:
		s.length(value, path, out)
	}
	if s.Literal != "" && !out.closed(mark) && value != s.Literal {
		out.add(path, "Invalid input: expected "+strconv.Quote(s.Literal), false)
	}
	if s.Pattern != "" && !out.closed(mark) {
		s.shape(value, path, out)
	}
	if s.Rule != nil && !out.closed(mark) && !s.Rule(value) {
		out.add(path, s.Words, true)
	}
}

func below(path, name string) string {
	if path == "" {
		return name
	}
	return path + "." + name
}

// takes says whether a value is of the schema's kind, and else what it is.
func (s Schema) takes(value any, present bool) (string, bool) {
	received := Object
	switch typed := value.(type) {
	case nil:
		if present {
			return "null", false
		}
		return "undefined", false
	case bool:
		received = Flag
	case string:
		received = Text
	case []any:
		received = List
	case float64:
		received = Count
		if math.IsInf(typed, 0) {
			if typed > 0 {
				return "Infinity", false
			}
			return "-Infinity", false
		}
	}
	return string(received), received == s.Kind
}

const safe = 1<<53 - 1

func (s Schema) count(value any, path string, out *report, mark int) {
	if out.closed(mark) {
		return
	}
	number := value.(float64)
	switch {
	case number != math.Trunc(number):
		out.add(path, "Invalid input: expected int, received number", false)
		return
	case number > safe:
		out.add(path, "Too big: expected int to be <="+strconv.Itoa(safe), true)
	case number < -safe:
		out.add(path, "Too small: expected int to be >=-"+strconv.Itoa(safe), true)
	}
	if s.Least != nil && number < float64(*s.Least) {
		out.add(path, "Too small: expected number to be >="+strconv.FormatInt(*s.Least, 10), true)
	}
	if s.Most != nil && number > float64(*s.Most) {
		out.add(path, "Too big: expected number to be <="+strconv.FormatInt(*s.Most, 10), true)
	}
}

// length checks the bounds of whatever has a length, also where it is not of
// the kind asked for: the validator callers know does so.
func (s Schema) length(value any, path string, out *report) {
	if s.Least == nil && s.Most == nil {
		return
	}
	var size float64
	origin, unit := "unknown to be", ""
	switch typed := value.(type) {
	case string:
		size, origin, unit = float64(Characters(typed)), "string to have", " characters"
	case []any:
		size, origin, unit = float64(len(typed)), "array to have", " items"
	case *document.Object:
		length, ok := typed.Member("length")
		if !ok {
			return
		}
		size = number(length)
	default:
		return
	}
	// A length that is no number is outside both bounds.
	if s.Least != nil && !(size >= float64(*s.Least)) {
		out.add(path, "Too small: expected "+origin+" >="+strconv.FormatInt(*s.Least, 10)+unit, true)
	}
	if s.Most != nil && !(size <= float64(*s.Most)) {
		out.add(path, "Too big: expected "+origin+" <="+strconv.FormatInt(*s.Most, 10)+unit, true)
	}
}

func (s Schema) shape(value any, path string, out *report) {
	text, _ := value.(string)
	if regexp.MustCompile(s.Pattern).MatchString(text) {
		return
	}
	if s.Format == "uuid" {
		out.add(path, "Invalid UUID", true)
		return
	}
	out.add(path, "Invalid string: must match pattern /"+s.Pattern+"/u", true)
}

func (s Schema) members(object *document.Object, path string, out *report) {
	known := make(map[string]bool, len(s.Fields))
	for _, field := range s.Fields {
		known[field.Name] = true
		value, present := object.Member(field.Name)
		if !present && field.Optional {
			continue
		}
		field.check(value, present, below(path, field.Name), out)
	}
	var strange []string
	for _, key := range object.Keys() {
		if !known[key] {
			strange = append(strange, `"`+key+`"`)
		}
	}
	switch len(strange) {
	case 0:
	case 1:
		out.add(path, "Unrecognized key: "+strange[0], true)
	default:
		out.add(path, "Unrecognized keys: "+strings.Join(strange, ", "), true)
	}
}

// Characters counts the code points of a text; half of a surrogate pair is one.
func Characters(text string) int {
	count := 0
	for i := range len(text) {
		if text[i]&0xC0 != 0x80 {
			count++
		}
	}
	return count
}

// Units counts the UTF-16 units of a text.
func Units(text string) int {
	count := Characters(text)
	for i := range len(text) {
		if text[i] >= 0xF0 {
			count++
		}
	}
	return count
}

var numeral = regexp.MustCompile(`^[+-]?(?:\d+\.?\d*(?:[eE][+-]?\d+)?|\.\d+(?:[eE][+-]?\d+)?|Infinity)$`)

// number is what ECMAScript compares a value as.
func number(value any) float64 {
	switch typed := value.(type) {
	case nil:
		return 0
	case bool:
		if typed {
			return 1
		}
		return 0
	case float64:
		return typed
	case string:
		text := strings.Trim(typed, " \t\n\v\f\r\u00a0\ufeff\u2028\u2029")
		if text == "" {
			return 0
		}
		if len(text) > 2 && text[0] == '0' && strings.ContainsRune("xXoObB", rune(text[1])) {
			if whole, err := strconv.ParseUint(text, 0, 64); err == nil && !strings.Contains(text, "_") {
				return float64(whole)
			}
		}
		if numeral.MatchString(text) {
			parsed, _ := strconv.ParseFloat(text, 64)
			return parsed
		}
	case []any:
		if len(typed) == 0 {
			return 0
		}
		// One item stands for its own text; true and false are then words.
		if _, flag := typed[0].(bool); len(typed) == 1 && !flag {
			return number(typed[0])
		}
	}
	return math.NaN()
}

// Clean is a value that conforms, with its members in the schema's order.
func (s Schema) Clean(value any) any {
	switch typed := value.(type) {
	case []any:
		clean := make([]any, len(typed))
		for i, item := range typed {
			clean[i] = s.Items.Clean(item)
		}
		return clean
	case *document.Object:
		var pairs []document.Pair
		for _, field := range s.Fields {
			if held, ok := typed.Member(field.Name); ok {
				pairs = append(pairs, document.Pair{
					Key:   field.Name,
					Value: field.Clean(held),
				})
			}
		}
		return document.New(pairs...)
	}
	return value
}
