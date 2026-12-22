package updater

import (
	"fmt"
	"slices"
	"strings"
)

// budget is how many causes of one failure any walk reads.
const budget = 128

// Walk visits err and its causes depth first, in the order of errors.As, until
// visit answers false. A missing cause, a nil one or a join that names none, is
// visited as nil. A typed-nil pointer is visited and never unwrapped. No more
// causes are queued than the budget can still read. Walk answers false when it
// reaches the budget with causes unread, as every cyclic graph makes it do: the
// caller must treat the rest as unknown.
func Walk(err error, visit func(error) bool) bool {
	if err == nil {
		return true
	}
	pending := make([]error, 1, budget)
	pending[0] = err
	truncated := false
	for remaining := budget; len(pending) > 0; remaining-- {
		e := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if !visit(e) {
			return true
		}
		if hollow(e) {
			continue
		}
		var children []error
		switch f := e.(type) {
		case interface{ Unwrap() []error }:
			if children = f.Unwrap(); len(children) == 0 {
				children = []error{nil}
			}
		case interface{ Unwrap() error }:
			children = []error{f.Unwrap()}
		}
		// The next causes are read before the ones already queued, so those
		// at the bottom are the ones the budget can no longer reach.
		room := remaining - 1
		if len(children) > room {
			children, truncated = children[:room], true
		}
		if over := len(pending) + len(children) - room; over > 0 {
			pending, truncated = pending[:copy(pending, pending[over:])], true
		}
		for _, child := range slices.Backward(children) {
			pending = append(pending, child)
		}
	}
	return !truncated
}

// hollow reports a typed-nil pointer, whose methods may not be safe to call,
// of any type, a foreign one too. Both verbs read the value without calling it
// and print nothing behind it; %p is asked only of pointers, since for another
// kind it would print the whole value.
func hollow(e error) bool {
	return strings.HasPrefix(fmt.Sprintf("%T", e), "*") && fmt.Sprintf("%p", e) == "0x0"
}
