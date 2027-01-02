// Package response judges what the engine answered to one call of a tool: that
// it is an answer to that call and of the form its method has. What does not
// pass is not shown, and leaves the outcome of an effect unknown.
package response

import (
	"regexp"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// Shapes says whether a value has the form that the engine's wire gives a name.
type Shapes func(name string, value any) bool

// Reply is what the engine said. Data is meant only where Held is true.
type Reply struct {
	Status              string
	Code                string
	RefusalReason       string
	NativeRefusalReason string
	Data                any
	Held                bool
}

// Call is what a reply is judged against. The JSON of the binding and of the
// execution is as the wire has it.
type Call struct {
	ID          string
	OperationID string
	Body        *document.Object
	Binding     *document.Object
	Execution   *document.Object
}

// Verdict is a reply as it may be shown: ok, refused, unavailable, unsupported
// or unknown, with a code where it is not ok.
type Verdict struct {
	Status              string
	Code                string
	RefusalReason       string
	NativeRefusalReason string
	Data                *document.Object
	Refusal             *document.Object
}

func unknown(code string) Verdict {
	return Verdict{
		Status: "unknown",
		Code:   code,
	}
}

var code = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,127}$`)

// Code says that a code is a plain word, which an answer may repeat.
func Code(text string) bool {
	return code.MatchString(text)
}

// within says that every member of the first is in the second and equal.
func within(expected, actual *document.Object) bool {
	for _, name := range expected.Keys() {
		value, _ := expected.Member(name)
		held, ok := actual.Member(name)
		if !ok || !equal(value, held) {
			return false
		}
	}
	return true
}

// equal compares two values; the order of members does not count.
func equal(a, b any) bool {
	x, first := a.(*document.Object)
	y, second := b.(*document.Object)
	if !first || !second {
		return first == second && document.Same(a, b)
	}
	return len(x.Keys()) == len(y.Keys()) && within(x, y)
}

func has(object *document.Object, name string) bool {
	_, ok := object.Member(name)
	return ok
}

// number is a count in an object that the wire's form has already admitted.
func number(object *document.Object, name string) uint64 {
	return object.Count(name)
}
