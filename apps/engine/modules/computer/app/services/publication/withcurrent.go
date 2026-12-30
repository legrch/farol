package publication

import "context"

// WithCurrent holds fence then state over one inspection. The inspector
// takes neither gate and performs no IO.
func (b borrowed) WithCurrent(_ context.Context, inspect func(Current) error) error {
	s := b.s
	if s == nil {
		return errDependencies
	}
	if inspect == nil {
		return s.unavailable()
	}
	s.fence.Lock()
	defer s.fence.Unlock()
	s.state.Lock()
	defer s.state.Unlock()
	return inspect(Current{Revision: s.activation.Revision, Active: s.activation.Active, Exhausted: s.activation.Exhausted,
		Withdrawing: s.activation.Withdrawing, Unknown: s.unknown, Known: s.knownCopy()})
}
