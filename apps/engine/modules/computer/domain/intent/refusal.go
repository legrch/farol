// Package intent holds the values of a read intent: one admitted preview of the
// Chat owner. Every value is comparable where the owner compares replays.
package intent

// Refusal is a known refusal: nothing was granted, sent or changed. Every
// other error of a read intent leaves its outcome unknown.
type Refusal string

func (r Refusal) Error() string {
	return string(r)
}
