package session

import "context"

// NoConfirmations records nothing: the port of a slot whose client's calls are
// not confirmed in Settings.
type NoConfirmations struct{}

// Prepare has nothing to call after the disclosure.
func (NoConfirmations) Prepare(context.Context, string) func() {
	return nil
}
