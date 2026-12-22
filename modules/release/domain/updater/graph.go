package updater

import "slices"

// budget is how many causes of one failure any walk reads.
const budget = 128

// Walk visits err and its causes depth first, in the order of errors.As, until
// visit answers false. A nil cause takes part of the budget and is not visited.
// It answers false when the graph is larger than the budget, as every cyclic
// one is: the rest stays unread and the caller must treat it as unknown.
func Walk(err error, visit func(error) bool) bool {
	pending := []error{err}
	for remaining := budget; len(pending) > 0; remaining-- {
		if remaining == 0 {
			return false
		}
		e := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if e == nil {
			continue
		}
		if !visit(e) {
			return true
		}
		switch f := e.(type) {
		case interface{ Unwrap() []error }:
			for _, child := range slices.Backward(f.Unwrap()) {
				pending = append(pending, child)
			}
		case interface{ Unwrap() error }:
			pending = append(pending, f.Unwrap())
		}
	}
	return true
}
