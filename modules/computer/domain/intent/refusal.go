// Package intent holds the passive values of a read intent that carry behaviour.
package intent

// Refusal is a known refusal: nothing was granted, sent or changed. Every
// other error of a read intent leaves its outcome unknown.
type Refusal string

func (r Refusal) Error() string { return string(r) }
